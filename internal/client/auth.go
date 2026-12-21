package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"
)

// Login MFA is a separate transaction from the short-lived authorization for
// a privileged action on an already signed-in account. Never interchange them.
type Method string

const (
	TOTP   Method = "totp"
	Backup Method = "backup"
	SMS    Method = "sms"
)

var ErrStepUp = errors.New("Discord requires separate verification for this action.")

type Login struct {
	Token                  string
	UserID                 string `json:"user_id"`
	MFA, TOTP, Backup, SMS bool
	Ticket                 string
	Instance               string          `json:"login_instance_id"`
	WebAuthn               json.RawMessage `json:"webauthn"`
	Actions                []string        `json:"required_actions"`
}

func (l Login) Offers(m Method) bool {
	switch m {
	case TOTP:
		return l.TOTP
	case Backup:
		return l.Backup
	case SMS:
		return l.SMS
	}
	return false
}
func (l Login) Preferred() Method {
	for _, m := range []Method{TOTP, Backup, SMS} {
		if l.Offers(m) {
			return m
		}
	}
	return ""
}

// This object never goes into the vault. A fingerprint, if issued by Discord,
// is used for continuity during this one login only. No fabricated device data.
type loginAttempt struct {
	http                *http.Client
	fingerprint         string
	pending             Login
	candidate, expected string
	smsSent             bool
	nextSMS             time.Time
}

func (c *Client) CancelLogin() { c.login = nil }
func (c *Client) Login(account, password string) (Login, error) {
	c.CancelLogin()
	if c.token != "" || strings.TrimSpace(account) == "" || password == "" {
		return Login{}, ErrInvalid
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return Login{}, ErrInvalid
	}
	client := *c.http
	client.Jar = jar
	c.login = &loginAttempt{http: &client}
	var bootstrap struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err = c.request("GET", "/experiments", nil, &bootstrap, false); err != nil {
		c.CancelLogin()
		return Login{}, err
	}
	if len(bootstrap.Fingerprint) > 512 || strings.ContainsAny(bootstrap.Fingerprint, "\x00\r\n") {
		c.CancelLogin()
		return Login{}, ErrInvalid
	}
	c.login.fingerprint = bootstrap.Fingerprint
	return c.authenticate("/auth/login", map[string]any{"login": strings.TrimSpace(account), "password": password, "undelete": false})
}
func (c *Client) pendingMethod(prev Login, method Method) bool {
	s := c.login
	return s != nil && s.candidate == "" && s.pending.MFA && s.pending.Offers(method) && prev.Ticket != "" && prev.Ticket == s.pending.Ticket && prev.Instance == s.pending.Instance
}
func (c *Client) SendSMS(prev Login) error {
	if !c.pendingMethod(prev, SMS) {
		return ErrChallenge
	}
	if time.Now().Before(c.login.nextSMS) {
		return rateError(c.login.nextSMS)
	}
	// Throttle even when delivery is uncertain. No automatic SMS requests.
	c.login.nextSMS = time.Now().Add(time.Minute)
	err := c.request("POST", "/auth/mfa/sms/send", map[string]string{"ticket": c.login.pending.Ticket}, nil, false)
	if err != nil {
		c.endIfBlocked(err)
		return err
	}
	c.login.smsSent = true
	return nil
}
func (c *Client) VerifyMFA(prev Login, method Method, code string) (Login, error) {
	if !c.pendingMethod(prev, method) || method == SMS && !c.login.smsSent {
		return Login{}, ErrChallenge
	}
	if method == Backup {
		code = strings.NewReplacer("-", "", " ", "").Replace(code)
	}
	want := 6
	if method == Backup {
		want = 8
	}
	if len(code) != want {
		return Login{}, ErrInvalid
	}
	for _, r := range code {
		if r >= '0' && r <= '9' {
			continue
		}
		if method == Backup && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			continue
		}
		return Login{}, ErrInvalid
	}
	p := c.login.pending
	body := map[string]string{"ticket": p.Ticket, "code": code}
	if p.Instance != "" {
		body["login_instance_id"] = p.Instance
	}
	return c.authenticate("/auth/mfa/"+string(method), body)
}
func (c *Client) endIfBlocked(e error) {
	var problem *AuthError
	if errors.Is(e, ErrChallenge) || errors.As(e, &problem) && problem.Restart {
		c.CancelLogin()
	}
}
func (c *Client) authenticate(path string, body any) (Login, error) {
	var r Login
	if err := c.request("POST", path, body, &r, false); err != nil {
		if path == "/auth/login" {
			c.CancelLogin()
		} else {
			c.endIfBlocked(err)
		}
		return Login{}, err
	}
	s := c.login
	if r.UserID != "" {
		if !valid(r.UserID) || s.expected != "" && r.UserID != s.expected {
			c.CancelLogin()
			return Login{}, identityFailure()
		}
		s.expected = r.UserID
	}
	if r.MFA && r.Token == "" && r.Ticket != "" && r.Preferred() != "" && len(r.Actions) == 0 {
		// Only a password response establishes an attempt. Never turn another
		// challenge or an ambiguous response into an authenticated session.
		if path != "/auth/login" {
			c.CancelLogin()
			return Login{}, blocked("New approval needed", "Start over to request a new sign-in challenge.", "MFA · restart")
		}
		r.WebAuthn = nil
		s.pending = r
		return r, nil
	}
	if r.MFA || r.Token == "" || r.Ticket != "" || len(r.Actions) != 0 || !safeSession(r.Token) {
		c.CancelLogin()
		if r.MFA && present(r.WebAuthn) && r.Preferred() == "" {
			return Login{}, blocked("Security key required", "This Kindle cannot use passkeys. Use Discord on a supported device.", "MFA · passkey")
		}
		return Login{}, blocked("Sign-in incomplete", "Discord did not return a usable session. Start over or complete verification in Discord.", stage(path)+" · incomplete")
	}
	// The one-time transaction is finished. Only the profile endpoint may use
	// this provisional credential until the account identity is confirmed.
	c.login = &loginAttempt{candidate: r.Token, expected: s.expected}
	return Login{Token: r.Token, UserID: s.expected}, nil
}
func safeSession(s string) bool {
	if len(s) == 0 || len(s) > 4096 {
		return false
	}
	for _, r := range s {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}
func identityFailure() *AuthError {
	return blocked("Account check failed", "The account did not match the sign-in attempt. No session was saved.", "Session · identity")
}
func (c *Client) CheckSession() (string, error) {
	var profile struct {
		ID string `json:"id"`
	}
	if c.login != nil && c.login.candidate == "" {
		return "", ErrChallenge
	}
	if err := c.request("GET", "/users/@me", nil, &profile, true); err != nil {
		if errors.Is(err, ErrExpired) || errors.Is(err, ErrDenied) || errors.Is(err, ErrChallenge) || errors.Is(err, ErrStepUp) {
			c.CancelLogin()
		}
		return "", err
	}
	if !valid(profile.ID) || c.login != nil && c.login.expected != "" && profile.ID != c.login.expected {
		c.CancelLogin()
		return "", identityFailure()
	}
	if c.login != nil {
		c.token = c.login.candidate
		c.CancelLogin()
	}
	return profile.ID, nil
}

// All text and diagnostic labels are local. Never pass raw messages, errors,
// phone numbers, headers, field values or arbitrary response codes to the UI.
type AuthError struct {
	Title, Help, Ref string
	Restart          bool
	challenge        bool
}

func (e *AuthError) Error() string        { return e.Help }
func (e *AuthError) Is(target error) bool { return e.challenge && target == ErrChallenge }
func blocked(title, help, ref string) *AuthError {
	return &AuthError{Title: title, Help: help, Ref: ref, Restart: true, challenge: true}
}
func stage(path string) string {
	switch path {
	case "/experiments":
		return "Start"
	case "/auth/login":
		return "Login"
	case "/auth/mfa/sms/send":
		return "SMS"
	case "/users/@me":
		return "Session"
	}
	return "MFA"
}
func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null")) && !bytes.Equal(raw, []byte(`""`)) && !bytes.Equal(raw, []byte("false"))
}
func checkChallenge(path string, b []byte) error {
	var fields struct {
		Captcha   json.RawMessage `json:"captcha_key"`
		Site      json.RawMessage `json:"captcha_sitekey"`
		Suspended json.RawMessage `json:"suspended_user_token"`
		Actions   json.RawMessage `json:"required_actions"`
	}
	if json.Unmarshal(b, &fields) != nil {
		return nil
	}
	prefix := stage(path) + " · "
	switch {
	case present(fields.Suspended):
		return blocked("Account restricted", "Review your account status in Discord. This response cannot sign in to chat.", prefix+"restricted")
	case present(fields.Captcha) || present(fields.Site):
		return blocked("CAPTCHA required", "This check cannot run on this Kindle. Use the official Discord app or browser. A new attempt may be challenged again.", prefix+"CAPTCHA")
	case present(fields.Actions):
		var actions []string
		if json.Unmarshal(fields.Actions, &actions) == nil && len(actions) == 0 {
			return nil
		}
		for _, action := range actions {
			if action == "update_password" {
				return blocked("Password update needed", "Update your password in the official Discord app, then start again.", prefix+"password update")
			}
		}
		return blocked("Account action required", "Review the required action in Discord. Start a new sign-in after completing it.", prefix+"account action")
	}
	return nil
}
func authProblem(path string, status int, b []byte) error {
	if e := checkChallenge(path, b); e != nil {
		return e
	}
	var wire struct {
		Errors                              map[string]json.RawMessage
		Code, Login, Email, Ticket, Message json.RawMessage
	}
	_ = json.Unmarshal(b, &wire)
	var number int
	_ = json.Unmarshal(wire.Code, &number)
	prefix := stage(path) + " · "
	known := func() string { return prefix + fmt.Sprint(number) }
	verifying := stage(path) == "MFA"
	rejected := func(ref string) error {
		help := "Discord rejected verification. Do not reuse an earlier code."
		switch path {
		case "/auth/mfa/backup":
			help = "Discord rejected backup verification. Check the account in the official app."
		case "/auth/mfa/totp":
			help = "Discord rejected verification. If fresh codes work in Discord, stop here."
		}
		return &AuthError{Help: help, Ref: ref}
	}
	switch number {
	case 60006, 60009:
		return &AuthError{Title: "Sign-in expired", Help: "Discord rejected the sign-in request, not necessarily the code. Start again with your password.", Ref: known(), Restart: true}
	case 60008, 50037:
		if verifying {
			return rejected(known())
		}
		return blocked("Verification required", "Review the verification request in Discord, then start again.", known())
	case 60010, 70003:
		return &AuthError{Help: "SMS unavailable. Choose another offered method.", Ref: known()}
	case 60003, 40002, 60004:
		return blocked("Verify your account", "Complete Discord’s verification in its official app, then start a new sign-in.", known())
	case 70007:
		return blocked("Phone verification", "Complete Discord’s phone or new-location check on a supported device. This is separate from SMS 2FA.", known())
	case 70009:
		return blocked("Check your email", "Follow Discord’s recovery instructions in your email, then start again.", known())
	case 20011, 20013:
		return blocked("Account unavailable", "Review your account status in Discord. Discodle will not restore or reactivate an account.", known())
	case 40333:
		return blocked("Request blocked", "Discord would not accept this sign-in. Use the official client.", known())
	}
	if present(wire.Ticket) || present(wire.Errors["ticket"]) || present(wire.Errors["login_instance_id"]) {
		return blocked("Start over", "This verification request is no longer valid. Sign in again.", prefix+"ticket")
	}
	// Recognize a new-location response by fixed markers, never by presenting
	// untrusted (possibly localized or sensitive) error text.
	for _, field := range []json.RawMessage{wire.Login, wire.Email, wire.Message, wire.Errors["login"], wire.Errors["email"]} {
		text := strings.ToLower(string(field))
		if strings.Contains(text, "new location") || strings.Contains(text, "verify_login") || strings.Contains(text, "verify your email") || strings.Contains(text, "ip_authorization") || strings.Contains(text, "login_location") || strings.Contains(text, "login_attempted_from_new_location") {
			return blocked("Check your email", "Approve this sign-in in Discord’s email only if you initiated it. Then start again on this Kindle.", prefix+"location")
		}
	}
	if status >= 500 {
		return &AuthError{Ref: prefix + "service", Help: "Discord is unavailable. Wait before trying again."}
	}
	if status == 403 || status >= 300 && status < 400 {
		return blocked("Verification blocked", "Open Discord on a supported device to review verification requirements.", prefix+"blocked")
	}
	if path == "/auth/login" {
		return &AuthError{Help: "Check your login details and any verification email from Discord.", Ref: prefix + "rejected"}
	}
	// Older responses use a top-level field array rather than an integer
	// error code. Never display it, even when the text looks like a code.
	if verifying && (present(wire.Errors["code"]) || len(wire.Code) != 0 && wire.Code[0] == '[') {
		return rejected(prefix + "code field")
	}
	if verifying && number == 50035 {
		return &AuthError{Help: "Discord rejected the form. Check the selected method and try a new code.", Ref: prefix + "form"}
	}
	return &AuthError{Help: "Request rejected. Check your verification method or start again.", Ref: prefix + fmt.Sprintf("HTTP %d", status)}
}

package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
	"discodle/internal/vault"
)

// Only synthetic data crosses this transport. It has no dialing capability.
// Neither the request nor a response/error is included in a test diagnostic.
type authExchange struct {
	path, reply string
	status      int
	check       func(*http.Request) bool
}
type authScript struct {
	steps []authExchange
	fault bool
}

func (s *authScript) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	if len(s.steps) != 0 {
		step := s.steps[0]
		s.steps = s.steps[1:]
		if r.URL.Scheme == "https" && r.URL.Host == "discord.com" &&
			r.URL.Path == "/api/v10"+step.path && (step.check == nil || step.check(r)) {
			return &http.Response{StatusCode: step.status, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(step.reply))}, nil
		}
	}
	s.fault = true
	return nil, errors.New("unexpected test exchange")
}

func (s *authScript) attach(a *App) {
	a.newClient = func(session string) *client.Client {
		return client.NewWithTransport(session, s)
	}
	a.api = a.newClient("")
}

func (s *authScript) finish(t *testing.T, a *App, screen string) {
	t.Helper()
	deadline := time.After(90 * time.Second) // Encrypted saves can be slow under ARM emulation.
	for a.busy != "" {
		select {
		case done := <-a.Ready:
			done()
		case <-deadline:
			t.Fatal("auth state transition timed out")
		}
	}
	if s.fault || len(s.steps) != 0 {
		t.Fatal("incorrect sign-in request sequence or data")
	}
	if a.screen != screen {
		t.Fatal("expected the " + screen + " screen")
	}
	a.Render()
}

func (s *authScript) login(t *testing.T, a *App, status int, reply, screen string) {
	t.Helper()
	s.steps = []authExchange{
		{path: "/experiments", status: 200, reply: `{}`},
		{path: "/auth/login", status: status, reply: reply},
	}
	a.login, a.secret = "example@invalid.test", "fixture-password"
	a.signIn()
	s.finish(t, a, screen)
	if a.secret != "" || a.code != "" {
		t.Fatal("password step did not clear input")
	}
}

func answer(method client.Method, expected string, reject bool) authExchange {
	step := authExchange{path: "/auth/mfa/" + string(method), status: 200, reply: `{"token":"fixture-session"}`}
	if reject {
		step.status, step.reply = 400, `{"code":60008,"message":"untrusted-server-text"}`
	}
	step.check = func(r *http.Request) bool {
		var in struct{ Code, Ticket string }
		return r.Body != nil && json.NewDecoder(r.Body).Decode(&in) == nil &&
			in.Code == expected && in.Ticket == "fixture-challenge" && r.Method == "POST"
	}
	return step
}

func profile(id string) authExchange {
	return authExchange{path: "/users/@me", status: 200, reply: `{"id":"` + id + `"}`,
		check: func(r *http.Request) bool {
			return r.Method == "GET" && r.Header.Get("Authorization") == "fixture-session"
		}}
}
func guildsAfterLogin() authExchange {
	return authExchange{path: "/users/@me/guilds", status: 200, reply: `[{"id":"45","name":"Fixture"}]`,
		check: func(r *http.Request) bool {
			return r.Method == "GET" && r.Header.Get("Authorization") == "fixture-session"
		}}
}

const offeredMethods = `{"mfa":true,"totp":true,"backup":true,"sms":true,"ticket":"fixture-challenge"}`

func TestLoginFactorOverrunAndDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		method client.Method
		label  string
		length int
		x, y   int
		symbol string
	}{
		{client.TOTP, "TOTP", 6, 536, 1367, "0"},
		{client.SMS, "SMS", 6, 884, 1091, "6"},
		{client.Backup, "Backup", 8, 68, 1045, "q"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			a := testApp(t)
			var s authScript
			s.attach(a)
			s.login(t, a, 200, offeredMethods, "code")
			a.selectMethod(tc.method)
			if tc.method == client.SMS {
				s.steps = []authExchange{{path: "/auth/mfa/sms/send", status: 200, reply: `{}`}}
				a.sendSMS()
			}
			s.finish(t, a, "code")
			typeRepeated := func(n int) {
				t.Helper()
				for range n {
					a.Tap(tc.x, tc.y)
					a.Render()
				}
			}
			typeRepeated(tc.length + 1)
			if a.code != "" || a.notice == "" || authTarget(a, 536, 670) {
				t.Fatal("extra touch must clear entry and disable Verify")
			}
			a.Tap(536, 670)
			s.finish(t, a, "code") // No request, not even a truncated prefix.
			typeRepeated(tc.length - 1)
			if authTarget(a, 536, 670) {
				t.Fatal("incomplete re-entry enabled verification")
			}
			typeRepeated(1)
			s.steps = []authExchange{answer(tc.method, strings.Repeat(tc.symbol, tc.length), true)}
			a.Tap(536, 670)
			s.finish(t, a, "code")
			if a.diag != "MFA · 60008 · "+tc.label || a.code != "" || a.notice == "" {
				t.Fatal("rejection must identify the submitted factor without leaking entry")
			}
			typeRepeated(1)
			if a.diag != "" || a.notice != "" || len(a.code) != 1 {
				t.Fatal("new entry retained stale rejection feedback")
			}
			s.finish(t, a, "code")
		})
	}
}

func TestLoginRetryAndEncryptedRestart(t *testing.T) {
	a := testApp(t)
	var s authScript
	s.attach(a)
	s.login(t, a, 200, offeredMethods, "code")
	if a.method != client.TOTP || a.field != "code" {
		t.Fatal("expected a focused authenticator number pad")
	}
	for range 6 {
		a.Tap(186, 953)
		a.Render()
	}
	s.steps = []authExchange{answer(client.TOTP, strings.Repeat("1", 6), true)}
	a.Tap(536, 670)
	s.finish(t, a, "code")
	if a.field != "code" || a.code != "" || a.diag == "" || a.pending.Ticket == "" ||
		strings.Contains(a.feedback()+a.diag, "untrusted-server-text") || vault.Exists(a.path) {
		t.Fatal("unsafe or unusable retry after rejection")
	}
	// A new entry starts with a zero and uses repeated taps on the zero key.
	for range 5 {
		a.Tap(536, 1367)
		a.Render()
	}
	a.Tap(186, 953)
	a.Render()
	s.steps = []authExchange{answer(client.TOTP, strings.Repeat("0", 5)+"1", false), profile("42")}
	a.Tap(536, 670)
	a.Tap(536, 670) // Busy verification must not replay.
	s.finish(t, a, "remember")
	if a.code != "" || a.pending.Ticket != "" || vault.Exists(a.path) {
		t.Fatal("MFA data retained or written before consent")
	}
	a.Tap(536, 1004)
	s.finish(t, a, "save")
	a.pass, a.confirm = "synthetic-local-choice", "synthetic-local-choice"
	s.steps = []authExchange{guildsAfterLogin()}
	a.storage(true)
	s.finish(t, a, "guilds")
	if a.vault == nil || a.pass != "" || a.confirm != "" || len(a.db.Servers) != 1 {
		t.Fatal("encrypted session setup failed")
	}
	encrypted, err := os.ReadFile(a.path)
	if err != nil {
		t.Fatal("missing test vault")
	}
	for _, marker := range []string{"fixture-password", "fixture-challenge", "fixture-session", "synthetic-local-choice"} {
		if bytes.Contains(encrypted, []byte(marker)) {
			t.Fatal("plaintext fixture found in vault")
		}
	}
	b, err := New("../../assets", a.path)
	if err != nil || b.screen != "unlock" {
		t.Fatal("session did not persist across restart")
	}
	s.attach(b)
	b.pass = "synthetic-local-choice"
	b.storage(false)
	s.finish(t, b, "guilds")
	if !b.offline || b.db.AccountID != "42" || len(b.db.Servers) != 1 {
		t.Fatal("offline unlock did not restore the checked account")
	}
	s.steps = []authExchange{guildsAfterLogin()}
	b.servers()
	s.finish(t, b, "guilds")
	b.expiredSession()
	s.finish(t, b, "login")
	if !b.reauth {
		t.Fatal("saved session should support reauthentication")
	}
	b.cancelLogin()
	s.finish(t, b, "guilds")
	after, err := os.ReadFile(b.path)
	if err != nil || len(after) == 0 || len(b.db.Servers) != 1 || !b.offline {
		t.Fatal("cancelling expired session recovery lost the saved library")
	}
}

func TestBackupAndSessionCheckRetry(t *testing.T) {
	a := testApp(t)
	var s authScript
	s.attach(a)
	s.login(t, a, 200, offeredMethods, "code")
	a.key("8")
	a.Tap(536, 295)
	s.finish(t, a, "code")
	if a.field != "backup" || a.code != "" || a.method != client.Backup {
		t.Fatal("backup method did not reset the previous entry")
	}
	for range 4 {
		a.key("a")
		a.key("-")
		a.key("6")
	}
	s.steps = []authExchange{
		answer(client.Backup, strings.Repeat("a6", 4), false),
		{path: "/users/@me", status: 503, reply: `{}`},
	}
	a.signIn()
	s.finish(t, a, "sessionCheck")
	if a.code != "" || vault.Exists(a.path) {
		t.Fatal("profile failure retained a recovery code or wrote a session")
	}
	s.steps = []authExchange{profile("42")}
	a.checkAccount()
	s.finish(t, a, "remember")
	s.steps = []authExchange{guildsAfterLogin()}
	a.remember(false)
	s.finish(t, a, "guilds")
	if vault.Exists(a.path) || a.vault != nil {
		t.Fatal("session-only choice caused storage")
	}
}

func TestLoginSMSRequiresExplicitRequest(t *testing.T) {
	a := testApp(t)
	var s authScript
	s.attach(a)
	s.login(t, a, 200, offeredMethods, "code")
	a.selectMethod(client.SMS)
	s.finish(t, a, "code")
	if a.smsSent {
		t.Fatal("selecting SMS should not send a text")
	}
	s.steps = []authExchange{{path: "/auth/mfa/sms/send", status: 200, reply: `{}`}}
	a.sendSMS()
	s.finish(t, a, "code")
	if !a.smsSent || a.field != "code" {
		t.Fatal("requested SMS did not make numeric verification available")
	}
	for range 6 {
		a.key("4")
	}
	s.steps = []authExchange{answer(client.SMS, strings.Repeat("4", 6), false), profile("42")}
	a.signIn()
	s.finish(t, a, "remember")
}

func TestLoginChallengeRestartAndCancel(t *testing.T) {
	a := testApp(t)
	var s authScript
	s.attach(a)
	s.login(t, a, 400, `{"captcha_key":["untrusted-server-text"]}`, "challenge")
	if a.challenge == nil || a.pending.Ticket != "" || vault.Exists(a.path) ||
		strings.Contains(a.challenge.Title+a.challenge.Help+a.challenge.Ref, "untrusted-server-text") {
		t.Fatal("unsafe CAPTCHA challenge handling")
	}
	a.Tap(536, 1004)
	s.finish(t, a, "login")
	s.login(t, a, 200, offeredMethods, "code")
	a.key("7")
	a.Hide(true)
	if a.code != "" {
		t.Fatal("suspending left verification input in the editor")
	}
	a.Hide(false)
	a.cancelLogin()
	s.finish(t, a, "login")
	if a.code != "" || a.pending.Ticket != "" || a.challenge != nil || vault.Exists(a.path) {
		t.Fatal("cancelled login retained authentication state")
	}
}

func TestLoginProtectsExistingOfflineAccount(t *testing.T) {
	a := sample(t)
	var s authScript
	s.attach(a)
	a.db.AccountID, a.db.Session = "42", "old-synthetic-session"
	a.pass, a.confirm = "synthetic-local-choice", "synthetic-local-choice"
	a.storage(true)
	s.finish(t, a, "settings")
	a.expiredSession()
	s.finish(t, a, "login")
	before, err := os.ReadFile(a.path)
	if err != nil || len(before) == 0 {
		t.Fatal("expected an original saved session")
	}
	unchanged := func() {
		t.Helper()
		after, err := os.ReadFile(a.path)
		if err != nil || !bytes.Equal(before, after) || a.db.AccountID != "42" || a.db.Books["40"] == nil {
			t.Fatal("unconfirmed authentication changed the offline account")
		}
	}
	s.login(t, a, 200, offeredMethods, "code")
	a.code = strings.Repeat("2", 6)
	s.steps = []authExchange{{path: "/auth/mfa/totp", status: 400, reply: `{"code":60006}`}}
	a.signIn()
	s.finish(t, a, "challenge")
	if a.pending.Ticket != "" || a.code != "" || a.verifiedSession != "" {
		t.Fatal("expired sign-in state was not cleared")
	}
	unchanged()
	a.restartLogin()

	// A second account requires a deliberate choice before replacement.
	for _, replace := range []bool{false, true} {
		s.login(t, a, 200, offeredMethods, "code")
		a.code = strings.Repeat("3", 6)
		s.steps = []authExchange{answer(client.TOTP, a.code, false), profile("77")}
		a.signIn()
		s.finish(t, a, "remember")
		unchanged()
		if replace {
			s.steps = []authExchange{guildsAfterLogin()}
			a.Tap(536, 1004)
			s.finish(t, a, "guilds")
			if a.db.AccountID != "77" || len(a.db.Books) != 0 || len(a.db.Rooms) != 0 || len(a.db.Recent) != 0 {
				t.Fatal("account switch mixed the old and new library")
			}
		} else {
			a.Tap(536, 1144)
			s.finish(t, a, "guilds")
			unchanged()
			a.expiredSession()
			s.finish(t, a, "login")
		}
	}
	var recovered library
	if _, err := vault.Open(a.path, "synthetic-local-choice", &recovered); err != nil ||
		recovered.AccountID != "77" || len(recovered.Books) != 0 || len(recovered.Rooms) != 0 {
		t.Fatal("replacement was not committed safely to the vault")
	}
}

func TestLoginLegacyBindingAndSameAccountRenewal(t *testing.T) {
	a := sample(t)
	var s authScript
	s.attach(a)
	a.db.Session = t.Name()
	phrase := strings.Repeat("local", 3)
	a.pass, a.confirm = phrase, phrase
	a.storage(true)
	s.finish(t, a, "settings")
	a.move("guilds")
	a.api = a.newClient(a.db.Session)
	s.steps = []authExchange{
		{path: "/users/@me", status: 200, reply: `{"id":"42"}`},
		{path: "/users/@me/guilds", status: 200, reply: `[]`},
	}
	a.servers()
	s.finish(t, a, "guilds")
	if a.db.AccountID != "42" {
		t.Fatal("legacy session not bound on Sync")
	}
	a.expiredSession()
	s.login(t, a, 200, offeredMethods, "code")
	a.code = strings.Repeat("1", 6)
	s.steps = []authExchange{answer(client.TOTP, a.code, false), profile("42"), guildsAfterLogin()}
	a.signIn()
	s.finish(t, a, "guilds")
	var restored library
	if _, err := vault.Open(a.path, phrase, &restored); err != nil || restored.AccountID != "42" ||
		restored.Session == "" || restored.Session == t.Name() || restored.Books["40"] == nil || a.reauth {
		t.Fatal("same-account renewal failed to preserve the offline library")
	}
}

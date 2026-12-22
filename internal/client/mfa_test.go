package client

import (
	"errors"
	"image"
	"net/http"
	"strings"
	"testing"
)

// Wire contracts, not live login attempts. Fixtures are deliberately synthetic;
// never format an auth result, error, HTTP request, or body into a test failure.
// https://docs.discord.food/authentication#verify-mfa-login
// https://docs.discord.food/authentication#send-mfa-sms
// https://docs.discord.food/topics/errors#multi-factor-authentication
const (
	mfaFixtureUser = "123456789012345678"
	mfaSuccess     = `{"user_id":"` + mfaFixtureUser + `","token":"` + session + `"}`
	mfaTOTPOnly    = `{"mfa":true,"totp":true,"ticket":"test-pending"}`
)

func mfaBootstrap() exchange {
	return exchange{method: "GET", url: base + "/experiments", public: true, status: 200, response: `{}`}
}

func mfaExchange(method, code string, status int, result string) exchange {
	return exchange{
		method: "POST", url: base + "/auth/mfa/" + method, public: true,
		payload: `{"ticket":"test-pending","code":"` + code + `"}`,
		status:  status, response: result,
	}
}

func mfaSessionCheck() exchange {
	return exchange{method: "GET", url: base + "/users/@me", status: 200,
		response: `{"id":"` + mfaFixtureUser + `","username":"fixture"}`}
}

func mfaBegin(t *testing.T, c *Client) Login {
	t.Helper()
	stage, err := c.Login("fixture", "unused")
	if err != nil || !stage.MFA || stage.Token != "" || c.token != "" {
		t.Fatal("expected an unauthenticated pending challenge")
	}
	return stage
}

func mfaComplete(t *testing.T, c *Client, prev Login, method Method, code string) {
	t.Helper()
	r, err := c.VerifyMFA(prev, method, code)
	if err != nil || r.MFA || r.Token == "" || c.token != "" {
		t.Fatal("expected a provisional, not yet authenticated result")
	}
	id, err := c.CheckSession()
	if err != nil || id != mfaFixtureUser || c.token != session {
		t.Fatal("identity check did not activate the session")
	}
}

func TestMFABackupAndMethodGating(t *testing.T) {
	// Never require an authenticator when the user was only offered recovery.
	c := scripted(t, "", mfaBootstrap(),
		signIn(200, `{"mfa":true,"backup":true,"ticket":"test-pending"}`),
		mfaExchange("backup", "0a34B6d8", 200, mfaSuccess), mfaSessionCheck())
	prev := mfaBegin(t, c)
	if !prev.Backup || prev.TOTP || prev.SMS {
		t.Fatal("wrong available methods")
	}
	if _, err := c.VerifyMFA(prev, TOTP, "012345"); err == nil {
		t.Fatal("accepted an unoffered authenticator")
	}
	if err := c.SendSMS(prev); err == nil {
		t.Fatal("requested SMS without enrollment")
	}
	for _, invalid := range []string{"", "1234567", "1234_678", "123456789"} {
		if _, err := c.VerifyMFA(prev, Backup, invalid); err == nil {
			t.Fatal("accepted a malformed recovery code")
		}
	}
	mfaComplete(t, c, prev, Backup, " 0a34-B6d8 ")
	if _, err := c.VerifyMFA(prev, Backup, "0a34B6d8"); err == nil {
		t.Fatal("accepted an already completed sign-in")
	}
}

func TestMFAFieldAndProfileChallenges(t *testing.T) {
	for _, response := range []string{
		`{"code":["untrusted"]}`,
		`{"code":50035,"errors":{"code":{"_errors":[{"message":"untrusted"}]}}}`,
	} {
		err := authProblem("/auth/mfa/totp", http.StatusBadRequest, []byte(response))
		var cause *AuthError
		if !errors.As(err, &cause) || cause.Restart || cause.Ref != "MFA · code field" ||
			strings.Contains(cause.Help, "untrusted") {
			t.Fatal("field rejection must be safe and retryable")
		}
	}
	check := mfaSessionCheck()
	check.response = `{"id":"` + mfaFixtureUser + `","required_actions":["update_password"]}`
	digits := strings.Repeat("0", 6)
	c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly), mfaExchange("totp", digits, 200, mfaSuccess), check)
	prev := mfaBegin(t, c)
	if _, err := c.VerifyMFA(prev, TOTP, digits); err != nil {
		t.Fatal("synthetic verification failed")
	}
	if _, err := c.CheckSession(); !errors.Is(err, ErrChallenge) || c.token != "" || c.login != nil {
		t.Fatal("profile with a required action was accepted")
	}
}

func TestMFASMSExplicitSend(t *testing.T) {
	send := exchange{method: "POST", url: base + "/auth/mfa/sms/send", public: true,
		payload: `{"ticket":"test-pending"}`, status: 200, response: `{"phone":"masked"}`}
	c := scripted(t, "", mfaBootstrap(),
		signIn(200, `{"mfa":true,"sms":true,"ticket":"test-pending"}`),
		send, mfaExchange("sms", "000123", 200, mfaSuccess), mfaSessionCheck())
	prev := mfaBegin(t, c)
	if !prev.SMS || prev.TOTP || prev.Backup {
		t.Fatal("expected only SMS")
	}
	if _, err := c.VerifyMFA(prev, SMS, "000123"); err == nil {
		t.Fatal("SMS verification ran before the explicit send")
	}
	if err := c.SendSMS(prev); err != nil {
		t.Fatal("explicit SMS request failed")
	}
	if err := c.SendSMS(prev); err == nil {
		t.Fatal("second immediate tap sent another SMS")
	}
	mfaComplete(t, c, prev, SMS, "000123")
}

func TestMFACancelDiscardsPendingTransaction(t *testing.T) {
	c := scripted(t, "", mfaBootstrap(),
		signIn(200, `{"mfa":true,"totp":true,"backup":true,"sms":true,"ticket":"test-pending"}`))
	prev := mfaBegin(t, c)
	c.CancelLogin()
	if _, err := c.VerifyMFA(prev, TOTP, "000123"); err == nil {
		t.Fatal("accepted a cancelled verification attempt")
	}
	if err := c.SendSMS(prev); err == nil {
		t.Fatal("requested SMS from a cancelled attempt")
	}
}

func TestMFANewerLoginSupersedesEarlierAttempt(t *testing.T) {
	c := scripted(t, "", mfaBootstrap(),
		signIn(200, `{"mfa":true,"totp":true,"ticket":"test-pending","login_instance_id":"previous"}`),
		mfaBootstrap(), signIn(200, mfaTOTPOnly),
		mfaExchange("totp", "000123", 200, mfaSuccess), mfaSessionCheck())
	earlier := mfaBegin(t, c)
	current := mfaBegin(t, c)
	// Even an otherwise identical ticket must be bound to its own instance.
	if _, err := c.VerifyMFA(earlier, TOTP, "000123"); err == nil {
		t.Fatal("an earlier login instance completed a newer challenge")
	}
	current.Backup = true
	if _, err := c.VerifyMFA(current, Backup, "00112233"); err == nil {
		t.Fatal("caller expanded the server's allowed methods")
	}
	mfaComplete(t, c, current, TOTP, "000123")
}

func TestMFAManualRetry(t *testing.T) {
	c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly),
		mfaExchange("totp", "001234", 400, `{"code":60008,"message":"private-server-text"}`),
		mfaExchange("totp", "005678", 200, mfaSuccess), mfaSessionCheck())
	prev := mfaBegin(t, c)
	for _, invalid := range []string{"", "12345", "1234567", "00abc0"} {
		if _, err := c.VerifyMFA(prev, TOTP, invalid); err == nil {
			t.Fatal("accepted a malformed authenticator code")
		}
	}
	result, err := c.VerifyMFA(prev, TOTP, "001234")
	var reason *AuthError
	if !errors.As(err, &reason) || reason.Restart || result.Token != "" || c.token != "" {
		t.Fatal("rejection should permit an explicit new code on the same ticket")
	}
	for _, private := range []string{"private-server-text", "001234", "test-pending"} {
		if strings.Contains(err.Error(), private) {
			t.Fatal("authentication diagnostic leaked private data")
		}
	}
	mfaComplete(t, c, prev, TOTP, "005678")
}

func TestMFAExpiredTicketRequiresLogin(t *testing.T) {
	for _, code := range []string{"60006", "60009"} {
		t.Run(code, func(t *testing.T) {
			c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly),
				mfaExchange("totp", "001234", 400, `{"code":`+code+`}`))
			prev := mfaBegin(t, c)
			_, err := c.VerifyMFA(prev, TOTP, "001234")
			var reason *AuthError
			if !errors.As(err, &reason) || !reason.Restart || c.token != "" {
				t.Fatal("expired ticket did not end attempt")
			}
			if _, err := c.VerifyMFA(prev, TOTP, "005678"); err == nil {
				t.Fatal("reused expired ticket")
			}
		})
	}
}

func TestMFABlockedVerification(t *testing.T) {
	for _, step := range []exchange{
		mfaExchange("totp", "001234", 400, `{"captcha_key":["required"]}`),
		mfaExchange("totp", "001234", 403, `{"code":40002}`),
		mfaExchange("totp", "001234", 200, `{"token":"candidate","required_actions":["verify"]}`),
		mfaExchange("totp", "001234", 200, `{"token":"candidate","mfa":true,"ticket":"next"}`),
		mfaExchange("totp", "001234", 200, `{"token":"candidate","suspended_user_token":"blocked"}`),
		mfaExchange("totp", "001234", 200, `{"token":"candidate","captcha_sitekey":"required"}`),
	} {
		c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly), step)
		prev := mfaBegin(t, c)
		r, err := c.VerifyMFA(prev, TOTP, "001234")
		if !errors.Is(err, ErrChallenge) || r.Token != "" || c.token != "" {
			t.Fatal("verification challenge promoted a session")
		}
		if _, err := c.VerifyMFA(prev, TOTP, "001234"); err == nil {
			t.Fatal("blocking challenge left old verification active")
		}
	}
}

func TestMFANewLocationAndAccountChallenges(t *testing.T) {
	for _, step := range []exchange{
		signIn(400, `{"login":["New location detected; verify your email."]}`),
		signIn(400, `{"code":70007}`),
		signIn(200, `{"required_actions":["update_password"]}`),
		signIn(200, `{"mfa":true,"ticket":"test-pending","webauthn":"required"}`),
	} {
		c := scripted(t, "", mfaBootstrap(), step)
		r, err := c.Login("fixture", "unused")
		var cause *AuthError
		if !errors.Is(err, ErrChallenge) || !errors.As(err, &cause) || !cause.Restart || r.Token != "" || c.token != "" {
			t.Fatal("blocking account check must not continue to MFA or chat")
		}
	}
}

func TestMFAAuthenticatedStepUpIsNotLogin(t *testing.T) {
	c := scripted(t, session,
		exchange{method: "GET", url: guildList, status: 401, response: `{"code":60003}`},
		exchange{method: "GET", url: guildList, status: 200, response: `[]`})
	if _, err := c.Guilds(); !errors.Is(err, ErrStepUp) || errors.Is(err, ErrExpired) {
		t.Fatal("authenticated verification misclassified as an expired login")
	}
	if _, err := c.Guilds(); err != nil {
		t.Fatal("step-up invalidated the active session")
	}
}

func TestMFABackupNetworkLossNoAutomaticResend(t *testing.T) {
	c := scripted(t, "", mfaBootstrap(),
		signIn(200, `{"mfa":true,"totp":true,"backup":true,"ticket":"test-pending"}`),
		mfaExchange("backup", "01020304", 0, ""))
	prev := mfaBegin(t, c)
	result, err := c.VerifyMFA(prev, Backup, "0102 0304")
	if err == nil || result.Token != "" || c.token != "" || strings.Contains(err.Error(), "private-transport-diagnostic") {
		t.Fatal("unexpected behavior after ambiguous recovery-code delivery")
	}
}

func TestMFAAnonymousStateBoundToLogin(t *testing.T) {
	first := mfaBootstrap()
	first.response = `{"fingerprint":"synthetic-device"}`
	first.headers = http.Header{"Set-Cookie": {"device=one; Path=/; Secure; HttpOnly"}}
	second := signIn(200, `{"mfa":true,"totp":true,"ticket":"test-pending","login_instance_id":"test-instance"}`)
	second.headers = http.Header{"Set-Cookie": {"device=two; Path=/; Secure; HttpOnly"}}
	verify := mfaExchange("totp", "010101", 200, mfaSuccess)
	verify.payload = `{"ticket":"test-pending","code":"010101","login_instance_id":"test-instance"}`
	c := scripted(t, "", first, second, verify, mfaSessionCheck(),
		exchange{method: "GET", url: guildList, status: 200, response: `[]`},
		exchange{method: "GET", url: previewURL, status: 200, public: true,
			response: pngBody(t, image.NewGray(image.Rect(0, 0, 1, 1)))})
	check := c.http.Transport
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case base + "/auth/login", base + "/auth/mfa/totp":
			want := "one"
			if req.URL.String() == base+"/auth/mfa/totp" {
				want = "two"
			}
			cookie, err := req.Cookie("device")
			if err != nil || cookie.Value != want || req.Header.Get("X-Fingerprint") != "synthetic-device" {
				t.Error("anonymous login state did not follow the same attempt")
			}
			// scripted checks that all *other* private headers are absent.
			req = req.Clone(req.Context())
			req.Header.Del("Cookie")
		default:
			if len(req.Header.Values("Cookie")) != 0 || len(req.Header.Values("X-Fingerprint")) != 0 {
				t.Error("anonymous state escaped the login request scope")
			}
		}
		return check.RoundTrip(req)
	})
	prev := mfaBegin(t, c)
	mfaComplete(t, c, prev, TOTP, "010101")
	if _, err := c.Guilds(); err != nil {
		t.Fatal("authenticated API call failed")
	}
	if _, err := c.Preview(t.Context(), Attachment{URL: previewURL, Type: "image/png"}); err != nil {
		t.Fatal("anonymous image failed")
	}
}

func TestMFARecoverIdentityCheckWithoutRepeatingCode(t *testing.T) {
	for _, status := range []int{0, http.StatusServiceUnavailable} {
		failed := mfaSessionCheck()
		failed.status, failed.response = status, ""
		c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly),
			mfaExchange("totp", "000001", 200, mfaSuccess), failed, mfaSessionCheck(),
			exchange{method: "GET", url: guildList, status: 200, response: `[]`})
		prev := mfaBegin(t, c)
		if _, err := c.VerifyMFA(prev, TOTP, "000001"); err != nil {
			t.Fatal("fixture verification failed")
		}
		if _, err := c.CheckSession(); err == nil || c.token != "" {
			t.Fatal("transient identity failure incorrectly activated a session")
		}
		if _, err := c.Guilds(); err == nil {
			t.Fatal("provisional session escaped identity validation")
		}
		// Retrying the read must not send another password or one-time code.
		if id, err := c.CheckSession(); err != nil || id != mfaFixtureUser {
			t.Fatal("could not retry identity check")
		}
		if _, err := c.Guilds(); err != nil {
			t.Fatal("verified session not usable")
		}
	}
}

func TestMFARejectIdentityOrSessionMismatch(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized} {
		check := mfaSessionCheck()
		check.status = status
		check.response = `{"id":"987654321098765432","username":"different"}`
		c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly),
			mfaExchange("totp", "010101", 200, mfaSuccess), check)
		prev := mfaBegin(t, c)
		if _, err := c.VerifyMFA(prev, TOTP, "010101"); err != nil {
			t.Fatal("fixture verification failed")
		}
		if id, err := c.CheckSession(); err == nil || id != "" || c.token != "" {
			t.Fatal("rejected or unrelated account authorized")
		}
		if _, err := c.CheckSession(); err == nil {
			t.Fatal("explicitly rejected session remained retryable")
		}
	}
}

func TestMFASpentLoginBucketDoesNotBlockTOTP(t *testing.T) {
	start := signIn(200, mfaTOTPOnly)
	start.headers = http.Header{
		"X-Ratelimit-Remaining":   {"0"},
		"X-Ratelimit-Reset-After": {"60"},
	}
	c := scripted(t, "", mfaBootstrap(), start, mfaExchange("totp", "001234", 200, mfaSuccess), mfaSessionCheck())
	prev := mfaBegin(t, c)
	mfaComplete(t, c, prev, TOTP, "001234")
}

func TestMFARespectRateLimitWithoutAutoResend(t *testing.T) {
	c := scripted(t, "", mfaBootstrap(), signIn(200, mfaTOTPOnly),
		mfaExchange("totp", "001234", 429, `{"retry_after":90}`))
	prev := mfaBegin(t, c)
	for _, code := range []string{"001234", "005678"} {
		if _, err := c.VerifyMFA(prev, TOTP, code); err == nil || c.token != "" {
			t.Fatal("rate-limited sign-in unexpectedly succeeded")
		}
	}
}

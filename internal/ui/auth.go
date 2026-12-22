package ui

import (
	"context"
	"errors"
	"strings"

	"discodle/internal/client"
)

// Sign-in state is deliberately separate from library. A failed or interrupted
// attempt must never replace a previously unlocked account or its offline data.
func (a *App) clearAuth() {
	a.login, a.secret, a.code, a.pass, a.confirm = "", "", "", "", ""
	a.pending, a.method, a.smsSent = client.Login{}, "", false
	a.challenge, a.diag = nil, ""
	a.verifiedSession, a.verifiedID = "", ""
}

func (a *App) restartLogin() {
	a.closeClient()
	a.clearAuth()
	a.move("login")
	a.full = true
}

func (a *App) cancelLogin() {
	a.restartLogin()
	if a.reauth {
		a.reauth, a.offline, a.lost = false, true, false
		a.move("guilds")
		a.notice = "Offline copy. Sync to sign in again."
	}
}

func (a *App) expiredSession() {
	a.resetViews()
	a.reauth = a.vault != nil
	if !a.reauth {
		a.db = empty()
		a.settle()
	}
	a.restartLogin()
	a.notice = "Session expired. Sign in again."
}

func (a *App) selectMethod(method client.Method) {
	if !a.pending.Offers(method) {
		return
	}
	a.method, a.code, a.diag, a.notice = method, "", "", ""
	switch {
	case method == client.Backup:
		a.edit("backup")
	case method == client.SMS && !a.smsSent:
		a.edit("")
	default:
		a.edit("code")
	}
}

func (a *App) sendSMS() {
	if a.busy != "" || a.method != client.SMS || !a.pending.SMS {
		return
	}
	attempt := a.pending
	a.diag = ""
	a.write("Requesting SMS…", "Stopped waiting. A code may still arrive.", func(_ context.Context, api *client.Client) func() {
		err := api.SendSMS(attempt)
		return func() {
			if err != nil {
				a.authFailure("SMS", err)
				return
			}
			a.smsSent = true
			a.selectMethod(client.SMS)
			a.notice = "SMS requested. Check your phone."
		}
	})
}

func (a *App) signIn() {
	if a.busy != "" || (a.screen != "login" && a.screen != "code") {
		return
	}
	attempt, method := a.pending, a.method
	account, password, code := strings.TrimSpace(a.login), a.secret, a.code
	stage, label := "Login", "Signing in…"
	a.diag = ""
	if a.screen == "code" {
		if !attempt.Offers(method) || method == client.SMS && !a.smsSent {
			return
		}
		length := 6
		if method == client.Backup {
			length = 8
		}
		if len(code) != length {
			a.notice = "Enter a complete code."
			return
		}
		stage, label = "MFA", "Verifying…"
	} else {
		if account == "" || password == "" {
			a.notice = "Enter your email or phone and password."
			return
		}
		a.edit("")
	}
	if !a.online() {
		a.notice = client.ErrNoNetwork.Error() // What was typed stays.
		return
	}
	a.secret, a.code = "", ""
	a.write(label, "Stopped waiting. Discord may have received the sign-in.", func(_ context.Context, api *client.Client) func() {
		var result client.Login
		var err error
		if method == "" {
			result, err = api.Login(account, password)
		} else {
			result, err = api.VerifyMFA(attempt, method, code)
		}
		return func() {
			if err != nil {
				a.authFailure(stage, err)
				return
			}
			a.clearAuth()
			a.full = true
			if result.MFA {
				a.pending = result
				a.move("code")
				a.selectMethod(result.Preferred())
				return
			}
			a.verifiedSession = result.Token
			a.move("sessionCheck")
			a.checkAccount()
		}
	})
}

func (a *App) authFailure(stage string, err error) {
	var issue *client.AuthError
	if errors.As(err, &issue) && issue.Restart || errors.Is(err, client.ErrChallenge) ||
		errors.Is(err, client.ErrStepUp) || errors.Is(err, client.ErrExpired) || errors.Is(err, client.ErrDenied) {
		a.api.CancelLogin()
		a.clearAuth()
		if issue == nil {
			issue = &client.AuthError{Title: "Verification required", Help: "Open Discord on a supported device, then start a new sign-in.", Ref: stage + " · verification"}
			if errors.Is(err, client.ErrExpired) || errors.Is(err, client.ErrDenied) {
				issue.Title = "Session not accepted"
				issue.Help = "Discord did not accept the new session. No changes were saved. Start a new sign-in."
				issue.Ref = stage + " · rejected"
			}
		}
		a.challenge = issue
		a.move("challenge")
		a.full = true
		return
	}
	// The client only returns local, sanitized diagnostics, never response text.
	a.diag, a.notice = stage, explain(err)
	if issue != nil {
		a.diag = issue.Ref
		if stage == "MFA" && issue.Ref == "MFA · 60008" {
			// The same server error can follow several different methods.
			// Only identify the endpoint we used, not a presumed cause.
			switch a.method {
			case client.TOTP:
				a.diag += " · TOTP"
			case client.Backup:
				a.diag += " · Backup"
			case client.SMS:
				a.diag += " · SMS"
			}
		}
	}
	if stage == "MFA" && a.method == client.Backup && err == client.ErrOffline {
		a.notice = "Connection lost. This backup code may have been used."
	}
	if stage == "Login" {
		a.edit("password")
	}
}

// Retry only the identity lookup after an ambiguous connection failure. Never
// re-submit the password, consume a second recovery code or request an SMS.
func (a *App) checkAccount() {
	if a.busy != "" || a.screen != "sessionCheck" || a.verifiedSession == "" {
		return
	}
	a.diag = ""
	a.read("Checking session…", func(_ context.Context, api *client.Client) func() {
		id, err := api.CheckSession()
		return func() {
			if err != nil {
				a.authFailure("Session", err)
				return
			}
			a.verifiedID = id
			a.move("remember")
			if a.reauth {
				if id == a.db.AccountID {
					a.remember(true)
				}
				return
			}
			a.db = empty()
			a.settle()
			a.db.AccountID, a.db.Session = id, a.verifiedSession
			a.clearAuth()
		}
	})
}

func (a *App) checkScreen() {
	a.icon("lock", 536, 330, 83, black)
	a.center(536, 542, -49, tr("Confirm your session"), black)
	a.authFeedback(675)
	if a.busy == "" {
		a.center(536, 851, 31, tr("Retry checks the session without sending another code."), secondary)
		a.pill(204, 951, 664, 106, tr("Retry check"), true, a.checkAccount)
	}
	a.pill(204, 1091, 664, 106, tr("Cancel sign-in"), false, a.cancelLogin)
	a.flag(leaves)
}

func (a *App) remember(save bool) {
	if a.reauth {
		if !save {
			a.cancelLogin()
			return
		}
		if a.vault == nil || a.verifiedID == "" || a.verifiedSession == "" {
			return
		}
		next := empty()
		if a.db.AccountID == a.verifiedID {
			next = a.db
		}
		next.AccountID, next.Session = a.verifiedID, a.verifiedSession
		if err := a.vault.Save(next); err != nil {
			a.notice = "Could not save. Your previous offline copy is unchanged."
			return
		}
		a.db = next
		a.settle()
	} else if save {
		a.returnTo = "remember"
		a.move("save")
		return
	}
	a.startReading()
}

func (a *App) startReading() {
	a.clearAuth()
	a.returnTo, a.reauth, a.offline = "", false, false
	a.move("guilds")
	a.servers()
}

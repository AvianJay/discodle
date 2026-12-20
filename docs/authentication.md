# Sign-in on the Paperwhite · 0.3.2

**Physical validation is pending.** On 0.3.1, the Kindle reached the authenticator screen but a current code appeared to fail. That build showed the same generic error for several different failures. This does **not** establish that Discord rejected the six digits. On a fresh sign-in, check whether verification reaches **Stay signed in?** and then opens the server list.

## If a current code fails

1. Use the Discord entry for the correct account in your authenticator. Check automatic time on the **phone** that generates the code. The Kindle submits the digits; it does not generate them. The Kindle still needs Wi-Fi and a correct clock for HTTPS.
2. Choose **Authenticator**. Enter a newly rotated six-digit code, including leading zeroes. Check the six progress marks and tap **Verify** once.
3. Use the **stage and short diagnostic label**, not a screenshot or log, to distinguish the outcomes:

| Result | What to do |
| --- | --- |
| `MFA · 60008` | Discord rejected that factor. Check the account and timing before one fresh attempt. Do not repeatedly submit the same code. |
| `MFA · 60006`, `MFA · 60009` or `MFA · ticket` | The sign-in attempt is no longer valid. Start again; changing the digits alone won't repair it. |
| Rate limit or service unavailable | Wait for the indicated delay or service recovery. No automatic code resubmission. |
| CAPTCHA, passkey-only, phone or email verification, account action | Stop. Complete any legitimate check in official Discord on a supported device. Start a new attempt on Kindle. A challenge may recur; approval elsewhere is not automatically transferred. |
| **Confirm your session** | If connectivity failed after verification, tap **Retry check**. This checks identity without submitting another code. A profile mismatch must not open chat or save the new session. |
| Server list failed to load | Sign-in and loading servers are separate steps. Check Wi-Fi and tap **Sync** before attempting another login. |

Keep all credentials on your own devices. Never share a password, authenticator or recovery code, login link, session material, local passphrase, vault, or request/response dump. The short diagnostic is **not** the number you typed.

## What changed

The 0.3.1 TOTP request already kept the code as text and forwarded the login instance identifier when present. Version 0.3.2 binds the offered methods, attempt identifiers, in-memory cookies and any server-issued fingerprint to a single attempt. Only an offered method is selectable. Login MFA is distinct from additional verification for an already authenticated action. The client checks the returned account identity before accepting a session.

**Save encrypted session** uses a separate local passphrase of at least 10 characters. The encrypted snapshot includes the session credential and offline messages, not your Discord password, one-time codes or local passphrase. **This session only** avoids creating a saved session. Exiting the app is not server-side logout.

## Physical Kindle test grid

Run only applicable cases. Do not deliberately trigger account protections or consume a backup code solely for testing.

| Check | Expected behavior |
| --- | --- |
| Authenticator | Six masked digits, one submission, account check, persistence choice and server list. |
| Backup code, if offered and needed | Select **Backup code** and enter eight letters/digits without the separator. A successful use consumes the code. A timeout is ambiguous; do not replay it blindly. |
| SMS, if offered | Selecting the method sends nothing. **Send SMS code** requests a text; verify the six digits. Resend is throttled. |
| Cancel or switch factor | Previously entered digits do not carry over. Cancelled attempts cannot complete a later sign-in. |
| Encrypted restart | Save, open a conversation, exit, relaunch without Wi-Fi and unlock locally. Restore Wi-Fi and tap **Sync** to verify the session online. Offline access alone does not establish session validity. |
| Session only, without an existing vault | Exit and relaunch. The sign-in screen returns. |
| Saved session expires | The same verified account can renew its session and retain its cache. If the account differs or the old copy has no account ID, use **Keep previous copy** to cancel. **Replace saved session** discards the previous offline messages. |

## Implementation comparison

- [Jai Fastcord](https://github.com/creikey/fastcord/blob/7ae035e0cfecdf401addf0abea04f0489c73c00d/src/discord/auth.jai#L245-L265) separates TOTP, backup and SMS and strips backup-code separators. [Rust Fastcord](https://github.com/AidenNT/fastcord/blob/799e316ae1d173eaf232ca20003a5a1c7ae94e8f/src/discord/password_auth.rs#L286-L357) handles TOTP/SMS and requires a login instance ID. [Discord Userdoccers](https://docs.discord.food/authentication#verify-mfa-login) describes that identifier as optional; Discodle preserves it when supplied.
- [Oxidcord](https://github.com/Master0fFate/oxidcord/blob/db4d8f6f6691a47335c6d12d46caf5e3f1a4aa17/crates/login/src/web_login.rs#L149-L179) uses a desktop web helper. The reviewed [Abaddon](https://github.com/uowuo/abaddon/tree/7b3a4ff97ae6490a15adaa0a792ea9225c4c9e51/src) and [mautrix-discord](https://github.com/mautrix/discord/blob/0dd14c1eec5809db9411ff6758e6cc9e551c6697/commands.go#L166-L234) login paths are not equivalent native password-and-code implementations. These projects are comparison points, not proof of compatibility.
- See [client authentication](../internal/client/auth.go), [sign-in and renewal](../internal/ui/auth.go), [MFA screens](../internal/ui/mfa_view.go) and [access limitations](discord.md). The personal-account protocol is unsupported and can change independently of these implementations.

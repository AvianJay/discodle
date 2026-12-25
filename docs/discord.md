# Discord access and account risk

Discodle is an experimental personal-account client, **not a supported Discord integration**. Discord can challenge, lock, suspend or terminate the account. It is not affiliated with or approved by Discord.

## Why not just “Sign in with Discord”?

See the [QR client comparison](qr-login.md) for the Go bridge, desktop implementations, cancellation requirements and Kindle-specific constraints.

| Option researched | What it actually grants |
| --- | --- |
| [Mobile QR sign-in](https://support.discord.com/hc/en-us/articles/360039213771-QR-Code-Login-FAQ) | Discord documents scanning its own desktop or browser sign-in screen. [Console account linking](https://docs.discord.com/developers/discord-social-sdk/development-guides/account-linking-on-consoles) is a separate, restricted Social SDK flow, not general chat authorization. Discodle does not generate login QR codes or forward a mobile session. |
| [OAuth2](https://docs.discord.com/developers/topics/oauth2#oauth2-scopes) | `identify` and `guilds` can return a profile and basic server list. `messages.read` is for local RPC with a Discord client, not a standalone REST history reader. No documented public grant covers reading arbitrary guild history, posting replies and reacting as the signed-in member. A different sign-in screen cannot change the scopes. |
| [Discord Social SDK](https://support-dev.discord.com/hc/en-us/articles/30127085446039-Introducing-the-Discord-Social-SDK) | Game integrations include DMs and [lobbies with explicitly linked channels](https://docs.discord.com/developers/resources/lobby#link-channel-to-lobby). Reading a lobby requires membership; forwarding a post to a linked channel isn't general channel access. The [SDK terms](https://support-dev.discord.com/hc/en-us/articles/30225844245271-Discord-Social-SDK-Terms) also restrict competing services. |
| [Bot](https://docs.discord.com/developers/bots/overview) or webhook | A server-installed bot can read authorized channels subject to permissions and [Message Content restrictions](https://docs.discord.com/developers/events/gateway#message-content-intent). It acts as the bot, not the reader. An incoming webhook can post, not browse history. Neither fulfills personal-account access. |
| Private client protocol | Observed behavior does not confer authorization. No public compatibility contract, feature guarantee or exemption for an E-Ink client was found. |

## Policy implications

- [Developer Policy, rules 3–4](https://support-dev.discord.com/hc/en-us/articles/8563934450327-Discord-Developer-Policy) prohibits bypassing safeguards and **asking users for passwords or login tokens**. An unofficial password form conflicts with this rule even if it forwards the data only to Discord. Replacing it with a pasted session token would not solve this. Consent, TLS and temporary storage reduce some risks; they do not authorize the flow.
- [Discord Safety](https://discord.com/safety/360044104071-Tips-against-spam-and-hacking) warns that using a user token in an application can lead to suspension or termination. [Automating normal accounts outside approved flows is prohibited](https://support.discord.com/hc/en-us/articles/115002192352-Automated-User-Accounts-Self-Bots). Manual sends, slow polling or read-only use do not establish an exception.
- The [Terms of Service](https://discord.com/terms) restrict unauthorized use, scraping, modification and reverse engineering. Don't mirror servers, impersonate an official client, bypass restrictions or attempt to evade enforcement. Seek written authorization and an approved authentication method **before** live use or distribution. This is an engineering assessment, not legal advice.

## Experimental flow and trust boundary

The application has one direct connection mode. No bot, companion host, or third-party login service is involved.

1. The first launch shows a sign-in form. A subsequent launch with an encrypted offline copy shows a local passphrase prompt instead. Unlock is local. After it succeeds, the client connects by default; disable **Connect after unlock** to stay offline until you request a sync.
2. Direct HTTPS from the Kindle to Discord, not a third-party proxy. [Sign-in](authentication.md) supports password and offered TOTP, backup-code or SMS methods. It does not import tokens, scan QR codes or need the authenticator seed. Stop at CAPTCHA, new-location verification, passkey-only or other unsupported challenges. Do not retry in a loop or disable TLS verification.
3. A successful session holds broad account authority, **not** a narrowly scoped OAuth grant. Messages, replies and reactions are real actions by that person. Persistence is optional and includes the session credential inside the encrypted local file. Losing local session state does not guarantee server-side revocation. If compromise is suspected, use an official client on a trusted device to review sessions, revoke access and change the password.

Research references: Discord Userdoccers' [authentication](https://docs.discord.food/authentication) and [message](https://docs.discord.food/resources/message) notes describe observed private protocol behavior, including multi-step login failures, optional fields and reply references. They are **community observations**, not Discord documentation, an authorization mechanism or a runtime service. Login and data shapes can change independently of the public API version.

## Reading and writing limitations

The design uses REST v10 with a foreground Gateway connection. The following [public message API](https://docs.discord.com/developers/resources/message) constraints inform the reader, but do not grant third-party personal access:

- **Browsing:** Guild membership does not ensure access to every channel. View Channel and Read Message History matter; missing history permission can look like an empty result. A server list does not imply complete thread, forum or DM support.
- **Paging:** The API returns newest first, 1–100 messages per request, with at most one of `before`, `after` or `around`. A network batch is not a screen page. Polling can miss edits, removals and permission changes outside the fetched window. Offline pages may be stale; don't treat them as a complete archive or an indicator of official unread state.
- **Notifications:** Banners and counts are local hints from the foreground connection. They follow the mutes in the account's settings but are not Discord's unread state: nothing is acknowledged, nothing is replayed after a disconnect, and role mentions are not recognized. See [notifications](architecture.md#notifications-038).
- **Writing:** The public create endpoint documents a 2,000-character text limit. Replies need Send Messages, Read Message History and a valid target. A timeout can mean the post succeeded but the response was lost; verify before sending again. Unicode reactions require history access, and starting a new emoji also needs Add Reactions.
- **Editing, deleting, pinning:** Each is one request after an explicit tap, never repeated. Controls appear according to the permissions in the channel list, but Discord decides. Deleting cannot be undone.
- **Mentions:** `allowed_mentions` names exactly the people and roles picked from the list. `@everyone` typed by hand notifies nobody.
- **App commands:** The list of commands and the request that runs one are [observed private endpoints](https://docs.discord.food/interactions/application-commands), not a public API for third parties. Commands run only after a confirming tap.
- **Voice:** Joining, leaving, muting and talking in a voice channel are real actions by the account and visible to everyone there. The voice server's protocol is [documented](https://docs.discord.com/developers/topics/voice-connections) for bots; how a personal account joins is an [observed behavior](https://docs.discord.food/topics/voice-connections). End-to-end encryption is required by Discord and never bypassed. See [voice channels](voice.md).
- **Typing:** Writing a message tells the conversation so, at most once in nine seconds. **Settings → Chat** turns this off.
- **Pictures:** One PNG per message, chosen and confirmed by hand, up to 4 MiB; Discord [documents](https://docs.discord.com/developers/reference#uploading-files) a default limit of 20 MiB per file. The channel must allow attachments. As with text, a timeout can mean the post succeeded.
- **Images:** [Signed attachment URLs expire](https://docs.discord.com/developers/reference#signed-attachment-cdn-urls); a preview can be unavailable until history is refreshed. Do not log these links or send the account credential to a CDN or external URL.
- **Throttling:** [Rate limits](https://docs.discord.com/developers/topics/rate-limits) vary by route and globally. On 429 honor `Retry-After` / `retry_after` in seconds. Stop requests with invalid credentials (401) or denied permissions (403); do not repeatedly retry. An interval is not a guaranteed delivery time.

## Privacy and device safety

[Developer Terms §5](https://support-dev.discord.com/hc/en-us/articles/8562894815383-Discord-Developer-Terms-of-Service) requires protections including encryption of API data at rest, a privacy policy and prompt deletion in specified circumstances. Keep live data in memory or encrypted; never add plaintext message dumps, session files, credentials in command lines, request traces or crash reports. [Screenshots](architecture.md#screenshots-and-pictures-039) are the one deliberate exception: an explicit gesture saves the visible page as an unencrypted PNG, including what other people wrote. Nothing else writes there. Delete them before lending the Kindle, and ask before you post someone else's words in another channel. A retained E-Ink image can be readable after power-off. A jailbroken reader, its input stack and its backups are not secure enclaves. Use only fictional material in screenshots, bug reports and tests. Clearing a local cache does not remove messages from Discord.

## Prior art

- [Discordo](https://github.com/ayn2op/discordo) shows how a text-first interface can reduce visual clutter. A terminal's keyboard focus and continuously moving transcript are poor touch targets, so the reader uses discrete pages and actions instead.
- [Dissent](https://github.com/diamondburned/dissent) demonstrates a native text-focused client with channel organization and image previews. Its desktop GTK4 stack and tab layout are a poor match for a six-inch framebuffer. Its own account-risk warning is relevant; the project's existence does not establish permission.

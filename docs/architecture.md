# Discodle 0.3.5 · implementation notes

## Runtime

```text
Library scriptlet or optional KUALA menu
  → kpm launch discodle → launch.sh → ARMv7 Go executable
    ├─ X11 events → UI state → 1072 × 1448 grayscale page → changed X rectangles
    ├─ one request at a time → HTTPS discord.com/api/v10
    ├─ foreground events → WSS gateway.discord.gg → bounded UI queue
    ├─ visible icons only → HTTPS cdn.discordapp.com (no account header)
    ├─ manual preview → HTTPS cdn.discordapp.com/attachments/ (no account header)
    └─ optional encrypted snapshot → /mnt/us/discodle/reading.v1
```

`cmd/discodle` selects between X events, request completions, Gateway events and one-shot timers. There is no frame clock. `internal/display` uses a full-display window with a Kindle Awesome title set before mapping. A primary pointer release counts as a tap. It does not suspend the Kindle UI or grab raw input. **Listen for a form** still uses a separate, short-lived connection for the explicitly confirmed interaction. See [rich rendering](renderer.md) and [input](ime.md). The app scales the logical page and tap coordinates together if the X geometry differs. Portrait is the target; no live rotation support.

`internal/ui` keeps a single foreground state. [Sign-in](authentication.md) uses a password, optional MFA and an account check before the choice to persist; unlock opens the cached list first, then connects unless disabled. Server → channel → page → post exposes the full text, reactions, reply and optional preview. Compose is an append/backspace editor. There is no animation or scroll physics. Only the event loop applies completed requests. While a REST operation is outstanding the reader still handles visibility, exposure and window close, but ignores action taps to prevent duplicate writes. A slow connection can therefore delay further input.

### Directory order and live events

Membership order is not sidebar order. After loading memberships, Discodle reads [preloaded settings](https://docs.discord.food/resources/user-settings-proto#guild-folders-structure), skips unrelated protobuf fields, and flattens folders in display order. Unknown members of a folder are ignored. New memberships appear before ordered groups. If layout retrieval fails, cached positions are used only for current memberships. Both the icon rail and the server list use the same order. No remote settings are written.

DMs are sorted by last-message snowflake as an unsigned integer, falling back to conversation creation ID. The foreground socket projects [private channel favorites](https://docs.discord.food/resources/user-settings#channel-override-flags) when supplied, not the Favorites pseudo-guild. The optional alphabetical views sort copies. Messages for other DMs move entries without downloading their history. Server messages outside the watched channel are discarded.

The [Gateway protocol](https://docs.discord.com/developers/events/gateway) provides HELLO, heartbeat acknowledgements and sequence-based resume. User-specific events and guild subscriptions follow [observed user protocol behavior](https://docs.discord.food/gateway/gateway-events), not an approved OAuth scope. The reader uses the same Discodle identity as sign-in. Closing, hiding or changing accounts cancels the foreground socket. Short-lived failures have four bounded retries with backoff and jitter.

Version 0.3.5 accepts a sequence of zero in READY and sends it back rather than a null heartbeat. It requests [deduplicated users and a prioritized READY](https://docs.discord.food/gateway/using-gateway#list-of-capabilities) plus per-packet zlib compression. This is not zlib-stream. The reader bounds each message at 8 MiB on the wire and 16 MiB decoded, validates the zlib trailer, and accepts uncompressed JSON too. Larger accounts can still exceed the cap. Loopback tests include mixed formats, corrupt compression, sequence zero and a large split initialization. An optional public HELLO-only test is `go test -count=1 -tags=gatewayprobe ./internal/client -run '^TestPublicGatewayHello$'`. It never sends IDENTIFY or RESUME.

After automatic unlock the first WebSocket failure or an eight-second wait can trigger a single foreground HTTPS read. Fallback polling is restricted to the latest open conversation while online, and is disabled while hidden, composing, reading older pages, busy or connected. REST failure and Gateway failure have separate local diagnostic labels. Close reasons, response bodies, URLs and credentials never become diagnostic strings.

The queue holds eight events. Small, complete active-room posts (up to 32 KiB on the wire) merge into the latest page by ID without duplicating outgoing messages. A short batching window reduces redraws. The UI fetches the latest REST window after subscription gaps, queue overflow, reconnects, edits, deletes, reactions and incomplete events. It defers reconciliation while reading older pages or composing, and stops after access denial. Local changes from pushes are saved together after ten seconds or on hide/exit. Only the selected history and preferences enter the encrypted library, never the Gateway resume session or raw packets.

### Network and cache

`internal/client` sets the API host in the binary, does not follow redirects, uses certificate verification and imports Go's fallback CA set. The timeout is 15 seconds per request. Request headers, bodies, URLs and raw errors are not presented as diagnostics. An exhausted sign-in route does not block a separate factor route, but actual 429s pause API calls. An expired session stops authenticated calls until sign-in. No API action is replayed by an application retry loop.

History uses `before` cursors, 20 newest-first records per request. The layout engine measures line breaks, reply previews, author groups, dates and reactions before packing each screen. Same-author posts less than five minutes apart share an author header unless a new day, reply or page intervenes. Each screen is drawn oldest to newest. Refresh replaces the head, retaining an older tail only when the oldest refreshed record anchors it. A disjoint head discards the old window. Reopening a channel promotes it in an eight-channel cache. Beyond 80 posts the reader keeps one further batch in memory and a trail of cursor IDs, refetching earlier batches when needed. The archive and draft are not written to disk. Manual Sync returns to the head. An unchanged automatic poll skips snapshot writes.

The rail and chat collect visible Discord icon hashes. A separate anonymous worker requests up to six at a time **serially** and posts the batch back to the event loop together. It skips offline and hidden windows. Each static PNG request is bounded at four seconds and 64 KiB. The in-process cache is capped at 72 entries, including generated fallbacks. Profile picture downloads can be turned off independently of attachment previews. The font-independent line icons use cached antialiased masks. Server initials and eight original illustrated portraits are drawn locally.

Storage is opt-in. `internal/vault` authenticates a versioned header and random 16-byte salt. PBKDF2-HMAC-SHA256 (600,000 iterations) derives an AES-256-GCM key from the local passphrase. Each save uses a fresh random nonce. Only ciphertext and the public header reach the temporary file; sync and rename publish it. A wrong passphrase or damaged snapshot does not overwrite the original. The 8 MiB cap is a file limit, not a memory bound. A failed save leaves the prior snapshot available. Flash storage cannot guarantee secure erasure. An unlocked device, running process or retained E-Ink screen can expose private content.

### E-Ink, memory and text

The current and previous gray pages use about 2.96 MiB total at PW4 geometry. The X adapter compares scanlines, groups changed bands and converts them to the X visual in ≤128 KiB staging strips. Explicit cleans synchronize X then try `/usr/sbin/eips -f` if present. There is no direct control of the EPDC waveform. The launcher sets a 56 MiB Go **soft** memory limit, not an RSS guarantee. API bodies are bounded at 3 MiB. Image dimensions are checked before full decode. Only one preview is held at a time.

[Inter](https://github.com/google/fonts/tree/main/ofl/inter) text (weight 460, optical size 16) and strong (690, 18) handle common Latin text. Missing glyphs fall back to bundled [Noto Sans TC](https://github.com/google/fonts/tree/main/ofl/notosanstc) and [Noto Emoji](https://github.com/google/fonts/tree/main/ofl/notoemoji), read via `ReaderAt` at weight 500. All four are static instances generated with `fonttools varLib.instancer`. Their OFL notices are alongside them. `tools/build_ime.py` regenerates the packed tone and phrase dictionary from pinned MIT-licensed McBopomofo data. The KPM package also carries Go runtime and dependency notices.

## Verification record

- 0.3.4: local WebSocket tests cover HELLO/identify, guild subscription, active-room and DM dispatch, heartbeat sequence, resume, queue limits, reconnect and cancellation. UI tests cover unlock with and without auto-connection, folder and favorite ordering, burst coalescing, older pages, drafts, throttling, revocation and HTTPS fallback. Native race checks and emulated ARM client/UI tests passed. Live 0.3.4 behavior still needs a device check.
- For 0.3.3, the HTTP contract tests check Discodle's three public identity fields throughout anonymous login and exclude the sign-in header from authenticated and media requests. Keypad tests cover extra taps, intentional repeats, fresh entry after rejection and separate TOTP, backup and SMS labels.
- For 0.3.2, the native and emulated ARM tests exercised masked keypad taps, retry with leading zeroes, method selection, SMS request gating, backup codes, expired tickets, required actions, profile verification, encrypted restart and account isolation. These use synthetic HTTP responses, not a live Discord account. See [physical checks](authentication.md).
- `go vet ./...`, `go test ./...` and native `go test -race -count=1 ./...` passed. Local HTTP contract tests cover direct sign-in, authenticator challenge, unsupported challenges, guilds, DMs, history, replies, reactions, throttling, failure handling and preview restrictions. No outbound account requests are needed.
- UI tests exercise navigation, Traditional Chinese input, font coverage, pagination, local encrypted restart and offline access. To export the fictional test pages only, set `DISCODLE_RENDER_TEST=1` and run `go test -count=1 ./internal/ui -run 'TestPages|TestRichSurfaces'`. No fixture code is linked into the release.
- Linux X11 integration tests passed at 1072 × 1448 with 8-, 16- and 24-bit Xvfb displays, including pixel readback, touch-equivalent pointer events and window close. On Linux: `DISCODLE_X11_TEST=1 xvfb-run -a -s '-screen 0 1072x1448x16' go test -count=1 ./internal/display`.
- Cross-built with `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0`. Under QEMU user 10.0.13 (`-cpu cortex-a9`), the ARM client and UI test suites passed, including 15 repeated render runs. QEMU 6.2 had intermittent faults at varying instructions in repeated ARM UI tests; those were not reproduced on 10.0.13. This does not establish hardware stability.
- Extracted the actual `.kpkg` and ran its stripped static executable under QEMU and Xvfb. Verified the X title, sign-in screen, keyboard opening and exit. Installer and launcher hooks were separately tested against temporary paths, not installed on a Kindle. A physical PW4 and live authenticated requests remain untested. See [device checklist](platform.md).
- For 0.3.1, also verified the [KPM lifecycle and Library metadata](launcher.md) using the ARM KindleHF KPM executable and two upstream extractor revisions. The [QR comparison](qr-login.md) is a design review, not a new login implementation.

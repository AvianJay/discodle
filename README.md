# Discodle 0.6.0 · Paperwhite 4

Standalone unofficial Discord client for the jailbroken **Kindle Paperwhite 10th generation (2018, PW4)**. KPM installs the ARMv7 program, fonts, Zhuyin dictionary and a **Discodle** Library tile. KUALA is optional. No KOReader, bot, browser or companion server is needed; a link opens in the Kindle's own browser only when you ask.

**Prototype status:** A user confirmed sign-in on a Kindle with 0.3.3 and working manual sync with 0.3.4. The reader reported `READY size` on 0.3.5. Version 0.3.6 streams large Gateway snapshots instead of buffering them in full. Live delivery for that account still needs a physical check. Version 0.3.7 hands links to the Kindle browser and returns; a user confirmed opening a link from a real message and coming back on a PW4 with firmware 5.17.1.0.3. Version 0.3.8 adds notifications for direct messages and mentions while the reader is open. The banner was tried on a PW4 with a made-up message only: no real account has received one yet, and whether Discord delivers a mention from a large server the reader has not opened is unconfirmed. Version 0.3.9 adds screenshots and a picture button; a user confirmed taking a screenshot and sending a picture with the installed release on the same PW4. Version 0.4.0 adds the features listed under [New in 0.4.0](#new-in-040); they ran against scripted responses only and still need a check on a Kindle and with a real account. Version 0.5.0 adds experimental [voice channels](#voice-channels-experimental); a user had a normal conversation through a Bluetooth headset on the same PW4, with a build of the same code. Battery use and physical panel refresh remain unmeasured.

## New in 0.6.0

[繁體中文快速上手](docs/chat-tools-zh-TW.md)

Already using the AvianJay repository? Exit Discodle and enter `;kpm install discodle` in Kindle search. For USB installation, use the package and installer from the same `Discodle-PW4-0.6.0.zip`. See [Install](#install).

- **Chat library / 對話書架**: tap the bookmark beside the directory search box for recent conversations, or the magnifier at the top of a chat to search just that conversation. **All chats** searches the cached conversations together. Try `@Robin map`, `#reading-room` or `2026-06-06`. Words can match in any order. Filter by links, files, mentions or your own posts. The query stays on the Kindle; it never requests more history.
- **Find your place**: tap a result to highlight the post and hold the page still. Tap a long post to see the matching text. **Back to results** restores your search. Tap a reply's quote to jump to a cached original in that chat, then **Back to reply**. Turning the page or syncing ends the jump.
- **Bookmarks / 書籤**: tap the ribbon on a full message or search result. This keeps a text excerpt, not a Discord pin. Read it under **Bookmarks** even after the original falls out of the cache. **Show in chat** works while the original is still cached. The reader keeps up to 64 excerpts of up to 8 KiB each; spoilers stay hidden and private app responses are excluded. A remote change can go unnoticed until the original is refreshed.
- **Drafts / 草稿**: Back keeps committed text, caret position, selected mentions and the reply target. Tap the field again or use **Chat library → Drafts**. One draft per conversation, up to 16; replacing the oldest asks first. The trash icon discards a draft after confirmation. Editing an existing post is separate. A confirmed send clears its draft. Nothing is queued for automatic sending.
- **Quick replies / 常用回覆**: tap the lightning bolt in the editor. Choose a phrase to insert it at the caret, then review before sending. Use **+** to add up to 12 personal replies (240 UTF-16 units each), or the pencil to edit or remove one.
- **Reactions**: the smiley with a **+** opens 160 emoji. Choose one, then confirm adding or removing it. To change one of the five quick reactions instead, tap the shortcut to replace. This only changes the shortcut; underlined emoji are your existing reactions.
- **Reading & drafts / 閱讀與草稿**: the gear in the Chat library or **Settings → Chat** leads to four text sizes, swipe controls and draft storage. Swipe left across the page to advance (older messages in a chat), right to go back. The arrows still work. Tap an image preview to magnify a spot, tap again to center it, use **− / +** up to 4×, and tap the scale to fit.
- **[Bluetooth audio](#voice-channels-experimental)**: choose a paired headset and switch between listening and talking without reconnecting it each time.
- **[Lower memory use](docs/idle.md)**: after five seconds in the background, Discodle releases drawing buffers and cached layouts while keeping your place and draft. Live updates and calls still stop when the window is covered.

**Privacy:** without offline storage, these local items disappear on exit. With offline storage, bookmarks, quick replies and preferences are part of the encrypted copy. **Drafts still disappear on exit unless you separately enable Save drafts offline.** Turning it off removes drafts from the encrypted copy but keeps them for this session. Clearing cached messages leaves these items alone. Older versions do not understand the extra fields and may drop them on save.

## New in 0.5.0

- **[Voice channels](#voice-channels-experimental)** (experimental): listen through Bluetooth headphones and talk with the microphone of a headset.

## New in 0.4.0

- **Traditional Chinese** interface and a choice of **time zone**. A Kindle clock usually runs in UTC, so times were shown hours off.
- **Leaving works at any time.** Back and the power icon respond while Discodle connects or loads. Without a network it says so and waits, and it reconnects by itself after sleep.
- **Profiles**, **channel and DM info**, **pinned messages**.
- **Edit, delete and pin** messages, where you may.
- **Mentions** with a list of names, **app commands**, a **typing** line.
- Large emoji, real headings and italics, and labels for app activities instead of `[No text content]`.
- **Bot** and **server tag** marks beside names.

## Voice channels (experimental)

Discodle can join a **voice channel** and play it through Bluetooth headphones, and use the **microphone** of a headset on a Kindle whose Bluetooth chip allows it. It does this alone, without a phone or a server, and with Discord's end-to-end encryption.

- Pair the headphones in the Kindle's Bluetooth settings first. Then open a server and tap a channel with a loudspeaker.
- **Join and listen** starts without the microphone. Discodle connects the headphones itself for the length of the call. The Kindle shows its Bluetooth as off meanwhile; leave it like that.
- The line with the headphones leads to a list of all that the Kindle is paired with. Tap one to change to it, also during a call.
- **Use microphone** and **Only listen** switch between talking and listening. The headphones stay connected, so that should take about a second.
- **Mute**, **Deafen**, volume, voice detection or a button to hold, and a bar with the call while you read a text channel.
- Leaving or covering Discodle ends the call and closes the microphone. Nothing that is said is stored.

**New in 0.6.0:** one connection for listening and talking, and the list of headphones. In a [local test on a PW4](docs/voice.md#verification), opening the first audio stream took about ten seconds. All four subsequent switches took less than a second on that headset. This was not a live Discord call. Version 0.5.0 uses the Kindle's player for listening and takes up to 17 seconds to turn the microphone on.

**Status of 0.5.0:** joining, staying in and leaving a real channel and coming back after a network loss worked on a PW4. Its owner has had a normal conversation with it, through a Bluetooth headset and its microphone. This was one call with one headset; its delay and sound quality were not measured. During development the Kindle stopped reacting once in a call, and restarted by itself once. The cause of the restart is fixed; that of the other was not found. If the screen no longer reacts, hold the power button for 40 seconds. See [what was checked, how it works and what it does to the Kindle](docs/voice.md).

## Install

Start with [KPM](https://github.com/KindleModding/KPM) supporting v2 packages, stock X11 and working [Library scriptlet integration](https://kindlemodding.org/kindle-dev/scriptlets.html). Enable Wi-Fi for KPM index updates and check the reader's clock.

**Already added the AvianJay repository?** Exit Discodle, enter `;kpm install discodle` in Kindle search or use the terminal command below. Explicit installation also restores a deleted launcher. Wait for indexing, then open **Library → All** or **Documents** and search for **Discodle**. The tile has a panda cover, but the Kindle classifies it as a document, not a book. [Launcher troubleshooting and verification](docs/launcher.md).

**From a Kindle terminal** (kTerm/SSH), add the AvianJay repository once, then install:

```sh
/var/local/kmc/bin/kpm add-repo https://avianjay.sbs/shits/kindle/manifest.json
/var/local/kmc/bin/kpm install discodle
```

Tap the **Discodle** Library entry or run `/var/local/kmc/bin/kpm launch discodle`. The custom repository is independent of KPM's default index.

**USB alternative:**

1. Extract the release ZIP. Copy `discodle.kpkg` to the **root of Kindle USB storage**, next to `documents`. Copy `documents/Install-Discodle.sh` into the existing `documents` folder. For a source build, use the matching files from `dist/`, **not** the installer template under `package/`.
2. Eject safely. Tap **Install Discodle** in the Library. The script checks the package digest and runs KPM without a second confirmation. The checksum detects mismatched files; it is not a publisher signature.
3. Tap **Discodle** in the Library. Once installed, the installer and root `.kpkg` can be removed. Keep the separate `documents/Discodle.sh` launcher.

Alternatively, from a terminal on the Kindle:

```sh
/var/local/kmc/bin/kpm install file:///mnt/us/discodle.kpkg
/var/local/kmc/bin/kpm launch discodle
```

Use the terminal if scriptlets or `sha256sum` are unavailable. The search bar may alter file URIs. The hook replaces known Discodle scriptlets but rejects unrelated or edited files. Don't open two copies against one vault.

## Sign in on the Kindle

1. Enter your email or phone and password. Tap a field for the keyboard; **Shift** toggles capitals and **123** opens symbols.
2. Choose a method offered by Discord: **Authenticator** (six digits, including leading zeroes), **Backup code** (eight letters/digits without the hyphen) or **SMS** (tap **Send SMS code** first). Tap **Verify** once. Changing the method clears the entry.
3. After Discord accepts the sign-in, Discodle checks the account. If the connection drops at **Confirm your session**, **Retry check** does not submit another code. Choose **Save encrypted session** or **This session only**.

**Upgrading from 0.3.3?** Keep the encrypted copy and unlock as usual. No need to sign in again unless Discord has expired the session. For sign-in problems report only the short diagnostic label, never login details, codes, screenshots or logs. See [sign-in troubleshooting](docs/authentication.md).

## Live updates and ordering

- **Live** at the bottom of the chat indicates a foreground Discord Gateway WebSocket. New posts are grouped for 0.7 seconds by default to reduce E-Ink redraws. For edits, reactions, missed events and larger posts, the reader refreshes the current message window. While you read older pages or type, it holds your position. Tap **New activity** to jump to the newest page.
- **Settings → Connection & updates** controls Live updates, Connect after unlock, Fast (0.3 s), Balanced (0.7 s) or Quiet (3 s) grouping and fallback polling. These delays are display batching targets, not delivery guarantees. The circular arrow retries the socket. `READY wire limit` means the incoming WebSocket message exceeded the network cap. `READY decoded limit` means the decompressed data exceeded its separate cap. `REST history` means the latest chat window needs a manual sync. Report only the short label, not a screenshot, log, or session material.
- **Settings → Servers & DMs** controls local sorting and cached DM previews. By default the server rail and directory follow your Discord layout, including the order within each folder. Folders are flattened, not rendered as expandable groups. If settings are unavailable the reader keeps the previous order for current memberships. Tap Sync on the server list to reload it.
- Direct and group messages share one newest-activity list. When Discord supplies DM favorites, they come first. Requests and spam stay at the end. Tap the speech bubbles to return to the top. The optional A–Z views never modify your account.

## Notifications

- While **Live** is connected, a direct or group message from someone else, or a server post that mentions you or `@everyone`, shows a banner at the top for 12 seconds. Tap it to open the conversation, or **×** to put it away. A banner that has only just appeared ignores taps for a moment, so a finger already heading for the header cannot open it by accident. It waits while you type, fill in a form or view a picture, and the conversation you are reading never notifies.
- Counts mark where something is waiting: on the speech bubbles and server icons in the rail, on rows of the DM, server and channel lists, and beside the back arrow in a chat. The **bell** at the top of a list opens up to 14 waiting conversations, newest first. Opening a conversation clears its entry. **Clear all** empties the list.
- Your Discord settings apply. A muted DM or channel and the **Nothing** level are silent, a muted server still lets a mention through, **Suppress @everyone** is honored and `@silent` posts never notify. Role mentions, muted categories, blocked users and Do Not Disturb are not recognized. A server set to **All messages** still notifies for mentions only.
- A mention opens only a channel the reader can list. One in a thread or an age-restricted channel says so instead.
- **Settings → Notifications** turns direct messages, mentions, the banner and message text on or off for this Kindle. The gear on the bell's list opens the same page.
- Notifications exist only while Discodle is open and awake. Nothing arrives during sleep, while the Kindle browser is in front or after exit, and what was missed is not replayed. Nothing is marked as read on Discord, and the list is not saved.

## Read and write

- The **speech bubbles** at the top of the rail open DMs. Tap a server icon for channels, the **grid** for all servers, or the **gear** for settings. Tap a channel category to fold or expand it. Search filters the current list by name or category. Tap the checkmark to keep a filter, then × to clear it.
- **Older** and **Newer** move by one screen. Each page fits the available space, groups consecutive messages from the same sender and reads from top to bottom. Tap the circular arrows to sync and return to the most recent posts. DM previews use cached conversations instead of fetching every inbox.
- Tap the **reply arrow** beside a name or tap an individual post for full text, reply and reaction options. Tap an existing Unicode reaction chip to toggle it; black chips are yours. Tap **Image** for a grayscale preview.
- Tap the bottom **Message** field to write, the smiley for emoji and the paper plane to send. × beside a reply removes the reference without deleting the draft. Tap inside the text to move the caret. Back keeps the draft; the trash icon discards it. A failed send leaves the draft in the editor; a timeout can be ambiguous, so verify before resending. No offline send queue.
- **Mentions**: type `@` or `#` and pick from the list. Only people and roles you pick are notified; a name you type out by hand stays plain text. A reply does not notify its author unless you turn on the bell beside it, or **Settings → Chat → Notify people I reply to**.
- **App commands**: type `/`, pick a command, fill in its fields and tap **Run command**. Nothing is sent before that. Commands that need a file have to be run in Discord. An answer that only you can see needs **Live** and is never saved.
- **Message options**: tap a post, then **Options** (or **···**) to reply, view the profile, mention the author, use an app, edit, pin or delete. Editing is offered for your own posts, deleting for your own posts and where you may manage messages, pinning where you may pin. Deleting asks first.
- Tap a **picture or name** for the profile. Tap the **title of a chat** for its topic, slow mode, members, your permissions and pinned messages.
- While someone writes in the open conversation, the line below it says so. Others also see when you write, as in Discord. **Settings → Chat** turns off either.
- **繁體中文**: tap **注音** for the Taiwanese Daqian layout. Type `ㄋㄧˇㄏㄠˇ` and choose **你好**. Use the arrows to change candidate pages. Space confirms the highlighted phrase while composing. A 141,559-phrase offline dictionary also suggests continuations. See [keyboard and prediction](docs/ime.md).
- Tap an embed, forwarded post, system event or app card to read its paginated details. Polls use real answer IDs. Select answers, then **Submit vote**. A button or string select opens a confirmation sheet. Enable **Listen for a form** before sending if the app returns a text modal. Unsupported controls stay inactive. See [renderer and interactions](docs/renderer.md).
- Tap a link or a link button to read its full address first. **Open in Kindle browser** then hands it to the stock browser. Tap **×** there to return to the same page. Nothing is requested from the linked site before that tap, and the browser gets no Discord session from Discodle. Live updates pause while the browser is in front. The button needs the Chromium browser of firmware 5.16.4 or later and is not drawn without it. See [browser hand-off](docs/architecture.md#kindle-browser-hand-off-037).
- Tap a supported image, thumbnail, gallery item or sticker to fetch a static preview. Media is limited to 3 MiB, 3 megapixels and 4096 px per side. The reader reduces it to at most 840 px and 16 gray levels. Previews are not saved to disk. Refresh expired links with **Sync**.

## Screenshots and pictures

- **Swipe down twice with two fingers** to save the page as a PNG in `/mnt/us/discodle/screenshots`. Start anywhere, move both fingers about 2 cm or more, and begin the second swipe within a second and a half. A line at the top confirms it for three seconds. Sign-in and passphrase screens are never saved. The PW4 panel reports two fingers at most, so a three-finger swipe works the same way.
- Tap the **picture button** beside the **Message** field to choose one, newest first. The next page shows it large. Only **Send to …** on that page posts it, without text, to the conversation named on the button. The trash icon there deletes just that picture. If sending is uncertain, check the chat before you retry.
- PNG files copied into the folder over USB appear as well, up to 4 MiB, 3 megapixels and 4096 px per side.
- **These pictures are not encrypted.** Anyone holding the Kindle or its USB cable can open them, including what other people wrote. **Settings → Screenshots** shows how many there are and deletes them all after a second tap. Signing out or erasing the local copy deletes them too; replacing the saved session with another account does not. The folder holds at most 300.

## Language and time

- **Settings → Language & time** offers English and 繁體中文. **Automatic** follows the Kindle, then your Discord account. The account's language is inside the encrypted copy, so on a Kindle set to another language the unlock page is English until you tap **中文** at its top. That choice alone is kept in a small plain file, `/mnt/us/discodle/language`.
- Times use the zone you choose there, else the one set on the Kindle, else the one of your Discord account. The Kindle's own clock is not changed.

## Offline reading and power

Storage is opt-in at sign-in or under **Settings → Save offline**. Choose a separate strong local passphrase of at least 10 characters. The encrypted file `/mnt/us/discodle/reading.v1` holds the session credential, account ID, names, cached messages, attachment metadata and preferences, **not** the Discord password, verification codes or passphrase. [Screenshots](#screenshots-and-pictures) are separate and not encrypted. There is no passphrase recovery. This release retains the 0.1 vault format.

An expired session prompts for sign-in without deleting the encrypted copy. Verified same-account renewal retains messages. A different or unidentified account requires confirmation before replacing the old copy. On older vaults tap **Sync** from the server list while the old session is valid to associate it with your account.

Unlock starts locally and connects automatically by default, including after upgrading a saved session. If you prefer to stay offline, turn off **Connect after unlock**. Read previously fetched pages in up to eight conversations, up to 80 recent messages each. Tap **Sync** to reconnect. Uncached entries, older history outside the window, fetching image previews and sending require the network. Cached content may be stale. **Clear cached messages** keeps the session, bookmarks, quick replies and drafts.

The foreground socket and heartbeats use more power than manual reading. Hiding or exiting the app disconnects it. With Live enabled, **Polling · 15 s** means REST is keeping the newest visible chat page current while WebSocket delivery is unavailable. Polling stops once Live connects. This replaces the old default of no fallback in live mode. Choose Manual or 1, 5, 15 or 30 minutes to save power. With Live disabled, manual refresh is still the default. The app does not enable Wi-Fi or override sleep. Without a network, a page you asked for waits and loads when Wi-Fi returns; tap **Cancel** to stop waiting. A message is never sent later by itself. It sends changed regions to X11 and requests a full clean every eight screen transitions and around image previews. **Refresh display** requests one manually. Firmware controls the waveform.

Visible server and profile pictures load anonymously from Discord's CDN as small grayscale images. **Settings → Chat → Profile pictures** disables these downloads. The in-memory artwork cache disappears on exit. Missing images use locally illustrated avatars or server initials.

The **power icon** closes the process, not the server session. Exit rather than suspend to lock the vault. **Settings → Sign out** offers Discord logout plus erasure, or local erasure only. A locked vault can also be removed on the unlock screen. Sign out before uninstalling with `/var/local/kmc/bin/kpm uninstall discodle`. Uninstall deliberately leaves any remaining vault and screenshots in place across upgrades.

## Discord limitations and account risk

**QR login:** See the [client comparison and Kindle design decision](docs/qr-login.md). The private protocol is restricted to Discord web origins. Discodle does not claim a Discord origin or relay a session.

Public [OAuth grants](https://docs.discord.com/developers/topics/oauth2#oauth2-scopes) do not provide arbitrary personal chat access. This prototype uses an unsupported personal session. Discord's [Developer Policy](https://support-dev.discord.com/hc/en-us/articles/8563934450327-Discord-Developer-Policy) prohibits asking for passwords or login tokens; the password flow conflicts with that rule. Discord also [prohibits self-bots](https://support.discord.com/hc/en-us/articles/115002192352-Automated-User-Accounts-Self-Bots). Personal use is not an exemption. Account restriction, suspension or termination is possible. Neither Discord nor Amazon endorses this project.

The private protocol can change. CAPTCHA, new-location verification, passkeys and other unsupported challenges stop sign-in. No token extraction, browser impersonation or verification bypass is implemented. [discord.food](https://docs.discord.food/authentication) is a research reference, not a runtime service.

Scope: up to 200 servers, non-age-restricted text and announcement channels, existing DMs and groups returned by the API. Permissions may deny reads or writes. Outgoing text is limited to 2,000 UTF-16 units. Voice and stage channels are [experimental](docs/voice.md); calls in direct messages, video and screen sharing are not supported. Notifications and calls stop when the app is hidden or closed: there is no background service. No thread/forum browser, uploads other than PNG pictures, or official unread-state sync. Font coverage, bidirectional layout and complex scripts are incomplete.

## Build

Use Go 1.27+ and Python 3.10+ from the project root. No cross C toolchain is required.

```sh
go test ./...
go vet ./...
python tools/package.py
```

The build produces ZIPs for the Kindle and sources, a local installer, and a repository under `dist/`. For hosting, publish `packages/` before `manifest.json` under the same URL prefix. The generator builds a single-package index; don't overwrite a shared repository with it.

See [architecture and verification](docs/architecture.md), [voice channels](docs/voice.md), [Discord research](docs/discord.md) and [platform comparison and device checklist](docs/platform.md).

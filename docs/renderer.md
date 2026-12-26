# Reading rich messages on a Paperwhite

**Tap a card** in chat to inspect its contents. Use the arrows under long posts to turn pages. A poll card opens its choices directly. Back returns to the same conversation. An image tile fetches a static preview only when tapped. Returning to the card keeps a small thumbnail in memory.

## Rendering pipeline

`internal/client/rich.go` decodes Discord's wire objects, with per-message size and nesting limits. `internal/ui/cards.go` builds compact summaries. `markdown.go` resolves spans and wraps them with the display fonts. `document.go` builds the full message out of independently measured blocks, and `actions.go` handles the user's selections. Message text cannot invoke actions. Unknown types have visible labels rather than disappearing or crashing the entire channel.

| Content | On the Kindle |
| --- | --- |
| Embeds and link previews | Author, provider, title, description, short paired fields, stacked longer fields, image/thumbnail tiles, footer and date. Link details show the destination first. The linked site is contacted only after **Open in Kindle browser**, and then by the stock browser, not by Discodle. |
| Components V1 and V2 | Action rows, buttons, string selects, containers, sections and accessories, text displays, separators, thumbnail, gallery, file and label blocks. V2 uses its component tree, not a second rendering of the underlying attachments. |
| Polls | Select one or more answers, page through choices and tap **Submit vote**. Clear current choices and tap **Remove vote** to withdraw. Closed polls are read-only. A missing tally displays a dash, not invented counts. The poll view shows the share of selections, not unique voters. The compact card scales bars to its leading count. |
| Replies, forwards and events | Tap a quote in chat to jump to a cached original in the same conversation. Indented read-only forwarded snapshots, member joins, boosts, pins, calls, thread creation/starter and other event labels. App activities and commands name who started them. No separate thread browser. |
| Reading and search | Four text sizes for message bodies. A large card shortens its preview before it can overlap a call bar. A search jump marks the post in the margin and emphasizes matching text. Opening a long message seeks the first matching text run when possible. |
| Markdown | Three heading sizes, small text, nested and numbered lists, quotes, bold, italics, underline, strike, inline/fenced code, timestamps and links. No font here has an italic, so glyphs are slanted by 12 degrees. Lines do not begin with a closing mark or end with an opening one. Mentions use the names in the payload, then those already known; role names are fetched once per server. A post of up to 30 emoji and nothing else is drawn large. Skin tones, flags and joined emoji are single pictures. |
| Spoilers | Hidden by default. **Reveal spoilers** applies to the current post. Ambiguous delimiters are masked conservatively. Protected attachment files and sensitive media remain unavailable. |
| Media | PNG, JPEG and WebP previews, static PNG/APNG stickers and first-frame GIF stickers. Tap a spot to zoom and recenter; up to 4× the fitted preview, not a higher-resolution download. No animation, Lottie, audio or video playback. Other files show metadata. Oversized files, unsupported media and expired links remain labeled. |
| Unicode reactions | Five customizable shortcuts and the same 160 emoji as the keyboard. Selecting a picture on the picker is local. Confirm the reaction with the bottom button. The five shortcuts on the full message still toggle immediately. |
| Custom emoji | Anonymous static image requests for visible emoji, capped at 20 slots per render, sharing the bounded memory cache with profile pictures. A fallback icon is used offline or when images are disabled. Tap an inline placeholder to see its name. Custom reaction submission is not supported. |

## Actions and forms

Buttons and string-select options use a separate confirmation sheet. Select the desired values and tap **Send action**. Disabled, premium, entity-picker, unsupported or forwarded controls cannot submit. A link button shows the host and URL rather than sending an interaction, and can be opened from there like any other link. No action or vote is automatically retried. An acknowledgement is not proof the application completed the action.

If a bot is expected to return a modal, enable **Listen for a form** before sending. This opens a short-lived, authenticated Discord Gateway connection only for that request. The client checks the application, channel, request nonce and any returned guild ID. A matching form can contain text inputs in action rows or labels. Tap a field, edit, tap the checkmark, then **Submit form**. Inputs are not stored in the offline snapshot. Never enter account credentials or verification codes into an application form.

This path is experimental. It can fail if the Gateway rejects identification, the initial state exceeds the size limit, a required correlation field is absent, or the form arrives after the six-second receive window. A previously sent action may still have taken effect. Unsupported layouts, iframe forms, select inputs inside forms, and file uploads require Discord. Poll writes use the private user endpoint, followed by a history read around the exact message ID. If that read fails, refresh rather than voting again.

## References

- Discord: [message types, flags, embeds and snapshots](https://docs.discord.com/developers/resources/message), [component reference](https://docs.discord.com/developers/components/reference), [polls](https://docs.discord.com/developers/resources/poll), [message formatting](https://docs.discord.com/developers/reference#message-formatting), [Gateway events](https://docs.discord.com/developers/events/gateway-events).
- Community observations: [discord.food messages and polls](https://docs.discord.food/resources/message), [components](https://docs.discord.food/resources/components), [interactions](https://docs.discord.food/interactions/receiving-and-responding), [modal event](https://docs.discord.food/topics/gateway-events#interaction-modal-create). These describe private client behavior, not authorization for third-party accounts.

## Verification

Run `go test ./...` without credentials. The transport tests intercept HTTP; modal correlation is tested with local events. UI tests exercise block limits, spoilers, interactive controls, selections, text editing and unknown fallback. Set `DISCODLE_RENDER_TEST=1` and run `go test ./internal/ui -run TestRichSurfaces -count=1` to export fictional example screens. Neither the fixtures nor an account emulator ship in the binary. Every exported page is also checked for text that leaves the page or touches other text; add `DISCODLE_RENDER_LANG=zh-TW` to draw them in Chinese. Live Discord actions and physical E-Ink behavior are unverified.

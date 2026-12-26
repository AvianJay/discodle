# Why a standalone Kindle application?

**Decision: a native Go/X11 application installed by KPM.** KPM is the
installer, not a UI toolkit. The Kindle Library scriptlet and the optional
KUALA menu entry start the same program. Neither KOReader nor a web browser
is needed. The homebrew environment and KPM must already work on the device.

The target is the **2018 Paperwhite (PW4, 10th generation)**, not the
10th-generation basic Kindle. [Amazon's specifications](https://images-na.ssl-images-amazon.com/images/I/812Wt8KavHS.pdf)
give a 6-inch, 300 ppi panel with 16 gray levels. Use 1072 × 1448 portrait
as a test canvas, not a guarantee about the drawable area on every firmware.
At this density 100 px is about 8.5 mm. A full canvas needs 1.48 MiB at
one byte per pixel versus 5.92 MiB at four; these are **buffer costs**,
not measurements of process memory. Amazon's battery estimate assumes
wireless off. Do not extrapolate it to polling Discord.

## Alternatives and prior art

| Option | What it provides | Why use it or not |
| --- | --- | --- |
| KOReader Lua plugin | [Input dialogs](https://github.com/koreader/koreader/blob/master/frontend/ui/widget/inputdialog.lua), [network management](https://github.com/koreader/koreader/blob/master/frontend/ui/network/manager.lua), [E Ink refresh scheduling](https://github.com/koreader/koreader/blob/master/frontend/ui/uimanager.lua) | Best shortcut for an existing KOReader user: especially useful for keyboard support and refresh waveforms. But users would need the right [KOReader build](https://github.com/koreader/koreader/wiki/Installation-on-Kindle-devices) and would always launch the reader first. Not standalone. |
| Native application launched from KUAL/KUALA | A launcher starts an executable. It does not supply text layout, input, caching or networking. | This is the preferred architecture, but not a reason to depend on Java KUAL. [KUALA](https://github.com/kasparcode/kuala) is a GTK rewrite aimed at newer armhf firmware. A Library launcher avoids requiring either. |
| [FBInk](https://github.com/NiLuJe/FBInk) plus direct touch input | More control of hardware refresh regions and waveforms | Attractive for specialized full-screen readers. The program must coordinate framebuffer ownership, touch orientation, suspend, and returning safely to the stock UI. X11 avoids taking over the framebuffer or suspending the window manager. |
| [Mesquite web application](https://kindlemodding.org/wafs-and-mesquite/) | HTML/JS UI inside the Kindle web runtime | Requires platform-specific registration in the Kindle application database. Avoid modifying that shared system state and depending on the installed browser engine. |

Two applications in the [official KPM repository](https://repo.kindlemodding.org/)
illustrate the tradeoff. [kTerm](https://github.com/bfabiszewski/kterm)
combines GTK, VTE and an embedded keyboard. Discodle also keeps input in
the app window, but draws its own keys and pages instead of linking a GTK
widget toolkit. [Jobman](https://github.com/KindleTweaks/jobman) reports
PW4 testing and [uses Rust and Slint](https://github.com/KindleTweaks/jobman/blob/main/Cargo.toml).
Its [Kindle backend](https://github.com/KindleTweaks/slint-kindle-backend-patch)
drives the E Ink controller directly through the EPDC driver. Go/X11
instead leaves touch handling and screen ownership to the stock window
system, at the cost of less control over flashes.

[KindleCord](https://github.com/victorbillyph/KindleCord) is a close
precedent: native Go, direct framebuffer access and a guild/channel browser.
Discodle does not copy its account-token handoff over local HTTP. It uses
the Kindle's own HTTPS connection for sign-in. See
[Discord permissions and limitations](discord.md).

The [Taiwanese Daqian keyboard](ime.md) runs a Go input method backed by
a 1.92 MiB packed [McBopomofo dictionary](https://github.com/openvanilla/McBopomofo/tree/154a5537b6e22cafc057d2f3b00674662d261b5c/Source/Data).
It covers 13,102 Traditional Chinese characters and 141,559 phrases.
Tone-aware composition, candidate pages and phrase prediction work offline.
The keyboard caches the current key layout separately from the candidate
strip, so entering a phoneme does not require repainting every key on the
panel. `python tools/build_ime.py` regenerates `assets/mandarin.bin` from
pinned sources. Keep [the MIT notice](../assets/mandarin-LICENSE.txt) with it.

## Installation and display contracts

- Follow the [KPM package guide](https://kindlemodding.org/kindle-dev/kpm/creating-a-package.html)
  and [example hooks](https://github.com/KindleModding/example_kpm_package).
  `manifest.json`, `install.sh`, `launch.sh` and `uninstall.sh` belong at
  archive root. Hooks run from the extracted package directory. Keep
  persistent data outside that directory: KPM replaces it on upgrade.
  Do not remount the root filesystem or overwrite another app's launcher.
- A [Library scriptlet](https://kindlemodding.org/kindle-dev/scriptlets.html)
  lives under `/mnt/us/documents`. [KUALA's scanner](https://github.com/kasparcode/kuala/blob/main/main.cpp)
  reads `menu.json` under `/mnt/us/extensions/<app>/`. Delegate to
  `/var/local/kmc/bin/kpm launch discodle` instead of hardcoding the binary
  location. A locally installed package is not an official repository listing.
  KPM's [installer](https://github.com/KindleModding/KPM/blob/main/src/install.c)
  accepts `file:///` URIs; its [CLI](https://github.com/KindleModding/KPM/blob/main/cli/main.c)
  may update repository indexes during installation, even for a local file.
  Use a scriptlet or a Kindle shell, **not the search bar**, for local
  install URIs: [KPM issue 5](https://github.com/KindleModding/KPM/issues/5)
  documents firmware rejecting punctuation before KPM even starts.
- The Kindle's [Awesome window manager](https://kindlemodding.org/kindle-dev/awesome-window-manager/)
  uses a structured title. `L:A` and `N:application` identify an app,
  `PC:N` requests no persistent bars, and `ID` must not contain underscores.
  Taps need no direct access to `/dev/input` and no exclusive input grab when
  the firmware delivers ordinary X pointer events. X reports a single
  pointer, so the two-finger [screenshot gesture](architecture.md#screenshots-and-pictures-039)
  also reads the panel's event device, without a grab.
- Discodle is deliberately not in the [application manager](https://kindlemodding.org/kindle-apps-and-services/com.lab126.appmgrd.html)'s
  registry. The manager can start a stock application, but cannot pause or
  lower Discodle for it, and the Library launcher is unloaded as soon as one
  starts. See [browser hand-off](architecture.md#kindle-browser-hand-off-037)
  for the unmap, `launch.sh` and SIGHUP consequences.
- [X11 `PutImage`](https://www.x.org/releases/current/doc/xproto/x11protocol.html#requests:PutImage)
  transfers pixels into a rectangle, **not** an E Ink waveform command.
  Send changed regions, respect the server's pixel format and request-size
  limit, and repaint exposed areas after wake. The Kindle driver decides
  how those pixels reach the panel. [KUALA's refresh helper](https://github.com/kasparcode/kuala/blob/main/main.cpp)
  is a precedent for requesting an occasional full clean with `eips -f`.
  This is firmware-dependent, not proof of ghost-free updates.

## PW4 acceptance checklist — not yet measured on hardware

1. Note the model, firmware, KPM version and launch method. Start offline,
   open from the Library, exit, then repeat through KUALA if installed.
   Confirm no clipped controls, doubled taps or stuck overlays.
2. Test English and `臺灣，晚安！` in names, messages and replies. Enter
   `ㄋㄧˇㄏㄠˇ` → `你好` and `ㄊㄞˊㄨㄢˉ` → `臺灣`. Try all five tones,
   page through `ㄧ` candidates, then commit `明` and pick `天` from the
   prediction strip. Check accented letters, emoji, long URLs, narrow lines
   and a multi-page message. Missing glyphs should not cause dropped text,
   a crash or a missing page.
3. Turn pages 30 times, alternating a dense text page and a grayscale image.
   Assess ghosting on the panel itself, not in a screenshot. Check keyboard
   taps for unnecessary flashes. Sleep with an image open, wake, and verify
   the application and the stock UI both repaint correctly.
4. In an instrumented build using mock transport responses, load history,
   reply and react. Simulate network loss, restart,
   read cached pages and try sending. Verify failures do not produce
   phantom messages. Simulate a revoked session and verify Discodle
   stops loading content. Do not send test traffic to Discord.
5. Compare manual and scheduled sync with a test fixture over equal
   intervals at fixed light and signal strength. Count requests while
   idle, obscured, asleep and after exit. Inspect process RSS before and
   after repeated previews. Check battery change over several hours, not
   a few page turns. A local fixture does not measure real radio cost.
6. Open a link from a real message with **Open in Kindle browser**. Read,
   sleep and wake with the browser in front, then tap **×**. Discodle should
   return once to the same page and reconnect Live. From a terminal, `ps`
   should show one `discodle` and no leftover `launch.sh`. Repeat after a
   launch from KUALA. On a PW4 the synthetic run passed and a user confirmed
   the open and return with a real link in 0.3.7. Sleep and wake, Live
   reconnection and KUALA were not checked.
7. With Live connected, have a second account send a DM while you are on
   a list, in another chat and while composing. Check the banner, its
   12-second expiry, **×**, the counts and the bell's list, and look for
   ghosting where the banner was. Mute that DM on another device and confirm
   silence. Have the second account mention you in a server of more than 25
   members that you have not opened in this session. As of 0.3.9 only the
   banner and the tap that opens it were seen on a PW4, with a made-up
   message. Nothing has been done with a real account.
8. Swipe down twice with two fingers on a chat, a list and with the keyboard
   open. Type quickly with two thumbs and look for lost letters. Send one
   picture to a channel of your own, then check it in an official client.
   Try a channel where you may not attach files. Delete one picture, then all
   from **Settings → Screenshots**, and look at the folder over USB. Exit and
   confirm Home still responds. As of 0.3.9 the gesture on a chat, choosing,
   previewing, deleting all and exit passed by hand on a PW4 in a test build,
   and a user confirmed screenshots and sending with the installed release.
   The list, the keyboard and a channel without permission were not tried.
9. New in 0.4.0, none of it tried on a device yet. Compare the time of a post
   with an official client. Switch language on the sign-in, unlock and settings
   pages. With Wi-Fi off, open a channel, tap **Cancel**, go back and exit; then
   turn Wi-Fi on while it waits. Let the Kindle sleep for a minute and for an
   hour with a chat open, and check that Live returns. In a channel of your
   own, edit, pin and delete a post, mention yourself from a second account,
   and run one app command. Watch for ghosting where the typing line changes.
10. New in 0.5.0: [voice channels](voice.md). A user had a normal conversation
   through a headset; the rest of this was not tried by hand. With headphones
   connected, join a channel with a second account in it. Check that both hear each other,
   the marks for speakers, **Mute**, push-to-talk, the button of the headset
   and the volume. Switch the microphone on and off, and the headphones off
   and on, during the call, and change to other headphones in the list if there
   are any. Measure how long each of these takes: since 0.5.0 the headphones stay
   connected for the whole call. Four switches passed on a PW4 with a
   [local audio probe](voice.md#verification), not yet in a live Discord call.
   Read a text channel meanwhile and look for gaps in
   the sound while pages are drawn. Leave with the bar, the power button and
   the power icon. Afterwards the Kindle's Bluetooth must be on and play an
   audio book, and `ps` must show no `gst-launch-0.10`.
11. Test upgrade and uninstall with synthetic data. Confirm no orphaned
   launcher, no loss of unrelated files, and check separately for retained
   account configuration or cached private messages before sharing a Kindle.
12. Chat tools preview: disconnect Wi-Fi, search across previously opened
   conversations with Zhuyin, jump to a result and a quoted original, then
   return. Check the largest text with a voice bar and try horizontal swipes,
   including short drags, two-finger screenshots and a held microphone.
   Magnify a preview and move to all four corners. Try a draft in two chats
   and restart with draft storage off, then on. Check that adding a quick
   reply or changing a reaction shortcut sends nothing. Verify reactions
   separately in a test conversation. Check a bookmark after cache clearing.

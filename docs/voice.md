# Voice channels (experimental)

Discodle can join a Discord voice channel by itself and play it through Bluetooth headphones. On a Kindle with a suitable Bluetooth chip it can also use the microphone of a headset. No phone, bot or companion server takes part. This is new and has been tried on one device only, a Paperwhite 4 with firmware 5.17.1.0.3.

**What has been shown so far, and how:**

| | On the PW4 | On a PC, or with mocks |
| --- | --- | --- |
| Sound through Bluetooth headphones | heard by a person: test tones through the same player, started by hand | |
| Microphone of a headset | recorded with an earlier version of this code: speech from a loudspeaker, over CVSD | |
| Join, stay in and leave a real voice channel | yes, up to 25 minutes alone and 14 minutes with others, listening | |
| Recover from a lost network | yes, 20 s without packets and 20 s without Wi-Fi in a real call | |
| Receive other people in a real call | yes: their voices arrive, are decrypted and decoded, for 14 minutes without a loss. The owner has also listened to them, through the headset, in a call with the microphone | yes: discord.js speaks, through a server made for the tests |
| Be heard in a real call | yes: the owner reports a normal conversation, through a Bluetooth headset. One call; not measured | yes: discord.js hears it, in the same way |
| End-to-end encryption with other people | yes, with the apps that others use in a real call, while people came and went | yes, with discord.js in groups of two to four |
| Headphones lost and found during a call | **not yet** | yes |

## Using it

1. Connect the headphones in the Kindle's own Bluetooth settings first. Discodle never pairs anything.
2. Open a server. Voice and stage channels are at the end of their category, marked with a loudspeaker. The names of the people in one are below it.
3. Tap a channel to see who is there, then **Join and listen**. You are shown as muted until you turn on the microphone, because you are.
4. **Use microphone** switches from the headphones' music mode to their phone mode. That takes three to seven seconds, and the sound is plainer from then on. **Only listen** switches back.
5. **Mute**, **Deafen**, the volume and **Leave** are on the same page. The gear opens the voice settings: talk whenever you speak, or only while you hold a button, and how soft a voice may be. A channel that does not allow you to speak freely always uses the button. The button of the headset mutes, too.
6. While you read a text channel, a bar at the bottom keeps the call within reach. The speech bubble on the call's page opens the text chat of the voice channel.

A frame around a picture marks somebody who speaks. Marks change at most every 1.2 seconds, and lists of people every 3 seconds, so that the panel does not flicker. Nothing is redrawn while nothing changes.

The call ends when you leave Discodle, switch the screen off or cover the app with another one. The Kindle does not go to sleep by itself during a call. A call needs **Live updates**.

## Privacy

- The microphone is off at the start of every call. It is closed at once by **Mute**, **Deafen**, **Leave**, exit and by anything that covers the app. What was recorded and not sent yet is thrown away at that moment.
- Headsets keep sending while they are in phone mode. While the microphone is closed, those packets are dropped as they are, without being decoded.
- Nothing that is said, by you or by others, is written to a file or a log. Only what is about to be sent or played is in memory: less than a tenth of a second of the microphone, and usually less than half a second of each speaker.
- Sound is never sent without end-to-end encryption in a call that has it, and sound that comes in without it is not played. If the keys are not there yet, it is dropped. By Discord's protocol the server can end this encryption for a whole call, when somebody joins who cannot do it. Then the page does not say **End-to-end encrypted** any more.
- The page says **End-to-end encrypted** only while the group key of the call is in use and nothing without it is played. There is no comparison of verification codes, so this protects against the voice server but does not prove who the others are. Stage channels have no end-to-end encryption at Discord.
- The voice server learns the Kindle's public address, as with any Discord client. The token of a call is sent only to hosts below `discord.media` and `discord.gg`.
- Discodle reads the pairing that the Kindle already has. It is never changed, copied elsewhere or printed.

## What the Kindle offers

Found by looking at the running system and by trying it. The [references](#references) at the end helped.

| | |
| --- | --- |
| Processor | i.MX6 SLL, one Cortex-A9 with NEON, 396–996 MHz; 490 MB of memory |
| Bluetooth chip | Broadcom BCM4343A1 on a serial port (`/dev/ttymxc2`), 2 Mbaud |
| Bluetooth stack | Broadcom's closed BSA (`bsa_server`), driven by Amazon's `btd` and `btfd`. No BlueZ |
| Audio | no ALSA card, no PulseAudio. `audiomgrd` mixes and hands the result to `btd` |
| Way in | GStreamer 0.10 with Amazon's `mixersink`: 16-bit samples, any rate, one or two channels |
| Profiles | A2DP source and AVRCP. **No HFP, HSP or SCO anywhere in the firmware's stack** |
| Kernel | 4.1 with L2CAP, RFCOMM, SCO and the H4 serial driver compiled in, but unused |

LIPC, the firmware's message bus, has what is needed to steer it. `com.lab126.btfd` has `BTstate` (0 off, 1 on, 2 connected), `BTenable` and `ensureBTconnection`; `com.lab126.audiomgrd` has `audioOutputConnected`; `com.lab126.powerd` has `touchScreenSaverTimeout`. `BTenable` and `ensureBTconnection` take two numbers. In both the second is the user of Bluetooth, 1 for the VoiceView screen reader and 2 for everything else. The first is on or off for `BTenable`, and what to do on failure for `ensureBTconnection`. They must not be mixed up: `ensureBTconnection 2:1` turns on VoiceView's source, which searches for unknown devices and tries to pair with them for five minutes.

### Listening

`internal/kindle/audio/player_linux.go` starts `gst-launch-0.10` with `mixersink` and feeds it 48 kHz stereo through a pipe of 4 KiB. The firmware does the rest, as for an audio book. The mixer takes samples at the speed at which they are heard, so the full pipe is the clock of the call. If headphones are paired but not connected, `btfd` is asked to bring them back, without a dialog. That fails after about six seconds, and meanwhile the Wi-Fi suffers, because the chip has one antenna for both. So Discodle asks up to three times and then only looks every five seconds whether the headphones have connected by themselves, as most do when they are switched on. The arrows on the call's page start another search.

### The microphone

The firmware cannot record from a headset, so for a call with a microphone Discodle takes the chip over. This is the only intrusive part of the feature. It happens after a tap on **Use microphone** and ends with the call:

1. `BTenable 0:2` switches the firmware's stack off, like the switch in Quick Settings. Discodle waits until its daemon, `btd`, has ended.
2. The chip is powered and loaded with the firmware's own patch file, and handed to the Bluetooth stack in the kernel.
3. The existing pairing is given to the kernel for this session. The headset sees the Kindle it knows.
4. A service discovery finds the hands-free channel. Discodle plays the phone's part of the Hands-Free Profile and presents the voice channel as a call. mSBC (16 kHz) is preferred, CVSD (8 kHz) is the fallback. The older Headset Profile is tried where there is nothing else.
5. The sound runs over an SCO socket, both ways, in packets of 3.75 or 7.5 ms.
6. At the end the chip is switched off and `BTenable 1:2` brings the firmware's stack back.

Nothing is installed or replaced and no file of the system is edited. `btfd` itself remembers its switch in a small state file, which holds the same content afterwards. If Discodle dies in between, a small shell process that waits on a pipe runs step 6. That was tried with `kill -9`: the firmware's Bluetooth was back within six seconds. Discodle refuses to take over while VoiceView uses Bluetooth, and says so.

The wait in step 1 matters. On its way out, `btd` takes the power from the chip, asks for the slow clock of the serial port, and only then ends. An earlier version took the first of these for the end. Once it asked for the fast clock two milliseconds before `btd` asked for the slow one. With the slow clock, the kernel returns from an interrupt of that port without looking at its cause, so the interrupt never ends. The Kindle stood still until its watchdog restarted it. Measured six times with nothing but the firmware's own switch, the old rule called the chip free 65 to 124 ms after its power was gone, in the middle of `btd`'s change of the clock, and the new rule after 444 to 586 ms. If a Kindle restarts for whatever reason while Discodle has the chip, its Bluetooth stays off until it is switched on in Quick Settings, because `btfd` remembers its switch.

Two things were needed for a clean stream. The deepest idle state of the processor takes 700 µs to leave, but the serial port can hold only 160 µs of data. Discodle therefore keeps `/dev/cpu_dma_latency` open at 50 µs while the chip is taken over. And the thread that moves the sound gets a higher priority, because there is only one processor.

### Speed

The Kindle slows its processor down to 396 MHz whenever there is some idle time, and its memory to a small part of its own speed along with it. A call needs little of the processor at full speed, but more than all of it there. Then everything stands still for seconds, the Wi-Fi with it, until the governor gets a turn. The firmware prevents that for its own player: as long as headphones are connected, `btd` sets the governor to `performance`. It sets it back to `ondemand` when it gives up the chip.

So Discodle asks for full speed once a second during a call, with a switch that Amazon has added to the governor: a number of seconds written to `/sys/devices/system/cpu/cpufreq/ondemand/override`. It ends by itself, so nothing has to be put back. In the owner's first real call with a microphone, without this, the Kindle stood still again and again for 3 to 25 seconds, and lost its Wi-Fi over it.

### Sleep

`preventScreenSaver`, the usual way to keep a Kindle awake, also disables the power button. A call instead resets the idle timer every two minutes at most with `touchScreenSaverTimeout`, as a finger on the screen would. It changes no setting, so there is nothing to put back.

### Measured on the PW4

| | |
| --- | --- |
| Quiet call in the app, no headphones | 2 % of the processor, 28 MB resident |
| Quiet call of 25 minutes without the interface | 3.3 % of the processor, 13 MB resident, no interruption, longest pause of the Go runtime 9 ms |
| Call of 14 minutes without the interface and without headphones, with somebody speaking 60 % of the time | 25 % of the processor, 14 MB resident, no packet lost or late, longest pause of the Go runtime 12 ms |
| Kindle's own player and mixer while sound plays | about 16 % |
| Three voices at once, decoded and mixed, for A2DP / for a headset | 13 % / 9 % |
| Microphone: gate, level control and Opus | 6 % |
| Microphone delivers after a tap | 2.8–6.6 s; 12–17 s if the headset was playing until then, since it does not answer a call right after that |
| CVSD both ways | 267 packets a second each way, longest gap 10–32 ms |
| mSBC both ways | 133 packets a second each way, longest gap 15 ms |
| New keys on entering a group of 2 / 10 / 25 people (MLS) | 53 / 140 / 294 ms |
| New keys when somebody else enters it | 119 / 142 / 161 ms, while the sound goes on |
| End-to-end encryption of a packet | 0.07 ms |
| Way to the voice server and back, over Wi-Fi | 35–150 ms |

The delay from a mouth to an ear has not been measured. Discodle itself adds 40 to 260 ms to put packets in order, and starts with 60. The Kindle's player and A2DP headphones have buffers of their own; other projects report up to a second for that path. The headset path has no such buffers.

At most eight people are decoded at the same time. More would take too much of the only processor, and nobody could follow them.

## How it is built

```text
                         ui/voice.go: pages and buttons
                                       │
client/live_voice.go ───────────── call.Call: joins, reconnects, reopens the device
who is where, op 4, the ticket      │      │
                           voice.Conn      audio.Device
              WebSocket v8, UDP, RTP,      player: GStreamer → A2DP
            AES-GCM / XChaCha20, DAVE      headset: HFP, SCO both ways
                                    │      │
              packets of the others → audio.Mixer → samples
                      packets to send ← audio.Talker ← microphone
```

- `internal/voice` speaks to one voice server: gateway version 8, heartbeats, resume, IP discovery, RTP, transport encryption, and DAVE. It knows nothing about devices.
- `internal/audio` knows neither Discord nor the Kindle: a jitter buffer for every speaker, Opus through [go-opus](https://github.com/tphakala/go-opus), the mix, voice detection, push-to-talk and level control. It also defines `Device`.
- `internal/kindle/audio` holds the two devices, the takeover of the chip, hands-free signalling and an mSBC codec. `New` returns nil where the tools are missing, and `Microphone` is false where the chip or the kernel does not fit. The app then offers less, instead of failing.
- `internal/call` keeps a call together: it asks the main gateway for a place, connects, reopens a lost device, and falls back to listening when there is no microphone.
- `internal/client/live_voice.go` keeps who is in which channel. Large snapshots are scanned without being held in memory.
- `cmd/voiceprobe` tests the audio hardware without Discord. It is not in the package. Build it with `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build ./cmd/voiceprobe`; `./voiceprobe -tone 440` plays, `./voiceprobe -mic` records levels.

Everything is Go and is linked into the same static ARMv7 program, which grew from 10.1 to 12.3 MB. No library has to be installed.

**Jitter buffer.** Every speaker starts with 60 ms of delay. When a voice breaks off because a packet is late, the delay grows by what had to be filled in, up to 260 ms. The least that was in reserve during the last eight seconds of speech is taken back, down to a delay of 40 ms, by cutting single periods out of the voice. Gaps up to 100 ms are filled by Opus, from the copy in the next packet where there is one. After a break in the network, the last half second of what was said meanwhile is still played, a little faster. Discord's apps also send packets that hold nothing but padding, and end a sentence with a frame of one byte; the first count as received, and the second ends the voice without an invented tail.

**Keys.** The people in a channel are a group as in [MLS](https://www.rfc-editor.org/rfc/rfc9420.html), and agree on new keys whenever somebody comes or goes. That takes a Kindle a tenth of a second and more, so it has a goroutine of its own, and the sound goes on with the old keys until everybody is ready. All members may answer what the server proposes, but only the first answer counts, so Discodle leaves faster ones 0.8 seconds for it. It takes proposals from the server only, lets nobody in who is not in the channel, and refuses a group in which anybody else could propose changes. If a message does not fit, or the server says nothing for 15 seconds although it should, Discodle asks to be let in anew, and after two failures joins the channel again. The arithmetic is that of [mls-go](https://github.com/thomas-vilte/mls-go); the format of the encrypted sound and its keys are those of [dave-go](https://github.com/thomas-vilte/dave-go). Its ready-made session is not used. In version 0.6.1 it holds one lock over keys and sound, which would stop the sound of a Kindle for up to a second, and it cannot read several proposals in one message together with the current mls-go.

**Clocks.** The device decides when the next samples are due. A headset gets one packet for every one that it sends; packets lost on the way in would leave gaps on the way out, so the time is watched as well.

**Reconnecting.** A lost voice gateway is resumed for up to 90 seconds. If that fails, or the session is over, Discodle joins again, up to six times with growing pauses. A lost main gateway does not end a call. Five minutes without any connection do, since a call keeps the Kindle awake. If somebody moves the account to another channel, the call follows. If the account joins elsewhere or is removed by a moderator, the call ends and says why.

**Leaving.** The microphone closes first, then Discord is told, and only then the headset goes back to the Kindle, which takes some seconds. Discord is told even if something hangs.

## Discord's side

The [public voice documentation](https://docs.discord.com/developers/topics/voice-connections) covers the voice server. How a personal account joins, what the snapshots contain and which events need a subscription follows [Discord Userdoccers](https://docs.discord.food/topics/voice-connections), a community reference. The same [limitations and account risk](discord.md) apply as for the rest of Discodle. Discodle identifies itself by name to the voice server and does not imitate another client.

[DAVE](https://daveprotocol.com/) is required by Discord for all but stage channels. Discodle offers version 1 and does not try to get around it. A voice server that does not accept that ends the call with a message.

## Limits and open questions

- That a real conversation works rests on what the owner reports of one call. Its delay and sound quality were not measured.
- Once the whole Kindle stopped reacting, about 40 seconds into a call with others, with the microphone off and without headphones. Only holding the power button helped. This was before Discodle asked for full speed (see [Speed](#speed)). It has not been seen since, but its cause was not found.
- One device, one firmware and one headset. The takeover needs a Broadcom chip on a serial port and the kernel's Bluetooth stack; other models may only be able to listen, or neither.
- Changing between listening and the microphone interrupts the sound for some seconds. The Kindle's status bar shows Bluetooth as off while the microphone is in use.
- Bluetooth and Wi-Fi share one antenna and one band. How well they get along during a call with a microphone is unknown. In one of six CVSD recordings the headset delivered less than half of its packets, for a reason that was not found.
- A call costs battery: Wi-Fi, Bluetooth and the processor stay awake. This has not been measured.
- No video, screen sharing, soundboard, volume per person, or calls in direct messages. No role in a stage channel other than the audience.
- Discord does not answer when a channel is full or closed to an account. After 12 seconds Discodle says that the channel may be full.

## Verification

**On the PW4, with a real account** and the owner's consent. In a voice channel with nobody else in it:

- Joined and left several times, with a diagnostic program that plays nothing and with the app. Transport encryption `aead_aes256_gcm_rtpsize`, DAVE version 1 announced by the server.
- 25 minutes without an interruption, while headphones were searched for in vain.
- 20 seconds without any packets: the loss was noticed after about 4 seconds, and the call was back about 2 seconds after the network.
- 20 seconds in airplane mode, with the app: the network was back 7 seconds after the switch, and the call 5 seconds later. A disconnection that the Kindle repaired by itself at once went unnoticed.
- The app in Traditional Chinese: channel list, the page of the channel, join, status without headphones, the bar in the channel list and in a text chat, hanging up from the bar, and the power button, which ends the call.

In a voice channel where others were talking. No headphones were connected and nothing was recorded. A diagnostic program decrypted and decoded the voices, noted how loud they were, and threw them away:

- 14 minutes, after several shorter calls: no packet was lost or late. Voices broke off for a moment 26 times, because a packet took longer than the delay that had been learned so far.
- Somebody left, and somebody came. The new keys were in use after 0.3 seconds. Neither the sound nor its encryption stopped.
- Somebody moved the account to another channel. The call followed within 1.5 seconds.

**On the PW4, without Discord:** test tones over A2DP, heard by a person. Takeover, hands-free set-up, packets in both directions over CVSD and mSBC, and the return of the firmware's Bluetooth, several times and after `kill -9`. A loudspeaker near the headset was recorded, and the loudness over time matched what was played. The tests of `internal/voice`, `internal/audio` and `internal/call`, including groups of up to four with real MLS messages against a local server.

**On the PW4, against a simulated Discord** on a PC in the same network. The app signed in to it by itself, five members talked, and a headset was connected. The tools for that are not in the repository.

- Without the request for [full speed](#speed), the Kindle stood still for 45 of the 74 seconds in which the microphone was open, 7 seconds at the longest, and one in five packets from the headset was missing. That was without any voices to decode. With it, and with five people talking, there was no standstill in 195 seconds, 68 % of the processor was idle, and 0.2 % of the packets were missing.
- The microphone was switched on ten times in a row, and given up once in the middle by closing the app. The firmware's Bluetooth worked again every time.
- Wi-Fi stops for one to three seconds at a time while the headset is being called. Once the connection to the voice server was lost over that, and was back after 6 seconds.

**With mocks, on a PC:** `internal/voice` runs against a server that relays packets, hands out keys and is the delivery service of the MLS group. It checks that the server cannot read what is said. `TestInterop` puts Discodle and [discord.js](https://discord.js.org/docs/packages/voice/0.19.0) into the same call on that server. The two share no code; discord.js uses OpenMLS in Rust for DAVE. With `@discordjs/voice` 0.19.2 and `@snazzah/davey` 0.1.12 every frame arrived unchanged in both directions, with either one first in the channel, with either one changing the group, with two let in at once, while a third member came and went, after a lost gateway, with both transport encryptions, and without DAVE as on a stage. It runs only if Node and the package are there; the test says how. `internal/call` covers mute races, push-to-talk, missing and lost headphones, a missing microphone, a full channel, being moved, removed or replaced, and a new session. `internal/ui` covers the pages, the bar, the settings and the end of a call when the app is covered. mSBC was compared with ffmpeg in both directions.

**Not checked:** headphones that are lost and found during a call, Bluetooth switched on in Quick Settings while Discodle has the chip, other Kindles, other headsets, and battery use.

## References

- [Sox Media Player for the PW4](https://www.mobileread.com/forums/showthread.php?t=329588), [gmplay-next](https://github.com/LamEnder/gmplay-next) and [audiobook.koplugin](https://github.com/stradichenko/audiobook.koplugin) for `mixersink`
- [kindle-hid-passthrough](https://github.com/zampierilucas/kindle-hid-passthrough) for taking the Broadcom chip over and for `cpu_dma_latency`
- [KindleAir](https://github.com/Amanse/KindleAir) and [kindle-bluetooth-audio](https://github.com/josiahdunn97/kindle-bluetooth-audio) for `btfd` and its properties
- [dave-go](https://github.com/thomas-vilte/dave-go) and [mls-go](https://github.com/thomas-vilte/mls-go), [go-opus](https://github.com/tphakala/go-opus)
- [Discord's voice documentation](https://docs.discord.com/developers/topics/voice-connections), the [DAVE protocol](https://github.com/discord/dave-protocol) and [Discord Userdoccers](https://github.com/discord-userdoccers/discord-userdoccers)

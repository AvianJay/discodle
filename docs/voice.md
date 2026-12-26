# Voice channels (experimental)

Discodle can join a Discord voice channel by itself and play it through Bluetooth headphones. On a Kindle with a suitable Bluetooth chip it can also use the microphone of a headset. No phone, bot or companion server takes part. This is new and has been tried on one device only, a Paperwhite 4 with firmware 5.17.1.0.3.

**Changed after 0.5.0:** Discodle now connects the headphones itself from the moment it joins a channel, and keeps them until the call ends. In 0.5.0 it did so only for the microphone, and changing between listening and talking took up to 17 seconds. The new way has been [tested locally on a PW4 with one real headset](#verification) and in a virtual machine. The live Discord calls below used 0.5.0 or earlier.

**What has been shown so far, and how:**

| | On the PW4 | On a PC, or with mocks |
| --- | --- | --- |
| Sound through Bluetooth headphones | test tones heard with Discodle's own A2DP connection and, previously, the firmware's player | yes: Discodle's own music connection, decoded with ffmpeg |
| Changing between listening and the microphone without a new connection | four switches in a local test with one headset | yes |
| Choosing among several headphones | **not yet** | yes |
| Microphone of a headset | mSBC input levels in the new test; speech from a loudspeaker over CVSD in an earlier test | |
| Join, stay in and leave a real voice channel | yes, up to 25 minutes alone and 14 minutes with others, listening | |
| Recover from a lost network | yes, 20 s without packets and 20 s without Wi-Fi in a real call | |
| Receive other people in a real call | yes: their voices arrive, are decrypted and decoded, for 14 minutes without a loss. The owner has also listened to them, through the headset, in a call with the microphone | yes: discord.js speaks, through a server made for the tests |
| Be heard in a real call | yes: the owner reports a normal conversation, through a Bluetooth headset. One call; not measured | yes: discord.js hears it, in the same way |
| End-to-end encryption with other people | yes, with the apps that others use in a real call, while people came and went | yes, with discord.js in groups of two to four |
| Headphones lost and found during a call | **not yet** | yes |

## Using it

1. Pair the headphones once in the Kindle's own Bluetooth settings. Discodle never pairs anything.
2. Open a server. Voice and stage channels are at the end of their category, marked with a loudspeaker. The names of the people in one are below it.
3. Tap a channel to see who is there, then **Join and listen**. Discodle connects the headphones, which can take ten seconds. You are shown as muted until you turn on the microphone, because you are. The line with the headphones leads to a list of all that the Kindle is paired with. Tap another pair to change to it, before a call or in the middle of one.
4. **Use microphone** switches from the headphones' music mode to their phone mode, and the sound is plainer from then on. **Only listen** switches back. The headphones stay connected meanwhile, so this should take about a second.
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
- Discodle reads the pairing that the Kindle already has. It is never changed, copied elsewhere or printed. Which headphones were chosen from the list is kept with the other preferences in the encrypted copy, as their Bluetooth address.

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

### Taking the chip over

The firmware cannot record from a headset, and cannot share the chip with anybody who can. So Discodle takes the chip over for a call. This is the only intrusive part of the feature. It happens when a channel is joined and ends with the call:

1. `BTenable 0:2` switches the firmware's stack off, like the switch in Quick Settings. Discodle waits until its daemon, `btd`, has ended.
2. The chip is powered and loaded with the firmware's own patch file, and handed to the Bluetooth stack in the kernel.
3. The existing pairings are given to the kernel for this session. The headset sees the Kindle it knows.
4. The headset is found, and stays connected until the end; see below.
5. At the end the headset is told goodbye, the chip is switched off, and `BTenable 1:2` brings the firmware's stack back. If headphones were connected before the call, `btfd` is asked to connect them again.

Nothing is installed or replaced and no file of the system is edited. `btfd` itself remembers its switch in a small state file, which holds the same content afterwards. If Discodle dies in between, a small shell process that waits on a pipe runs the last step. That was tried with `kill -9`: the firmware's Bluetooth was back within six seconds.

Where a takeover is not possible, because of another chip, or because VoiceView uses Bluetooth, or because it fails, the call plays through the [firmware's player](#the-firmwares-player), without a microphone. The same player steps in for the rest of a call if headphones do not take music from Discodle, or if somebody switches Bluetooth on in Quick Settings meanwhile: the firmware then takes the chip back, and Discodle lets go of it. The microphone can still be turned on in both cases. That takes the chip over once more, and as long as it did in 0.5.0.

### Finding the headphones

The firmware cuts the power of the chip without a goodbye. Headphones that were connected until then notice that only after about five seconds. In that time they neither call nor answer a call. In nine of ten takeovers that were recorded with 0.5.0, the first call to the headset was in vain for this reason, which cost five seconds and more every time the microphone was turned on. Now it is waited for once, at the beginning of a call.

During the wait Discodle listens, since many headsets call the device they have lost. After six seconds it calls them itself, up to twice, with pauses in which it listens again. Only paired headsets are let in, and the Kindle is not visible to others. Headphones that were not connected before are called at once. If nobody answers, Discodle tries this three times and then only listens, because calling disturbs the Wi-Fi: the chip has one antenna for both. The arrows on the call's page start another search.

The headset that is connected already goes first, or else the one that was used last by choice, or else the latest one that the firmware knows. A tap in the list makes it the only one for the rest of the call. The connection is given up after five seconds of silence instead of the usual 20, and then the same search begins again.

### Listening

`music_linux.go` plays like a music player does, over A2DP: 48 kHz stereo, coded with SBC in the highest quality that all headphones have to accept (joint stereo, 16 blocks, 8 bands, bitpool 51, 345 kbit/s), or less if the headphones ask for that. `avdtp.go` is the part of the Audio/Video Distribution Transport Protocol that a source needs for this, and `sbc.go` the coder. Headphones do not tell how fast they really play, so the clock of the Kindle decides when a packet is due, as with a phone. What the radio does not take in time is left out, and at most a tenth of a second waits in the kernel, so a bad connection does not add a delay that stays. The chip is asked to put this ahead of the Wi-Fi, with the vendor command that Android uses for chips of this make.

Meanwhile the telephone part of the headset is connected in the background, up to the point where a call could begin.

### The microphone

Discodle plays the phone's part of the Hands-Free Profile and presents the voice channel as a call. For **Use microphone** it pauses the music, tells the headset that there is a call, agrees on a codec, and opens an SCO link for both directions, in packets of 3.75 or 7.5 ms. mSBC (16 kHz) is preferred, CVSD (8 kHz) is the fallback. The older Headset Profile is used where there is nothing else. **Only listen** closes the link and lets the music go on. Headsets that are made for calls only are used in this way for listening, too; their microphone then stays closed, and the page offers it as before.

### The firmware's player

`player_linux.go` starts `gst-launch-0.10` with `mixersink` and feeds it 48 kHz stereo through a pipe of 4 KiB. The firmware does the rest, as for an audio book. The mixer takes samples at the speed at which they are heard, so the full pipe is the clock of the call. If headphones are paired but not connected, `btfd` is asked to bring them back, without a dialog, which fails after about six seconds. The firmware decides which headphones play; there is no list to choose from. Version 0.5.0 always listened in this way.

### Two traps

The wait in step 1 matters. On its way out, `btd` takes the power from the chip, asks for the slow clock of the serial port, and only then ends. An earlier version took the first of these for the end. Once it asked for the fast clock two milliseconds before `btd` asked for the slow one. With the slow clock, the kernel returns from an interrupt of that port without looking at its cause, so the interrupt never ends. The Kindle stood still until its watchdog restarted it. Measured six times with nothing but the firmware's own switch, the old rule called the chip free 65 to 124 ms after its power was gone, in the middle of `btd`'s change of the clock, and the new rule after 444 to 586 ms. If a Kindle restarts for whatever reason while Discodle has the chip, its Bluetooth stays off until it is switched on in Quick Settings, because `btfd` remembers its switch.

Two things were needed for a clean stream. The deepest idle state of the processor takes 700 µs to leave, but the serial port can hold only 160 µs of data. Discodle therefore keeps `/dev/cpu_dma_latency` open at 50 µs while the chip is taken over. And the thread that moves the sound gets a higher priority, because there is only one processor.

### Speed

The Kindle slows its processor down to 396 MHz whenever there is some idle time, and its memory to a small part of its own speed along with it. A call needs little of the processor at full speed, but more than all of it there. Then everything stands still for seconds, the Wi-Fi with it, until the governor gets a turn. The firmware prevents that for its own player: as long as headphones are connected, `btd` sets the governor to `performance`. It sets it back to `ondemand` when it gives up the chip.

So Discodle asks for full speed once a second during a call, with a switch that Amazon has added to the governor: a number of seconds written to `/sys/devices/system/cpu/cpufreq/ondemand/override`. It ends by itself, so nothing has to be put back. In the owner's first real call with a microphone, without this, the Kindle stood still again and again for 3 to 25 seconds, and lost its Wi-Fi over it.

### Sleep

`preventScreenSaver`, the usual way to keep a Kindle awake, also disables the power button. A call instead resets the idle timer every two minutes at most with `touchScreenSaverTimeout`, as a finger on the screen would. It changes no setting, so there is nothing to put back.

### Measured on the PW4

This table covers 0.5.0 and earlier. For timings with the new shared connection see [Verification](#verification).

| | |
| --- | --- |
| Quiet call in the app, no headphones | 2 % of the processor, 28 MB resident |
| Quiet call of 25 minutes without the interface | 3.3 % of the processor, 13 MB resident, no interruption, longest pause of the Go runtime 9 ms |
| Call of 14 minutes without the interface and without headphones, with somebody speaking 60 % of the time | 25 % of the processor, 14 MB resident, no packet lost or late, longest pause of the Go runtime 12 ms |
| Kindle's own player and mixer while sound plays | about 16 %. They are not needed any more where Discodle has the chip; its own coder takes 0.5 % of one core of a PC |
| Three voices at once, decoded and mixed, for A2DP / for a headset | 13 % / 9 % |
| Microphone: gate, level control and Opus | 6 % |
| Microphone delivers after a tap, in 0.5.0 | 2.8–6.6 s; 12–17 s if the headset was playing until then, since it does not answer a call right after that |
| CVSD both ways | 267 packets a second each way, longest gap 10–32 ms |
| mSBC both ways | 133 packets a second each way, longest gap 15 ms |
| New keys on entering a group of 2 / 10 / 25 people (MLS) | 53 / 140 / 294 ms |
| New keys when somebody else enters it | 119 / 142 / 161 ms, while the sound goes on |
| End-to-end encryption of a packet | 0.07 ms |
| Way to the voice server and back, over Wi-Fi | 35–150 ms |

The delay from a mouth to an ear has not been measured. Discodle itself adds 40 to 260 ms to put packets in order, and starts with 60. Headphones in music mode have a buffer of their own, and so has the Kindle's player where it is used; other projects report up to a second for that path. The telephone mode of a headset has no such buffers.

At most eight people are decoded at the same time. More would take too much of the only processor, and nobody could follow them.

## How it is built

```text
                         ui/voice.go: pages and buttons
                                       │
client/live_voice.go ───────────── call.Call: joins, reconnects, reopens the device
who is where, op 4, the ticket      │      │
                           voice.Conn      audio.Device
              WebSocket v8, UDP, RTP,      one connection to the headphones, A2DP or HFP and SCO;
            AES-GCM / XChaCha20, DAVE      GStreamer → firmware where that is not possible
                                    │      │
              packets of the others → audio.Mixer → samples
                      packets to send ← audio.Talker ← microphone
```

- `internal/voice` speaks to one voice server: gateway version 8, heartbeats, resume, IP discovery, RTP, transport encryption, and DAVE. It knows nothing about devices.
- `internal/audio` knows neither Discord nor the Kindle: a jitter buffer for every speaker, Opus through [go-opus](https://github.com/tphakala/go-opus), the mix, voice detection, push-to-talk and level control. It also defines `Device`.
- `internal/kindle/audio` holds the devices, the takeover of the chip, the connection to the headphones (`radio_linux.go`), signalling for music and for calls, and an SBC coder that also does mSBC. `New` returns nil where the tools are missing, and `Microphone` is false where the chip or the kernel does not fit. The app then offers less, instead of failing.
- `internal/call` keeps a call together: it asks the main gateway for a place, connects, reopens a lost device, and falls back to listening when there is no microphone.
- `internal/client/live_voice.go` keeps who is in which channel. Large snapshots are scanned without being held in memory.
- `cmd/voiceprobe` tests the audio hardware without Discord. It is not in the package. Build it with `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build ./cmd/voiceprobe`; `./voiceprobe -tone 440` plays, `./voiceprobe -mic` records levels, and `-change 6` goes back and forth between the two and prints how long that takes.

Everything is Go and is linked into the same static ARMv7 program, which grew from 10.1 to 12.3 MB. No library has to be installed.

**Jitter buffer.** Every speaker starts with 60 ms of delay. When a voice breaks off because a packet is late, the delay grows by what had to be filled in, up to 260 ms. The least that was in reserve during the last eight seconds of speech is taken back, down to a delay of 40 ms, by cutting single periods out of the voice. Gaps up to 100 ms are filled by Opus, from the copy in the next packet where there is one. After a break in the network, the last half second of what was said meanwhile is still played, a little faster. Discord's apps also send packets that hold nothing but padding, and end a sentence with a frame of one byte; the first count as received, and the second ends the voice without an invented tail.

**Keys.** The people in a channel are a group as in [MLS](https://www.rfc-editor.org/rfc/rfc9420.html), and agree on new keys whenever somebody comes or goes. That takes a Kindle a tenth of a second and more, so it has a goroutine of its own, and the sound goes on with the old keys until everybody is ready. All members may answer what the server proposes, but only the first answer counts, so Discodle leaves faster ones 0.8 seconds for it. It takes proposals from the server only, lets nobody in who is not in the channel, and refuses a group in which anybody else could propose changes. If a message does not fit, or the server says nothing for 15 seconds although it should, Discodle asks to be let in anew, and after two failures joins the channel again. The arithmetic is that of [mls-go](https://github.com/thomas-vilte/mls-go); the format of the encrypted sound and its keys are those of [dave-go](https://github.com/thomas-vilte/dave-go). Its ready-made session is not used. In version 0.6.1 it holds one lock over keys and sound, which would stop the sound of a Kindle for up to a second, and it cannot read several proposals in one message together with the current mls-go.

**Clocks.** The device decides when the next samples are due. For music that is the clock of the Kindle. A headset in a call gets one packet for every one that it sends; packets lost on the way in would leave gaps on the way out, so the time is watched as well.

**Reconnecting.** A lost voice gateway is resumed for up to 90 seconds. If that fails, or the session is over, Discodle joins again, up to six times with growing pauses. A lost main gateway does not end a call. Five minutes without any connection do, since a call keeps the Kindle awake. If somebody moves the account to another channel, the call follows. If the account joins elsewhere or is removed by a moderator, the call ends and says why.

**Leaving.** The microphone closes first, then Discord is told, and only then the headset goes back to the Kindle, which takes some seconds. Discord is told even if something hangs.

## Discord's side

The [public voice documentation](https://docs.discord.com/developers/topics/voice-connections) covers the voice server. How a personal account joins, what the snapshots contain and which events need a subscription follows [Discord Userdoccers](https://docs.discord.food/topics/voice-connections), a community reference. The same [limitations and account risk](discord.md) apply as for the rest of Discodle. Discodle identifies itself by name to the voice server and does not imitate another client.

[DAVE](https://daveprotocol.com/) is required by Discord for all but stage channels. Discodle offers version 1 and does not try to get around it. A voice server that does not accept that ends the call with a message.

## Limits and open questions

- That a real conversation works rests on what the owner reports of one call. Its delay and sound quality were not measured.
- Once the whole Kindle stopped reacting, about 40 seconds into a call with others, with the microphone off and without headphones. Only holding the power button helped. This was before Discodle asked for full speed (see [Speed](#speed)). It has not been seen since, but its cause was not found.
- One device, one firmware and one headset. The takeover needs a Broadcom chip on a serial port and the kernel's Bluetooth stack; other models may only be able to listen, or neither.
- The new connection was tried with one already connected headset. Searching for an absent headset and switching between several real headsets are still unverified on a Kindle.
- Every call takes the Bluetooth chip over now, also one in which nobody turns on a microphone. In 0.5.0 such a call left it to the firmware. This is the part that once made a Kindle restart (see [Two traps](#two-traps)); with the fix it was done more than ten times without trouble, but not yet for the length of a call.
- The Kindle's status bar shows Bluetooth as off during a call. Nothing else can use it meanwhile, such as an audio book.
- New headphones have to be paired in the Kindle's settings.
- Bluetooth and Wi-Fi share one antenna and one band. How well they get along during a call is unknown, now also for music. In one of six CVSD recordings the headset delivered less than half of its packets, for a reason that was not found.
- A call costs battery: Wi-Fi, Bluetooth and the processor stay awake. This has not been measured.
- No video, screen sharing, soundboard, volume per person, or calls in direct messages. No role in a stage channel other than the audience.
- Discord does not answer when a channel is full or closed to an account. After 12 seconds Discodle says that the channel may be full.

## Verification

**After 0.5.0, on a PW4 without Discord:** a local `voiceprobe` run on firmware 5.17.1.0.3 listed one paired, connected headset. The owner heard the intermittent test tone. The probe used six seconds per mode, starting and ending in stereo, and counted microphone samples and levels without saving audio.

- The first A2DP open took 10.13 s, including taking the chip over. The headset stayed connected during four changes. Opening the 16 kHz mSBC microphone took 0.19 s both times; switching back to 48 kHz stereo took 0.47 and 0.44 s. These are device-open times, not end-to-end latency.
- All three stereo intervals sent 450 packets each, with none skipped or dropped by the sender. Both microphone intervals had nonzero input. The device received 1,585 voice packets and filled seven gaps in its outgoing cadence.
- Release took 3.09 s. The firmware's Bluetooth services were running again, audio output reconnected and no probe or player remained. This did not test a Discord account or measure speech clarity.

The following PW4 tests used 0.5.0 or earlier.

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

**In a virtual machine, with the kernel's own Bluetooth stack.** For the way in which headphones are connected since 0.5.0. A PC started Linux 4.1.15, the version of the Kindle, as Ubuntu built it. A program played the chip on a serial line and the headphones, which were made of [Bumble](https://github.com/google/bumble), Google's Bluetooth stack; it shares no code with Discodle. Small programs played the firmware's daemon and its tools. Discodle's code was the same as on the Kindle except for the paths. The tools are not in the repository. The times come from a radio without distance, noise or Wi-Fi, so they show what the programs need and not what real headphones will do.

- Music arrived complete and without a gap. Decoded with ffmpeg, two test tones were 66 dB above everything else.
- Changing between music and the microphone took 10 to 40 ms, and 150 once on a busy PC. An echo from the headset came back unchanged, over mSBC and CVSD.
- Headphones that had been cut off by the firmware played after 6 seconds if they called by themselves, and after 7 if they only listened. Headphones that were idle played after 1.4 to 2.9 seconds. When both sides called at the same moment, it took 11 seconds.
- Headphones that went out of reach for two seconds went on playing. Longer than five, and switched off and on, they were lost and found again, in both modes.
- Three kinds of partial headsets: only music, only calls, only the older profile. One that hesitates before it plays, one that pauses by itself, one that wants to open channels of its own and hangs up when it may not, one that proves who it is at the same moment as the Kindle, and one that has forgotten the Kindle.
- Two headsets: change during a call, a favourite from an earlier day, one chosen while the other one was connected, and one that was not there.
- Taps in quick succession, leaving in every phase of a takeover, Bluetooth switched on in Quick Settings meanwhile, and `kill -9`. The firmware's Bluetooth was on again every time, and nothing was left behind.
- 80 changes in a row and five calls after each other left no open file, no goroutine and no memory behind.
- Five of these scenes also ran with the race detector, without a report.

**With mocks, on a PC:** `internal/voice` runs against a server that relays packets, hands out keys and is the delivery service of the MLS group. It checks that the server cannot read what is said. `TestInterop` puts Discodle and [discord.js](https://discord.js.org/docs/packages/voice/0.19.0) into the same call on that server. The two share no code; discord.js uses OpenMLS in Rust for DAVE. With `@discordjs/voice` 0.19.2 and `@snazzah/davey` 0.1.12 every frame arrived unchanged in both directions, with either one first in the channel, with either one changing the group, with two let in at once, while a third member came and went, after a lost gateway, with both transport encryptions, and without DAVE as on a stage. It runs only if Node and the package are there; the test says how. `internal/call` covers mute races, push-to-talk, missing and lost headphones, a missing microphone, a full channel, being moved, removed or replaced, and a new session. `internal/ui` covers the pages, the bar, the settings, the list of headphones and the end of a call when the app is covered. mSBC was compared with ffmpeg in both directions.

**Not checked:** a live Discord call with the new shared connection, headphones lost and found during a call on the Kindle, switching between real headsets, other Kindles and battery use.

## References

- [Sox Media Player for the PW4](https://www.mobileread.com/forums/showthread.php?t=329588), [gmplay-next](https://github.com/LamEnder/gmplay-next) and [audiobook.koplugin](https://github.com/stradichenko/audiobook.koplugin) for `mixersink`
- [kindle-hid-passthrough](https://github.com/zampierilucas/kindle-hid-passthrough) for taking the Broadcom chip over and for `cpu_dma_latency`
- [KindleAir](https://github.com/Amanse/KindleAir) and [kindle-bluetooth-audio](https://github.com/josiahdunn97/kindle-bluetooth-audio) for `btfd` and its properties
- The specifications of the [Bluetooth SIG](https://www.bluetooth.com/specifications/specs/) for A2DP, AVDTP and HFP
- [dave-go](https://github.com/thomas-vilte/dave-go) and [mls-go](https://github.com/thomas-vilte/mls-go), [go-opus](https://github.com/tphakala/go-opus)
- [Discord's voice documentation](https://docs.discord.com/developers/topics/voice-connections), the [DAVE protocol](https://github.com/discord/dave-protocol) and [Discord Userdoccers](https://github.com/discord-userdoccers/discord-userdoccers)

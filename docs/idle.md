# Idle resources

Discodle is still foreground-only. A covered window ends calls, closes Live,
flushes pending saves and stops reading the raw touch panel. It does not
keep Wi-Fi awake, collect notifications or start a background service.

## What stays in memory

- For a brief cover, keep the drawing surfaces. After **five seconds**
  hidden, one event releases the logical page, X comparison and upload
  buffers, optional scaled page, font faces, keyboard image, hit targets,
  derived chat layouts and inactive Zhuyin dictionary. Close idle HTTP
  connections and ask Go to return unused memory to the OS once. There
  is no recurring cleanup timer.
- Keep the reading position, offline library, draft, current image, small
  artwork cache and active Zhuyin composition. This is not a sign-out or
  vault lock. Returning rebuilds a full page locally. An overlay whose
  deadline passed while covered is removed before that paint.
- While visible, a quiet poll with no content or status change does not
  paint at either end. A new post shifts existing snippets with their posts;
  new rows and mentions are measured again, and page breaks are recomputed.
  Edits, REST replacements, private replies and changes of language, zone
  or learned role names invalidate the layout.
- The Gateway reader reuses its scratch only within one connection. It
  starts with 2 KiB for JSON and grows to at most 36 KiB for that window,
  not to the size of a startup snapshot. This trades a small, bounded
  amount of live memory for fewer allocations on every packet.

## Host measurements

Compared with `9727d95`, using Go 1.27.5 on Linux/amd64 under WSL,
`GOMAXPROCS=2`, `GOMEMLIMIT=56MiB`. No real account or network traffic.
These are not PW4 battery, CPU utilization or on-device RAM measurements.

**Process RSS**, median of three runs each, empty data directory on an
isolated 1072 × 1448 × 24 Xvfb display. Read `VmRSS` from the reader's
`/proc/PID/status`, excluding the X server.

| Login screen | Before | After |
|---|---:|---:|
| Visible at 3 s | 22,656 KiB | 20,992 KiB |
| 7 s after unmapping | 22,656 KiB | 12,328 KiB |
| 7 s hidden again after remapping and five brief hide/show cycles | 26,624 KiB | 12,416 KiB |

Both builds were already quiet when covered. The trim can cost a short
burst of CPU. On a separate 758 × 1024 × 16 run, the new reader's
user + system CPU tick count did not advance between seconds 7 and 72
hidden. The host has no Kindle touch panel.

**Synthetic work**, median of five runs per build. Times are elapsed
per operation; bytes are **allocated per operation**, not retained RAM.
Assets were on a Linux RAM filesystem. UI timings exclude X upload.

| Operation | Before → after | Bytes before → after |
|---|---:|---:|
| Construct reader and render login | 11.55 → 4.68 ms | 5,767,461 → 3,333,210 |
| Insert and render a post in an 80-post mixed-script chat | 7.08 → 3.40 ms | 181,239 → 7,898 |
| Decode compressed heartbeat ACK | 15.25 → 1.41 µs | 47,227 → 324 |
| Decode and filter another room's post | 29.88 → 11.96 µs | 47,539 → 593 |
| Same with a 3,200-byte body of text | 70.26 → 32.87 µs | 91,803 → 3,862 |

The packet benchmark starts at the WebSocket message reader, not the
network. The baseline used the same fixtures and extracted the old
per-packet decode path after `NextReader`. To repeat on a new build:

```sh
go test -p 1 -run '^$' -bench 'Benchmark(Reader|LiveTraffic)' -benchmem -benchtime=750ms -count=5 -cpu=2 ./internal/ui ./internal/client
go test -v -count=1 -run '^TestTrimFullLibrary$' ./internal/ui
```

The second command logs a separate **Go heap** estimate over an empty
test after collection. It fills eight conversations of 80 posts, uses
Zhuyin, switches back to Latin and trims. It excludes X, the process
image and network buffers. In this fixture the median hidden heap over
the empty test was 7,129 KiB before and 1,777 KiB after. Judge correctness
by the checks, not a fixed heap threshold.

## Paperwhite 4 check

On firmware 5.17.1.0.3, the ARM program from the combined preview package
ran with an empty data directory, `GOMEMLIMIT=56MiB`, `GOMAXPROCS=2` and
the Kindle's own 1072 × 1448 × 8 X server. A test switched languages,
opened the empty sign-in keyboard, then unmapped and remapped the window.
The keyboard closes on cover on this screen. No account was used.

| One run, not a comparison between releases | Reader RSS | Open touch devices |
|---|---:|---:|
| Keyboard visible | 15,064 KiB | 1 |
| 1.1 s covered | 15,064 KiB | 0 |
| 6.8 s covered | 7,312 KiB | 0 |
| First return | 12,260 KiB | 1 |
| After two more brief covers and returns | 14,604 KiB | 1 |

The process's user and system CPU tick sum did not advance over the next
five seconds after trimming. The language control and keyboard area
redrew as expected, the language switch still worked and the power
icon exited the app. This tests X visibility, not device sleep, battery
life, physical touch recognition or the quality of an E-Ink refresh.

## Verification limits

The native tests, race detector, vet and ARMv7 build and vet passed. The
client, display, IME, Kindle and UI package tests passed under QEMU user
10.2.1 (`cortex-a9`). The older 6.2 emulator faulted intermittently in
UI tests on both the baseline and the new code. The live X11 test passed
six times per geometry on both Linux/amd64 and emulated ARMv7, at
1072 × 1448 × 24, 758 × 1024 × 16 and 600 × 800 × 8.

Before adding background delivery, check hide/return latency, private
memory and power through real sleep/wake cycles on a Kindle. Keeping a
socket alive would be a separate behavior change.

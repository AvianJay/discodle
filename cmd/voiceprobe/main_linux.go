// Voiceprobe checks what the audio hardware of a Kindle can do, without
// Discord. It is a diagnostic tool and not part of the package.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	kindle "discodle/internal/kindle/audio"
)

func main() {
	mic := flag.Bool("mic", false, "use the microphone")
	length := flag.Duration("t", 5*time.Second, "how long")
	changes := flag.Int("change", 0, "afterwards change so many times between listening and the microphone, for as long each")
	use := flag.Int("use", 0, "use this one of the headsets that the Kindle is paired with, counted from 1")
	tone := flag.Float64("tone", 0, "frequency of a tone for the earphones, 0 for silence")
	level := flag.Float64("level", 2500, "its amplitude, up to 32767")
	beep := flag.Duration("beep", 0, "switch the tone on and off in this rhythm")
	out := flag.String("o", "", "write what the microphone hears to this file, as raw samples")
	watch := flag.Bool("monitor", false, "count what passes between kernel and chip")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	began := time.Now()
	trace := func(s string) { fmt.Printf("%7.2fs  %s\n", time.Since(began).Seconds(), s) }
	if *watch {
		m, err := startMonitor(trace)
		if err != nil {
			trace("no monitor: " + err.Error())
		} else {
			defer m.report()
		}
	}
	outlet := kindle.New()
	if outlet == nil {
		trace("this device has no player that Discodle knows")
		return
	}
	outlet.Trace = trace
	outlet.Button = func() { trace("button") }
	trace(fmt.Sprintf("can use a microphone: %v", outlet.Microphone()))
	// Their names stay out of what this prints.
	for i, h := range outlet.Headsets() {
		trace(fmt.Sprintf("headset %d: connected %v, chosen %v", i+1, h.Connected, h.Chosen))
		if i+1 == *use {
			outlet.Choose(h.ID, true)
		}
	}
	outlet.Awake(true)
	defer outlet.Awake(false)
	defer func() {
		at := time.Now()
		outlet.Release()
		trace(fmt.Sprintf("Bluetooth was given back in %.2f s", time.Since(at).Seconds()))
	}()
	for i := 0; i <= *changes && ctx.Err() == nil; i++ {
		if err := run(ctx, outlet, *mic != (i%2 == 1), *length, *tone, *level, *beep, *out, trace); err != nil {
			trace("failed: " + err.Error())
			return
		}
	}
	trace("done")
}

func run(ctx context.Context, outlet *kindle.Outlet, mic bool, length time.Duration, tone, level float64, beep time.Duration, out string, trace func(string)) (err error) {
	trace(fmt.Sprintf("opening, with the microphone: %v", mic))
	asked := time.Now()
	device, err := outlet.Open(ctx, mic, true)
	if err != nil {
		return err
	}
	defer func() {
		at := time.Now()
		err = errors.Join(err, device.Close())
		trace(fmt.Sprintf("closed in %.2f s", time.Since(at).Seconds()))
	}()
	format := device.Format()
	trace(fmt.Sprintf("open after %.2f s: %d Hz, %d channels, microphone %d Hz", time.Since(asked).Seconds(), format.Rate, format.Channels, device.Microphone()))
	var file *os.File
	if out != "" {
		if file, err = os.Create(out); err != nil {
			return err
		}
		defer file.Close()
	}
	var played, recorded atomic.Int64
	var phase, sum, peak float64
	var count, silent int
	var line []float64
	first := time.Now()
	report := func(half int) {
		if half <= len(line) || count == 0 {
			return
		}
		line = append(line, math.Sqrt(sum/float64(count)))
		sum, count = 0, 0
	}
	device.Listen(true)
	run, cancel := context.WithTimeout(ctx, length)
	defer cancel()
	err = device.Run(run, func(pcm []int16) {
		at := time.Duration(played.Load()) * time.Second / time.Duration(format.Rate)
		on := tone > 0 && (beep == 0 || at/beep%2 == 0)
		for i := 0; i < len(pcm); i += format.Channels {
			v := 0.0
			if on {
				v = level * math.Sin(phase)
				phase += 2 * math.Pi * tone / float64(format.Rate)
			}
			for c := range format.Channels {
				pcm[i+c] = int16(v)
			}
		}
		if played.Add(int64(len(pcm) / format.Channels)); played.Load() == int64(len(pcm)/format.Channels) {
			trace("the device asks for sound")
		}
	}, func(pcm []int16) {
		if recorded.Add(int64(len(pcm))) == int64(len(pcm)) {
			trace("the microphone delivers")
			first = time.Now()
		}
		for _, v := range pcm {
			f := float64(v)
			sum += f * f
			peak = max(peak, math.Abs(f))
			if v == 0 {
				silent++
			}
		}
		count += len(pcm)
		report(int(time.Since(first) / (500 * time.Millisecond)))
		if file != nil {
			_ = binary.Write(file, binary.LittleEndian, pcm)
		}
	})
	if errors.Is(err, context.DeadlineExceeded) {
		err = nil
	}
	trace(fmt.Sprintf("played %.2f s of sound", float64(played.Load())/float64(format.Rate)))
	if n := recorded.Load(); n > 0 {
		text := ""
		for _, l := range line {
			text += fmt.Sprintf(" %.0f", l)
		}
		trace(fmt.Sprintf("recorded %.2f s, peak %.0f, %.0f %% digital silence, RMS per half second:%s",
			float64(n)/float64(device.Microphone()), peak, 100*float64(silent)/float64(n), text))
	}
	return err
}

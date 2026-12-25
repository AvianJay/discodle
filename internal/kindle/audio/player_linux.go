package audio

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	sound "discodle/internal/audio"
)

// player is the Kindle's own way to play sound: samples go through a pipe to
// GStreamer, whose sink hands them to the firmware's mixer (audiomgrd). The
// mixer passes them on to whatever is connected. It takes them at the speed
// at which they are heard, so a full pipe is the clock.
type player struct {
	cmd    *exec.Cmd
	pipe   *os.File
	ended  chan struct{} // the process is gone
	stop   context.CancelFunc
	lost   chan struct{} // the headphones are
	once   sync.Once
	closed func()
}

const (
	playerRate = 48000 // that of Opus, so that nothing is resampled here
	pipeSize   = 4096  // the least there is, 21 ms
)

func openPlayer(trace func(string), closed func()) (*player, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if raw, err := w.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) { _, _ = unix.FcntlInt(fd, unix.F_SETPIPE_SZ, pipeSize) })
	}
	args := "-q fdsrc fd=0 blocksize=3840 ! audio/x-raw-int,rate=48000,channels=2,width=16,depth=16,signed=true,endianness=1234 ! " +
		"mixersink buffer-time=120000 latency-time=20000"
	cmd := exec.Command(launcher, strings.Fields(args)...)
	cmd.Env, cmd.Dir, cmd.Stdin = append([]string{"HOME=/nonexistent"}, toolPath...), "/", r
	if err := cmd.Start(); err != nil {
		w.Close()
		return nil, sound.ErrUnsupported
	}
	ctx, stop := context.WithCancel(context.Background())
	p := &player{cmd: cmd, pipe: w, ended: make(chan struct{}), stop: stop, lost: make(chan struct{}), closed: closed}
	go func() {
		_ = cmd.Wait()
		close(p.ended)
	}()
	go p.follow(ctx)
	trace("the player is running")
	return p, nil
}

// follow notices when the headphones are gone. The mixer goes on without them
// and does not tell. Nothing runs between two events but one sleeping tool.
func (p *player) follow(ctx context.Context) {
	for ctx.Err() == nil {
		began := time.Now()
		cmd := exec.CommandContext(ctx, waitEvent, "-s", "30", btfd, "BTstateChanged")
		cmd.Env = toolPath
		_ = cmd.Run()
		// The mixer hears of it a moment later. The pause also keeps a
		// broken tool from becoming a busy loop.
		if rest(ctx, max(time.Second-time.Since(began), 300*time.Millisecond)) != nil {
			return
		}
		if !outputReady() && ctx.Err() == nil {
			close(p.lost)
			return
		}
	}
}

func (p *player) Format() sound.Format { return sound.Format{Rate: playerRate, Channels: 2} }
func (p *player) Microphone() int      { return 0 }
func (p *player) Listen(bool)          {}

func (p *player) Run(ctx context.Context, fill, _ func([]int16)) error {
	defer hurry()()
	pcm := make([]int16, playerRate/50*2)
	b := make([]byte, 0, 2*len(pcm))
	for ctx.Err() == nil {
		select {
		case <-p.lost:
			return sound.ErrLost
		case <-p.ended:
			return sound.ErrLost
		default:
		}
		fill(pcm)
		b = b[:0]
		for _, v := range pcm {
			b = binary.LittleEndian.AppendUint16(b, uint16(v))
		}
		// At its start the player needs up to a second.
		_ = p.pipe.SetWriteDeadline(time.Now().Add(4 * time.Second))
		if _, err := p.pipe.Write(b); err != nil {
			return sound.ErrLost
		}
	}
	return ctx.Err()
}

func (p *player) Close() error {
	p.once.Do(func() {
		p.stop()
		// The end of the pipe lets the player say goodbye to the mixer.
		_ = p.pipe.Close()
		select {
		case <-p.ended:
		case <-time.After(1500 * time.Millisecond):
			_ = p.cmd.Process.Kill()
			<-p.ended
		}
		p.closed()
	})
	return nil
}

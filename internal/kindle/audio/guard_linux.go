package audio

import (
	"io"
	"os/exec"
	"syscall"
)

// guard undoes a change to the Kindle if this program dies before it can do
// so itself. It is a shell that sleeps until the pipe to it breaks.
type guard struct {
	pipe io.WriteCloser
	cmd  *exec.Cmd
}

// newGuard starts it, before the change is made. The command is a constant of
// this package, never something from outside.
func newGuard(command string) (*guard, error) {
	cmd := exec.Command("/bin/sh", "-c", "trap '' HUP INT TERM; read -r line || { "+command+"; }")
	cmd.Env, cmd.Dir = toolPath, "/"
	// Not in the group of a terminal or launcher that takes everything down.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &guard{pipe: pipe, cmd: cmd}, nil
}

// dismiss is for after the change was undone in the regular way.
func (g *guard) dismiss() {
	if g == nil {
		return
	}
	_, _ = io.WriteString(g.pipe, "done\n")
	_ = g.pipe.Close()
	_ = g.cmd.Wait()
}

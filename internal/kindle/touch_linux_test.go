package kindle

import (
	"errors"
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestPanelProbeLeavesReadInterruptible(t *testing.T) {
	// A quiet pipe stands in for a panel with no finger down. Probing it
	// should fail, but must not strand a kernel read across a hide/show.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	defer r.Close()
	var bits [8]byte
	if evctl(r, evioc(0x20+evAbs, uintptr(len(bits))), unsafe.Pointer(&bits[0])) {
		t.Fatal("pipe reported panel capabilities")
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case <-done:
		t.Fatal("read should be parked until close")
	case <-time.After(10 * time.Millisecond):
	}
	r.Close()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("closing the panel did not interrupt the pending read")
	}
}

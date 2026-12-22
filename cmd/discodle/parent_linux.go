package main

import "golang.org/x/sys/unix"

// launch.sh keeps a shell between the Library launcher and this process. The
// launcher kills that shell when another application takes over; the kernel
// then sends SIGHUP here, so the event loop can decide whether to stay.
//
// The setting belongs to the calling thread and lasts only as long as it
// does. Package initialization runs on the main thread, which never exits.
func init() {
	_ = unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(unix.SIGHUP), 0, 0, 0)
}

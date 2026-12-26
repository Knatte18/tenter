// watch.go waits for a process that is not a child of tenter's.

package tent

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	// openProcessCall is the number of the call pidfd_open, which package syscall lacks.
	openProcessCall = 434
	// readable is POLLIN, which an open process gives when it has ended.
	readable = 1
)

// pollFile is struct pollfd from poll.h.
type pollFile struct {
	number int32
	events int16
	got    int16
}

// watchProcess returns a function that waits until the process has ended, also when it has ended already.
// The process stays open until that function is called, which may happen once.
func watchProcess(process int) (wait func(), err error) {
	opened, _, errno := syscall.Syscall(openProcessCall, uintptr(process), 0, 0)
	if errno == syscall.ESRCH {
		return func() {}, nil
	} else if errno != 0 {
		return nil, fmt.Errorf("tenter cannot watch the first process of the tent: %w", errno)
	}
	return func() {
		defer syscall.Close(int(opened))
		polled := pollFile{number: int32(opened), events: readable}
		for {
			_, _, errno := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&polled)), 1, 0, 0, 0, 0)
			if !errors.Is(errno, syscall.EINTR) {
				return
			}
		}
	}, nil
}

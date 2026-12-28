// foreground.go starts the program in the foreground of the tent's terminal.
// Only a process of the program's own can do that before the program runs, so tenter's own file runs in between.

package inside

import (
	"runtime"
	"syscall"
	"unsafe"
)

// foregroundArgument is the first argument that makes tenter's own file go to the foreground and become a program.
const foregroundArgument = "foreground-program-in-the-tent"

// takeTerminal makes a terminal at input the one of this session, and reports whether there is one.
func takeTerminal() (bool, error) {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, 0, syscall.TIOCSCTTY, 0)
	if errno == syscall.ENOTTY {
		return false, nil
	} else if errno != 0 {
		return false, errno
	}
	return true, nil
}

// goToForeground puts the process group of this process in the foreground of the terminal at input.
// The process must have a group of its own.
func goToForeground() error {
	const (
		block   = 0 // SIG_BLOCK
		replace = 2 // SIG_SETMASK
	)
	// The signals a thread blocks are its own.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// The kernel stops a background process that asks for this, unless the signal is held off.
	// Ignoring it would not do, since the program would inherit that.
	blocked, before := uint64(1)<<(syscall.SIGTTOU-1), uint64(0)
	if err := changeBlocked(block, &blocked, &before); err != nil {
		return err
	}
	group := int32(syscall.Getpgrp())
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, 0, syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&group)))
	if errno != 0 {
		return errno
	}
	return changeBlocked(replace, &before, nil)
}

// changeBlocked changes which signals this thread blocks, and fills in those it blocked before unless that is nil.
func changeBlocked(how int, signals, before *uint64) error {
	_, _, errno := syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, uintptr(how),
		uintptr(unsafe.Pointer(signals)), uintptr(unsafe.Pointer(before)), unsafe.Sizeof(*signals), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

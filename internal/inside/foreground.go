// foreground.go starts the program in the foreground of the tent's terminal.
// Only a process of the program's own can do that before the program runs, so tenter's own file runs in between.

package inside

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// foregroundArgument is the first argument that makes tenter's own file go to the foreground and become a program.
const foregroundArgument = "foreground-program-in-the-tent"

// reportNumber is the number of the open file where that process writes why it could not become the program.
const reportNumber = 3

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

// forkInForeground starts the program at path in the foreground, and returns its process id.
// ownFile is tenter's own file, and attributes must give the program a process group of its own.
func forkInForeground(ownFile, path string, arguments []string, attributes *syscall.ProcAttr) (int, error) {
	report, theirReport, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer report.Close()
	attributes.Files = append(attributes.Files, theirReport.Fd())
	process, err := syscall.ForkExec(ownFile, append([]string{ownFile, foregroundArgument, path}, arguments...), attributes)
	theirReport.Close()
	if err != nil {
		return 0, err
	}
	var number uint32
	err = binary.Read(report, binary.LittleEndian, &number)
	if errors.Is(err, io.EOF) {
		// The kernel closed the other end when the program took over.
		return process, nil
	} else if err != nil {
		return 0, err
	}
	_, _ = syscall.Wait4(process, nil, 0, nil)
	return 0, syscall.Errno(number)
}

// becomeProgram goes to the foreground of the terminal at input, and turns this process into the program at path.
// It returns an exit code only when that fails.
func becomeProgram(path string, arguments []string) int {
	report := os.NewFile(reportNumber, "report")
	err := goToForeground()
	if err == nil {
		err = KeepFilesFromPrograms()
	}
	if err == nil {
		err = syscall.Exec(path, arguments, os.Environ())
	}
	// When this fails, the first program is gone, and the tent ends too.
	_ = binary.Write(report, binary.LittleEndian, notStarted(err).Number)
	return exitFailed
}

// goToForeground puts the process group of this process in the foreground of the terminal at input.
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

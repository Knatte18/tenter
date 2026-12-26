// Package inside is tenter's own first program in a tent.
// It starts the user's program when it is told to, and tells the one who made the tent how that went.
// The two talk through a socket, which the user's program does not get.
package inside

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"syscall"
)

// Argument is the first argument that makes tenter's own file run as the first program in a tent.
const Argument = "first-program-in-the-tent"

// SocketNumber is the number of the open file that the first program finds its socket at.
const SocketNumber = 3

const (
	// closeRangeCall is the number of the call close_range, which package syscall lacks.
	closeRangeCall = 436
	// closeWhenStarting is CLOSE_RANGE_CLOEXEC.
	closeWhenStarting = 4
	// executable is the right to start a file, as the access call takes it.
	executable = 1
)

// exitFailed is the exit code when no program was started.
const exitFailed = 1

// KeepFilesFromPrograms marks every open file above 2, so that no program this process starts gets it by accident.
func KeepFilesFromPrograms() error {
	if _, _, errno := syscall.Syscall(closeRangeCall, 3, math.MaxUint32, closeWhenStarting); errno != 0 {
		return fmt.Errorf("mark the open files: %w", errno)
	}
	return nil
}

// Run runs as the first program in a tent, and returns its exit code.
// The process must have been started for this, with the socket as its open file number 3.
func Run() int {
	// Nothing the agent starts may read the memory or the open files of this process.
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return exitFailed
	}
	if err := KeepFilesFromPrograms(); err != nil {
		return exitFailed
	}
	socket := os.NewFile(SocketNumber, "socket")
	if err := (Message{Kind: Ready}).send(socket); err != nil {
		return exitFailed
	}
	start, err := readStart(socket)
	if err != nil {
		return exitFailed
	}
	process, refusal := startProgram(start)
	if refusal != (Message{}) {
		// When this fails, the maker of the tent is gone, and the tent ends too.
		_ = refusal.send(socket)
		return exitFailed
	}
	if err := (Message{Kind: Started}).send(socket); err != nil {
		return exitFailed
	}
	code := waitFor(process)
	_ = Message{Kind: Ended, Number: uint32(code)}.send(socket)
	return code
}

// startProgram starts the program in a session of the tent's own, and returns its process id.
// The message is empty unless the program could not be started.
func startProgram(start Start) (process int, refusal Message) {
	path := start.Path
	if path == "" {
		found := false
		if path, found = findProgram(start.SearchPath, start.Arguments[0]); !found {
			return 0, Message{Kind: NotFound}
		}
	}
	if _, err := syscall.Setsid(); err != nil {
		return 0, notStarted(err)
	}
	if err := limitOpenFiles(start.OpenFiles); err != nil {
		return 0, notStarted(err)
	}
	process, err := syscall.ForkExec(path, start.Arguments, &syscall.ProcAttr{
		Dir:   start.Folder,
		Env:   start.Environment,
		Files: []uintptr{0, 1, 2},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	if err != nil {
		return 0, notStarted(err)
	}
	return process, Message{}
}

// notStarted returns the message for an error from the kernel.
func notStarted(err error) Message {
	number := syscall.EINVAL
	errors.As(err, &number)
	return Message{Kind: NotStarted, Number: uint32(number)}
}

// findProgram returns the first program called name in folders.
func findProgram(folders []string, name string) (string, bool) {
	for _, folder := range folders {
		path := filepath.Join(folder, name)
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && syscall.Access(path, executable) == nil {
			return path, true
		}
	}
	return "", false
}

// limitOpenFiles sets the soft limit on open files for this process and the programs it starts.
func limitOpenFiles(soft uint64) error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	limit.Cur = min(soft, limit.Max)
	return syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)
}

// waitFor waits until the process has ended.
// It returns the process's exit code, or 128 and the number of the signal that ended it.
func waitFor(process int) int {
	for {
		var status syscall.WaitStatus
		_, err := syscall.Wait4(process, &status, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		} else if err != nil {
			return exitFailed
		}
		return ExitCode(status)
	}
}

// ExitCode returns the exit code of a process that has ended, or 128 and the number of the signal that ended it.
func ExitCode(status syscall.WaitStatus) int {
	if status.Signaled() {
		return 128 + int(status.Signal())
	}
	return status.ExitStatus()
}

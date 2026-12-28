// Package inside is tenter's own first program in a tent.
// It starts the user's program when it is told to, and tells the one who made the tent how that went.
// Later it tells when the program stops, goes on and ends.
// Where the kernel can, it keeps the program from the sockets outside that the start message does not open.
// When the start message asks for it, the first program becomes the program instead, and then tells nothing more.
// It can also stay and run one program after the other as it is asked to, each of which can start no other.
// When its input is a terminal, the program has that terminal, and starts in the foreground there.
// It also passes on the signals it is sent, and carries connections from ports in the tent to the sockets that lead out.
// The two talk through a socket, which the user's program does not get.
package inside

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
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

// RunWhenAsked does what a process in a tent was started for, when arguments ask for that, and never returns then.
// arguments are all those of this process, with its own file first.
// The first program in a tent must have the socket as its open file number 3.
func RunWhenAsked(arguments []string) {
	const beforeProgram = 3
	switch {
	case len(arguments) == 2 && arguments[1] == Argument:
		os.Exit(run(arguments[0]))
	case len(arguments) > beforeProgram && arguments[1] == foregroundArgument:
		os.Exit(becomeAfter(goToForeground, arguments[2], arguments[beforeProgram:]))
	case len(arguments) > beforeProgram && arguments[1] == aloneArgument:
		os.Exit(becomeAfter(giveUpProcesses, arguments[2], arguments[beforeProgram:]))
	}
}

// run runs as the first program in a tent, and returns its exit code.
// ownFile is the file that this process runs from.
func run(ownFile string) int {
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
	// Both the start message and the signals after it are read through this one, which may read ahead.
	orders := bufio.NewReader(socket)
	start, err := readStart(orders)
	if err != nil {
		return exitFailed
	}
	if err := limitSockets(start.SocketFolders); err != nil {
		_ = notStarted(err).send(socket)
		return exitFailed
	}
	if start.Serves {
		if err := limitOpenFiles(start.OpenFiles); err != nil {
			_ = notStarted(err).send(socket)
			return exitFailed
		}
		return serve(ownFile, socket)
	}
	if start.Becomes {
		_ = notStarted(becomeStarted(start)).send(socket)
		return exitFailed
	}
	process, refusal := startProgram(ownFile, start)
	if refusal != (Message{}) {
		// When this fails, the maker of the tent is gone, and the tent ends too.
		_ = refusal.send(socket)
		return exitFailed
	}
	// The program got the limit it was meant to have when it was started, so this one is only for the relays.
	if err := raiseOpenFiles(); err != nil {
		return exitFailed
	}
	if err := (Message{Kind: Started}).send(socket); err != nil {
		return exitFailed
	}
	go passSignals(orders, process)
	code := waitFor(process, socket)
	_ = Message{Kind: Ended, Number: uint32(code)}.send(socket)
	return code
}

// becomeStarted makes this process the program that start describes, and returns only when that fails.
func becomeStarted(start Start) error {
	if err := syscall.Chdir(start.Folder); err != nil {
		return err
	}
	if err := limitOpenFiles(start.OpenFiles); err != nil {
		return err
	}
	return syscall.Exec(start.Path, start.Arguments, start.Environment)
}

// passSignals sends each signal that comes from the one who made the tent to a process group.
func passSignals(from io.Reader, group int) {
	for {
		message, err := ReadMessage(from)
		if err != nil {
			return
		}
		if message.Kind == Signal {
			// This fails only when the group is gone.
			_ = syscall.Kill(-group, syscall.Signal(message.Number))
		}
	}
}

// startProgram starts the program in a session of the tent's own, and returns its process id.
// The program gets a process group of its own, and finds the relays listening.
// The message is empty unless the program could not be started.
func startProgram(ownFile string, start Start) (process int, refusal Message) {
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
	if err := startRelays(start.Relays); err != nil {
		return 0, notStarted(err)
	}
	if err := limitOpenFiles(start.OpenFiles); err != nil {
		return 0, notStarted(err)
	}
	// The kernel sends SIGHUP to the leader of the session when its terminal is gone,
	// and the program decides itself what a hangup means.
	// A caught signal goes back to the default in the program, and an ignore from nohup must stay.
	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	}
	hasTerminal, err := takeTerminal()
	if err != nil {
		return 0, notStarted(err)
	}
	attributes := &syscall.ProcAttr{
		Dir:   start.Folder,
		Env:   start.Environment,
		Files: []uintptr{0, 1, 2},
		// A program in the group of this process could not be stopped, since the parent of that group is outside.
		Sys: &syscall.SysProcAttr{Setpgid: true},
	}
	if hasTerminal {
		process, err = startByOwnFile(ownFile, foregroundArgument, path, start.Arguments, attributes)
	} else {
		process, err = syscall.ForkExec(path, start.Arguments, attributes)
	}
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

// waitFor waits until the process has ended, and writes a message each time it stops or goes on.
// It returns the process's exit code, or 128 and the number of the signal that ended it.
func waitFor(process int, messages io.Writer) int {
	for {
		var status syscall.WaitStatus
		_, err := syscall.Wait4(process, &status, syscall.WUNTRACED|syscall.WCONTINUED, nil)
		// When a message cannot be sent, the maker of the tent is gone, and the tent ends too.
		switch {
		case errors.Is(err, syscall.EINTR):
		case err != nil:
			return exitFailed
		case status.Stopped():
			_ = Message{Kind: Stopped}.send(messages)
		case status.Continued():
			_ = Message{Kind: Continued}.send(messages)
		default:
			return ExitCode(status)
		}
	}
}

// ExitCode returns the exit code of a process that has ended, or 128 and the number of the signal that ended it.
func ExitCode(status syscall.WaitStatus) int {
	if status.Signaled() {
		return 128 + int(status.Signal())
	}
	return status.ExitStatus()
}

// Package tent makes a tent from a finished list, and runs one program in it.
// It checks from outside that each mount landed where it should before the program is started.
// It covers the sockets of programs outside that lie in what the list opens, but for those the list opens too.
// The tent is gone when the program ends, with every process in it.
// A tent can also last, and run one program after the other until it is ended.
package tent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/terminal"
)

// Program is what a tent is made for.
type Program struct {
	Name string
	// Path is where the program lies in the tent, full or seen from the start folder.
	// When it is empty, the name is looked up in the PATH of the tent.
	Path string
	// Arguments do not hold the name.
	Arguments []string
	// ReplacesFirst makes the tent's first program become this one, so that no process is made for it.
	// Path must then be a full path, and the program gets no relays, and no signal but the SIGTERM that Asked leads to.
	ReplacesFirst bool
}

// User is the user who owns the tent.
type User struct {
	Name string
	// Number and Group are those the user has outside.
	Number int
	Group  int
	// Home is the full path of the home folder.
	Home string
}

// Input is what a tent is made from.
type Input struct {
	// Bwrap is the full path of bwrap, which must lie where no agent can write.
	Bwrap string
	// Filter is the system call filter, in the kernel's own format.
	Filter []byte
	List   place.List
	// IsReadOnly leaves nothing in the tent that can be written in, its own /tmp, /dev and home folder included.
	// List must then open nothing for writing, and hold no PutIn in a folder that it opens.
	IsReadOnly bool
	// SystemLinks holds the paths that are links in every tent when they are links outside.
	SystemLinks []string
	User        User
	// Explanation is the content of /etc/tenter, for the agent to read.
	Explanation string
	// Certificates is the content of place.CertificatesFile. When it is empty, the tent has no such file.
	Certificates []byte
	// Git is the looked-up path of the file that the name git leads to in the tent.
	// This process's own file lies there in the tent, and the real git elsewhere. When it is empty, the tent has no git.
	Git string
	// GitConfig is the content of /etc/gitconfig. When it is empty, the tent has no such file.
	GitConfig string
	Program   Program
	// SocketFolder is the looked-up path of the folder with the sockets that lead out of the tent.
	// When it is empty, the tent has no way out.
	SocketFolder string
	// Relays lead from ports in the tent to sockets, each of which is named as it is in SocketFolder.
	Relays []inside.Relay

	// Input, Output and Errors are those of the program, which gets a terminal or pipes of its own for them.
	Input  io.Reader
	Output io.Writer
	Errors io.Writer
	// Opened is called when what the tent mounts is opened, and before any of it is mounted. It must be set.
	// It can be called several times, once for each time that the tent is made anew.
	Opened func()
	// FreesMemory gives the memory that this process no longer uses back to the system before the tent is made.
	// It costs a garbage collection of the whole process, and is meant for one that then only waits for this tent.
	FreesMemory bool
	// Made is called when the tent is made and before the program is started.
	// It gets the number that the tent's first process has outside. An error stops the start.
	Made func(firstProcess int) error
	// Asked sends SIGTERM to the program when it is closed, and does nothing before the program is started.
	// It may be nil, and counts only for a program that replaces the first one.
	Asked <-chan struct{}
	// Ended kills the tent when it is closed. It may be nil.
	Ended <-chan struct{}

	// Outer says which of Input, Output and Errors are a terminal.
	Outer terminal.Outer
	// Signals gives the signals that this process gets.
	// Before the program is started, one that would end a program ends the run.
	// Later all are passed on, but for SIGWINCH.
	Signals <-chan os.Signal
	// Stop stops this process as SIGTSTP does, and returns when it has been continued.
	// With wholeGroup it first stops the rest of the process group, as the key Ctrl-Z does.
	// It also returns when nobody is left who could continue this process, which then gets SIGHUP.
	// It must be set when Signals is.
	Stop func(wholeGroup bool)
}

// BwrapError means that bwrap could not make the tent.
type BwrapError struct {
	// Said is what bwrap wrote about it.
	Said string
}

// Error implements error.
func (e *BwrapError) Error() string {
	return "bwrap could not make the tent: " + e.Said
}

// EndedEarlyError means that the tent was made, and ended before the program was started.
type EndedEarlyError struct {
	// Said is what bwrap wrote, or how it ended when it wrote nothing.
	Said string
}

// Error implements error.
func (e *EndedEarlyError) Error() string {
	return "the tent ended before the program was started: " + e.Said
}

// NotFoundError means that no folder of PATH in the tent has the program.
type NotFoundError struct {
	Name string
}

// Error implements error.
func (e *NotFoundError) Error() string {
	return "the tent has no program " + e.Name
}

// NotStartedError means that the kernel in the tent refused to start the program.
type NotStartedError struct {
	Name string
	Err  error
}

// Error implements error.
func (e *NotStartedError) Error() string {
	return fmt.Sprintf("%s cannot be started in the tent: %v", e.Name, e.Err)
}

// Unwrap returns the error from the kernel.
func (e *NotStartedError) Unwrap() error {
	return e.Err
}

// Run makes a tent, runs the program in it, and returns the program's exit code.
// For a program that a signal ended, the code is 128 and the number of the signal.
// An error always means that the program was never started.
// All output is written when it returns, and the outer terminal has the settings it had.
// Meanwhile this process stops when the program does.
func Run(input Input) (code int, err error) {
	// The kernel ends bwrap with the thread that started it, not with the process.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		code, err = makeAndRun(input)
		if !errors.Is(err, errSocketGone) {
			return code, err
		}
	}
}

// makeAndRun makes one try at the tent, runs the program in it, and returns the program's exit code.
// The calling goroutine must be locked to its thread.
func makeAndRun(input Input) (code int, err error) {
	made, err := begin(input)
	if err != nil {
		return 0, err
	}
	defer made.end()
	defer made.killWhen(input.Ended)()
	stopEarlyEnd := made.endOnSignal(input)
	defer func() {
		// The error is only what the signal led to.
		if signalErr := stopEarlyEnd(); signalErr != nil {
			err = signalErr
		}
	}()
	firstProcess, err := made.waitUntilReady()
	if err != nil {
		return 0, err
	}
	// The first process cannot have ended while the program in it waits for the start message,
	// so its number is still its own.
	waitForTent, err := watchProcess(firstProcess)
	if err != nil {
		return 0, err
	}
	asker, err := holdAsker(firstProcess)
	if err != nil {
		return 0, err
	}
	defer asker.release()
	if input.Made != nil {
		if err := input.Made(firstProcess); err != nil {
			return 0, err
		}
	}
	if err := stopEarlyEnd(); err != nil {
		return 0, err
	}
	if err := made.startProgram(input); err != nil {
		return 0, err
	}
	defer asker.askWhen(input.Asked)()
	return made.finish(input, waitForTent), nil
}

// Try makes the tent and ends it again, without starting a program.
func Try(input Input) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		if err := makeOnly(input); !errors.Is(err, errSocketGone) {
			return err
		}
	}
}

// makeOnly makes one try at the tent, and ends it again.
// The calling goroutine must be locked to its thread.
func makeOnly(input Input) error {
	made, err := begin(input)
	if err != nil {
		return err
	}
	defer made.end()
	_, err = made.waitUntilReady()
	return err
}

// tent is a tent that is being made, or that is live.
type tent struct {
	bwrap   *exec.Cmd
	streams *terminal.Streams
	// socket leads to the first program in the tent.
	socket *os.File
	// info is where bwrap writes the number of the first process.
	info   *os.File
	checks *checks
	// openFiles is the soft limit on open files that tenter itself was started with.
	openFiles uint64
}

// begin starts bwrap and gives it what it needs to make the tent.
func begin(input Input) (made *tent, err error) {
	if len(input.Filter) == 0 {
		return nil, errors.New("tenter makes no tent without a system call filter")
	}
	planned, checked, err := planArguments(input)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			checked.release()
		}
	}()
	if err := checkOpenFiles(planned); err != nil {
		return nil, err
	}
	ends, err := openEnds(input.Outer)
	if err != nil {
		return nil, err
	}
	defer ends.closeTheirs()
	given := &files{}
	defer given.close()
	given.add(ends.theirSocket)
	// A nil file leaves its number closed in bwrap.
	given.list = append(given.list, make([]*os.File, leftFree)...)
	text, err := given.open(append(withFile("--info-fd", ends.theirInfo), planned...))
	if err != nil {
		ends.closeOurs()
		return nil, err
	}

	made = &tent{streams: ends.streams, socket: ends.socket, info: ends.info, checks: checked}
	made.bwrap = exec.Command(input.Bwrap, "--args", given.add(ends.theirArguments), "--", ownFile, inside.Argument)
	made.bwrap.Dir = "/"
	made.bwrap.Env = []string{}
	made.bwrap.Stdin = ends.streams.TheirInput
	made.bwrap.Stdout = ends.streams.TheirOutput
	made.bwrap.Stderr = ends.streams.TheirErrors
	made.bwrap.ExtraFiles = given.list
	made.bwrap.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGKILL}
	if err := made.bwrap.Start(); err != nil {
		ends.closeOurs()
		return nil, err
	}
	ends.closeTheirs()
	defer ends.arguments.Close()
	made.openFiles, err = raiseOpenFiles(made.bwrap.Process.Pid, len(given.list))
	if err != nil {
		made.end()
		return nil, err
	}
	input.Opened()
	if input.FreesMemory {
		// Go keeps much of the memory that it has freed, to use it again.
		// A process that only waits from here on would hold that for nothing.
		debug.FreeOSMemory()
	}
	// bwrap mounts nothing until it has read its arguments.
	_, err = io.WriteString(ends.arguments, strings.Join(text, "\x00")+"\x00")
	ends.arguments.Close()
	if err != nil {
		defer made.end()
		return nil, made.refusal()
	}
	return made, nil
}

// killWhen kills the tent when ended is closed, until the function it returns is called.
func (made *tent) killWhen(ended <-chan struct{}) (stop func()) {
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ended:
			_ = made.bwrap.Process.Kill()
		case <-stopped:
		}
	}()
	return func() { close(stopped) }
}

// finish carries input, output and signals until the tent is gone, and returns the exit code of the program.
func (made *tent) finish(input Input, waitForTent func()) int {
	waitForOutput := made.streams.Carry(input.Input, input.Output, input.Errors)
	defer made.streams.GiveTerminalBack()
	made.streams.TakeTerminal()
	code, isKnown := made.waitUntilEnded(input)
	// What an agent sends as an end counts only when bwrap ends too.
	_ = made.bwrap.Wait()
	if !isKnown {
		code = inside.ExitCode(made.bwrap.ProcessState.Sys().(syscall.WaitStatus))
	}
	// bwrap can end a moment before the tent's first process does, and with that one all others are gone.
	waitForTent()
	made.waitForOutput(input, waitForOutput)
	return code
}

// refusal waits until bwrap has ended by itself, and returns a BwrapError with what it said.
// It returns errSocketGone when a socket to cover is gone, since bwrap finds nothing to cover then.
func (made *tent) refusal() error {
	said, err := made.lastWords()
	if err != nil {
		return err
	}
	if made.checks.hasLostSocket() {
		return errSocketGone
	}
	return &BwrapError{Said: said}
}

// lastWords waits until bwrap has ended by itself, and returns what it said, or how it ended when it said nothing.
func (made *tent) lastWords() (string, error) {
	made.socket.Close()
	_ = made.bwrap.Wait()
	said, err := made.streams.ReadErrors()
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(said)
	if text == "" {
		text = "it ended with " + made.bwrap.ProcessState.String() + ", and gave no reason"
	}
	return text, nil
}

// end stops what is left of the tent, and closes the open files.
func (made *tent) end() {
	made.socket.Close()
	made.info.Close()
	if made.bwrap.ProcessState == nil {
		_ = made.bwrap.Process.Kill()
		_ = made.bwrap.Wait()
	}
	made.streams.Close()
}

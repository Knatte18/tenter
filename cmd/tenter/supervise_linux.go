//go:build linux

// supervise_linux.go is the parent's side of a start.
// It starts the confined child in new user, network and PID namespaces and hands it the checked policy.
// It then forwards signals to the child, follows the child's reports and exits as the child ends.

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

// The descriptors the child inherits from its parent, the first two above standard error.
const (
	// specDescriptor is the read end of the pipe the parent writes the child's spec to.
	specDescriptor = 3
	// statusDescriptor is the write end of the pipe the child reports on.
	statusDescriptor = 4
)

// The reports the child writes on the status pipe, one line each.
const (
	// reportFailed opens the report of a failure before the program starts.
	// The exit status the child chose follows it, and then the line the parent prints.
	reportFailed = "failed"
	// reportStarted reports that the program has started.
	reportStarted = "started"
	// reportStopped reports that the program has stopped.
	reportStopped = "stopped"
)

// forwardedSignals are the signals the parent forwards to the child, which relays each to the program's group.
// SIGCHLD, SIGURG and SIGPIPE are left out: they reach the parent from its own child, Go's runtime and its sockets.
var forwardedSignals = []os.Signal{
	syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2,
	syscall.SIGWINCH, syscall.SIGCONT, syscall.SIGTSTP,
}

// continueInBackgroundSignal stands in for SIGCONT when tenter is continued without the terminal's foreground.
// The child continues the program's group on it without handing the group the foreground.
// It is a real-time signal above those the C library reserves, so no forwarded signal shares it.
const continueInBackgroundSignal = syscall.Signal(40)

// childSpec is what the parent hands the child: all the child needs to restrict itself and start the program.
type childSpec struct {
	// Rules are the Landlock rules the grants give.
	Rules []tenter.Rule
	// TCPFence is the Landlock TCP layer the network section asks for.
	TCPFence tenter.TCPFence
	// Environment is the program's whole environment, as NAME=value entries.
	Environment []string
	// Program is the path of the program the lookup on PATH found.
	Program string
	// Args is the program's command line, its name included.
	Args []string
	// Foreground reports whether tenter's standard input is a terminal whose foreground group is tenter's.
	// The child cannot see tenter's group from inside its PID namespace.
	Foreground bool
}

// childExit is how the child ended: its state, or the error the wait for it answered.
type childExit struct {
	state *os.ProcessState
	err   error
}

// startConfined starts program, with the command line command, under policy and the rules of its grants.
// It answers the exit status tenter takes, with the error to print when the start failed.
func startConfined(policy tenter.Policy, rules []tenter.Rule, program string, command []string, steps confinement) (int, error) {
	return superviseChild(childSpec{
		Rules:       rules,
		TCPFence:    policy.Network.TCPFence(),
		Environment: tenter.KeptEnvironment(os.Environ(), policy.Env.Keep),
		Program:     program,
		Args:        command,
		Foreground:  holdsTerminalForeground(),
	}, steps)
}

// superviseChild starts tenter's own binary again as the confined child, through steps' start, and hands it spec.
// Once the program has started, it forwards each forwarded signal to the child until the child exits.
// A start the kernel or a security module refuses answers exitRefused, naming the settings that cause it.
// A failure the child reports answers the status the child chose, with the child's line.
// Otherwise it answers the child's exit status, or 128 plus the number of the signal that ended the child.
func superviseChild(spec childSpec, steps confinement) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return exitRefused, fmt.Errorf("tenter: find tenter's own binary: %w", err)
	}
	specReader, specWriter, err := os.Pipe()
	if err != nil {
		return exitRefused, fmt.Errorf("tenter: make the pipe to the confined child: %w", err)
	}
	statusReader, statusWriter, err := os.Pipe()
	if err != nil {
		specReader.Close()
		specWriter.Close()
		return exitRefused, fmt.Errorf("tenter: make the pipe from the confined child: %w", err)
	}
	child := exec.Command(self, childRole)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	child.ExtraFiles = []*os.File{specReader, statusWriter}
	child.SysProcAttr = namespaceAttributes()

	signals := make(chan os.Signal, len(forwardedSignals))
	signal.Notify(signals, forwardedSignals...)
	defer signal.Stop(signals)
	started := make(chan error)
	exited := make(chan childExit, 1)
	go startAndWait(child, steps.startChild, started, exited)
	err = <-started
	specReader.Close()
	statusWriter.Close()
	if err != nil {
		specWriter.Close()
		statusReader.Close()
		return exitRefused, namespaceRefusal("start the confined child in new user, network and PID namespaces", err)
	}
	if spec.Foreground {
		// The program's group holds the terminal's foreground from its start.
		// tenter, in a background group then, takes the foreground back and writes its line without being stopped.
		signal.Ignore(syscall.SIGTTOU)
	}
	// A child that ends before it reads the spec reports its own end, so a failed write needs no report of its own.
	_ = json.NewEncoder(specWriter).Encode(spec)
	specWriter.Close()
	return relayUntilChildExits(child.Process, spec.Foreground, readReports(statusReader), signals, exited)
}

// startAndWait starts child with start and sends the start's error on started.
// Once the child has started, it waits for the child and sends how it ended on exited.
// The kernel sends the child's death signal when the thread that started the child exits.
// The goroutine therefore keeps that thread locked to itself, and alive, until the child has exited.
func startAndWait(child *exec.Cmd, start func(*exec.Cmd) error, started chan<- error, exited chan<- childExit) {
	runtime.LockOSThread()
	if err := start(child); err != nil {
		started <- err
		return
	}
	started <- nil
	err := child.Wait()
	exited <- childExit{state: child.ProcessState, err: err}
}

// relayUntilChildExits forwards each signal on signals to child and acts on each report on reports.
// It holds the signals that arrive before the program starts, and forwards them once it has.
// It returns once the child has exited and its reports have ended.
// When foreground holds, a SIGCONT of the stopped program gives it the foreground only when tenter holds it.
// Any other SIGCONT leaves the foreground where it was.
// A SIGCONT that leaves the program without the foreground reaches the child as continueInBackgroundSignal.
// A stop report, when foreground holds, stops tenter with the program.
// It first takes the terminal's foreground back when the program was last continued with it.
// A failure report makes its status and line the answer.
// Otherwise it answers the child's exit status, or 128 plus the number of the signal that ended the child.
func relayUntilChildExits(
	child *os.Process, foreground bool, reports <-chan string, signals <-chan os.Signal, exited <-chan childExit,
) (int, error) {
	var failureStatus int
	var failure error
	var ended *childExit
	// The program's group takes the foreground at its start when tenter holds it.
	programInForeground := foreground
	programStarted := false
	programStopped := false
	var held []os.Signal
	forward := func(received os.Signal) {
		if foreground && received == syscall.SIGCONT {
			// While the program runs in the foreground, tenter's group is a background group.
			// Only a continue of the stopped program, which tenter stopped with, tells where the shell put it.
			if programStopped {
				programInForeground = holdsTerminalForeground()
				programStopped = false
			}
			if !programInForeground {
				received = continueInBackgroundSignal
			}
		}
		// A child that has exited takes no signal, and its exit ends the loop.
		_ = child.Signal(received)
	}
	for reports != nil || ended == nil {
		select {
		case received := <-signals:
			// The child relays signals only once the program has started.
			if !programStarted {
				held = append(held, received)
				continue
			}
			forward(received)
		case report, open := <-reports:
			if !open {
				reports = nil
				continue
			}
			kind, rest, _ := strings.Cut(report, " ")
			switch kind {
			case reportFailed:
				failureStatus, failure = parseFailureReport(rest)
			case reportStarted:
				programStarted = true
				for _, received := range held {
					forward(received)
				}
				held = nil
			case reportStopped:
				programStopped = true
				if foreground {
					stopWithProgram(programInForeground)
				}
			}
		case exit := <-exited:
			ended = &exit
		}
	}
	if programInForeground {
		takeTerminalForeground()
	}
	if failure != nil {
		return failureStatus, failure
	}
	return childExitStatus(*ended)
}

// parseFailureReport answers the exit status and the line that text, the rest of a failure report, carries.
// The child writes every report itself, so text without an exit status is a defect of tenter's own.
func parseFailureReport(text string) (int, error) {
	statusText, line, _ := strings.Cut(text, " ")
	status, err := strconv.Atoi(statusText)
	if err != nil {
		panic(fmt.Sprintf("tenter: the confined child reported the failure %q, which holds no exit status", text))
	}
	return status, errors.New(line)
}

// childExitStatus answers the exit status exit stands for: the child's own, or 128 plus the number of its signal.
func childExitStatus(exit childExit) (int, error) {
	if exit.state == nil {
		return exitRefused, fmt.Errorf("tenter: wait for the confined child: %w", exit.err)
	}
	wait := exit.state.Sys().(syscall.WaitStatus)
	if wait.Signaled() {
		return exitSignalBase + int(wait.Signal()), nil
	}
	return wait.ExitStatus(), nil
}

// readReports answers a channel carrying each line the child writes on the status pipe pipe.
// The channel closes, and pipe with it, once every process holding the pipe's write end has closed it.
func readReports(pipe *os.File) <-chan string {
	reports := make(chan string)
	go func() {
		defer close(reports)
		defer pipe.Close()
		scanner := bufio.NewScanner(pipe)
		for scanner.Scan() {
			reports <- scanner.Text()
		}
	}()
	return reports
}

// holdsTerminalForeground reports whether tenter's standard input is a terminal whose foreground group is tenter's.
func holdsTerminalForeground() bool {
	group, err := unix.IoctlGetInt(unix.Stdin, unix.TIOCGPGRP)
	return err == nil && group == unix.Getpgrp()
}

// takeTerminalForeground makes tenter's process group the foreground group of the terminal on standard input.
// A refusal leaves the foreground where it is, for the caller's shell to set when it next takes the terminal.
func takeTerminalForeground() {
	_ = unix.IoctlSetPointerInt(unix.Stdin, unix.TIOCSPGRP, unix.Getpgrp())
}

// stopWithProgram stops tenter with the stopped program.
// When programInForeground holds, it first takes the terminal's foreground back from the program's group.
// The caller's shell sees tenter stop as it would see the program stop, and continues tenter to continue the program.
func stopWithProgram(programInForeground bool) {
	if programInForeground {
		takeTerminalForeground()
	}
	// A process may always stop itself.
	_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
}

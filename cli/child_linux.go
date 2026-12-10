//go:build linux

// child_linux.go is the confined child: tenter started again by its parent in new namespaces.
// Its user, mount, network and PID namespaces are its own.
// In its first role it brings lo up and makes the read-only mounts and pins.
// It then clears its capabilities and runs its own binary again.
// Under network.access proxy it first passes the proxy's listener to its parent.
// In that second role it holds no capability on any thread, restricts itself and starts the program.
// It then stays as the PID namespace's init until the program ends.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// runChild runs the confined child's first role: it sets up the namespaces and runs tenter's own binary again.
// With args naming the proxy's port, it listens on that port on lo and passes the listener to its parent.
// It reads the pins and read-only paths from its parent and mounts them before it clears its capabilities.
// The new image takes the restricting role and keeps the pid, so the child stays the namespace's init.
// It inherits the spec and status pipes and starts with no capability on any thread.
// A failure goes on the status pipe for the parent to print, and runChild answers its status.
func runChild(args []string, at mountPoint) int {
	// The exec runs from this thread, the one whose capabilities decide those of the new image.
	runtime.LockOSThread()
	status := os.NewFile(statusDescriptor, "status pipe")
	if err := bringUpLoopback(); err != nil {
		return reportFailure(at, status, exitRefused, namespaceRefusal("bring up lo in the program's network namespace", err))
	}
	names, err := interfaceNames()
	if err != nil {
		return reportFailure(at, status, exitRefused,
			fmt.Errorf("tenter: list the interfaces of the program's network namespace: %w", err))
	}
	if err := checkOnlyLoopback(names); err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	if len(args) > 0 {
		if err := passProxyListener(args[0]); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
	}
	plan, err := readMountPlan()
	if err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	if err := makeMounts(plan); err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	if err := clearCapabilitiesForExec(); err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	// /proc/self/exe runs the image this process runs, even when its file has been replaced since the start.
	err = syscall.Exec("/proc/self/exe", at.roleCommand(childRestrictRole), os.Environ())
	return reportFailure(at, status, exitRefused,
		fmt.Errorf("tenter: run tenter's own binary again without capabilities: %w", err))
}

// runRestrictedChild runs the confined child's second role, restricting itself through steps' restriction.
// It answers the program's exit status, or 128 plus the number of the signal that ended it.
// A failure before the program starts goes on the status pipe for the parent to print, with the status it answers.
func runRestrictedChild(steps confinement, at mountPoint) int {
	status := os.NewFile(statusDescriptor, "status pipe")
	if _, err := unix.FcntlInt(statusDescriptor, unix.F_SETFD, unix.FD_CLOEXEC); err != nil {
		return reportFailure(at, status, exitRefused, fmt.Errorf("tenter: mark the status pipe close-on-exec: %w", err))
	}
	// The child holds the caller's whole environment;
	// an undumpable process refuses the program its /proc environ and mem files and ptrace.
	// The program's own exec makes it dumpable again.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return reportFailure(at, status, exitRefused,
			fmt.Errorf("tenter: make the confined child unreadable to the program: %w", err))
	}
	spec, err := readChildSpec()
	if err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	if err := steps.restrict(spec.Rules, spec.TCPFence, spec.TCPConnectPorts...); err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	return runProgramAsInit(spec, status, at)
}

// readChildSpec reads the spec the parent writes on the spec pipe, and closes the pipe.
func readChildSpec() (childSpec, error) {
	pipe := os.NewFile(specDescriptor, "spec pipe")
	defer pipe.Close()
	var spec childSpec
	if err := json.NewDecoder(pipe).Decode(&spec); err != nil {
		return childSpec{}, fmt.Errorf("tenter: read the policy from tenter's parent: %w", err)
	}
	return spec, nil
}

// reportFailure writes err with exitStatus as a failure report on status, and answers exitStatus.
// The parent prints the report's line.
// When the pipe takes no write, as for a child that no parent started, it prints err at the mount point itself.
func reportFailure(at mountPoint, status io.Writer, exitStatus int, err error) int {
	if _, writeErr := fmt.Fprintf(status, "%s %d %s\n", reportFailed, exitStatus, oneLine(err)); writeErr != nil {
		return fail(at, exitStatus, err)
	}
	return exitStatus
}

// runProgramAsInit starts the program in a process group of its own and stays as the namespace's init until it ends.
// It reaps every process of the namespace and relays each forwarded signal to the program's group.
// It reports the program's start and each of its stops on status.
// With spec's terminal foreground, the program's group takes the foreground at its start and again at each SIGCONT;
// continueInBackgroundSignal continues the group without handing it the foreground.
// It answers the program's exit status, or 128 plus the number of the signal that ended it.
func runProgramAsInit(spec childSpec, status io.Writer, at mountPoint) int {
	signals := make(chan os.Signal, len(forwardedSignals)+2)
	signal.Notify(signals, append([]os.Signal{syscall.SIGCHLD, continueInBackgroundSignal}, forwardedSignals...)...)
	program, err := syscall.ForkExec(spec.Program, spec.Args, &syscall.ProcAttr{
		Env:   spec.Environment,
		Files: []uintptr{uintptr(unix.Stdin), uintptr(unix.Stdout), uintptr(unix.Stderr)},
		Sys:   &syscall.SysProcAttr{Setpgid: true, Foreground: spec.Foreground, Ctty: unix.Stdin},
	})
	if err != nil {
		return reportFailure(at, status, programFailureStatus(err), fmt.Errorf("tenter: exec %s: %w", spec.Program, err))
	}
	// A parent that has died takes no report, and its death ends the child.
	_, _ = fmt.Fprintln(status, reportStarted)
	if spec.Foreground {
		// The child gives the foreground back to the program's group from its own background group.
		signal.Ignore(syscall.SIGTTOU)
	}
	for {
		received := (<-signals).(syscall.Signal)
		// A relay to a group that has ended fails, and the SIGCHLD of the program's end follows.
		switch {
		case received == syscall.SIGCHLD:
			if exitStatus, ended := reapChildren(program, status); ended {
				return exitStatus
			}
		case received == continueInBackgroundSignal:
			_ = syscall.Kill(-program, syscall.SIGCONT)
		case received == syscall.SIGCONT && spec.Foreground:
			_ = unix.IoctlSetPointerInt(unix.Stdin, unix.TIOCSPGRP, program)
			_ = syscall.Kill(-program, received)
		default:
			_ = syscall.Kill(-program, received)
		}
	}
}

// reapChildren reaps every process of the namespace that has ended, and reports a stop of program on status.
// Once program has ended, it answers program's exit status, or 128 plus the number of its signal, and true.
func reapChildren(program int, status io.Writer) (int, bool) {
	for {
		var wait syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &wait, syscall.WNOHANG|syscall.WUNTRACED, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		// No process is left, or none has changed state.
		if err != nil || pid <= 0 {
			return 0, false
		}
		if pid != program {
			continue
		}
		switch {
		case wait.Stopped():
			_, _ = fmt.Fprintln(status, reportStopped)
		case wait.Signaled():
			return exitSignalBase + int(wait.Signal()), true
		default:
			return wait.ExitStatus(), true
		}
	}
}

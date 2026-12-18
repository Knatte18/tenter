//go:build linux

// child_linux.go is the confined child: tenter started again by its parent.
// Its user, mount, network and PID namespaces are its own, unless the start goes on without the namespaces layer.
// In its first role it brings lo up and makes every mount read-only but the clones of the grants that change files.
// It then mounts a private /proc and makes the read-only mounts and pins.
// It refuses the start when a directory the parent watches is no longer the one the watch holds.
// It refuses it too when a path a type: file entry skipped is a regular file by then.
// It then mounts each private place as an empty tmpfs and binds into it what the policy names beneath it.
// Where a grant reaches /dev/pts it then mounts a private devpts instance there and at /dev/ptmx.
// It does none of them without namespaces.
// It then clears its capabilities and runs its own binary again.
// Under network.access proxy it first passes the proxy's listener to its parent.
// In that second role it holds no capability on any thread, restricts itself and starts the program.
// It then stays as the program's parent, the PID namespace's init in a namespace of its own, until the program ends.
// Without the namespaces layer it kills the program's group with SIGKILL on endStartSignal, which ends the start.
// The file also holds the confinement probe's role.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/landlock"
)

// runConfinementProbe runs the confinement probe's role: it makes the call a restriction's filter kills.
// A process under that filter never returns from the call.
// Without it the kernel answers EINVAL, and the role writes the probe's line.
// Any other answer is printed at the mount point and answers exitRefused.
func runConfinementProbe(at mountPoint) int {
	// The kill then dumps no core.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: the confinement probe could not make itself undumpable: %w", err))
	}
	if err := unix.Prctl(landlock.ProbeOption, 0, 0, 0, 0); !errors.Is(err, unix.EINVAL) {
		return fail(at, exitRefused, fmt.Errorf("tenter: the confinement probe's call answered %v", err))
	}
	fmt.Println(approval.ConfinementProbeLine)
	return 0
}

// runChild runs the confined child's first role: it sets up the namespaces and runs tenter's own binary again.
// With args naming the proxy's port, it listens on that port on 127.0.0.1 and passes the listener to its parent.
// It reads the mount plan from its parent before it clears its capabilities.
// It makes every mount read-only but the plan's clones and mounts the plan's private /proc.
// It then makes its pins and read-only mounts and clones the trees the plan's private places bind.
// It checks the plan's watched directories and paths skipped by type, then mounts each private place with its binds.
// With the plan's private devpts it then mounts a new devpts instance on /dev/pts and binds its ptmx over /dev/ptmx.
// A plan without namespaces has it leave lo, the interfaces and the mounts alone.
// The new image takes the restricting role and keeps the pid,
// so a child in a PID namespace of its own stays the namespace's init.
// It inherits the spec and status pipes and starts with no capability on any thread.
// A failure goes on the status pipe for the parent to print, and runChild answers its status.
func runChild(args []string, at mountPoint) int {
	// The exec runs from this thread, the one whose capabilities decide those of the new image.
	runtime.LockOSThread()
	status := os.NewFile(statusDescriptor, "status pipe")
	plan, err := readMountPlan()
	if err != nil {
		return reportFailure(at, status, exitRefused, err)
	}
	namespaces := !plan.WithoutNamespaces
	if namespaces {
		if err := bringUpLoopback(); err != nil {
			return reportFailure(at, status, exitRefused,
				namespaceRefusal("bring up lo in the program's network namespace", err, networkNamespace))
		}
		names, err := interfaceNames()
		if err != nil {
			return reportFailure(at, status, exitRefused,
				fmt.Errorf("tenter: list the interfaces of the program's network namespace: %w", err))
		}
		if err := checkOnlyLoopback(names); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
	}
	if len(args) > 0 {
		if err := passProxyListener(args[0], namespaces); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
	}
	if namespaces {
		if err := makeRootReadOnlyAroundClones(plan.Clones, plan.Listed); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
		// The private /proc follows the read-only root, so it stays writable as a new mount.
		if plan.PrivateProc {
			if err := mountPrivateProc(); err != nil {
				return reportFailure(at, status, exitRefused, err)
			}
		}
		if err := makeMounts(plan); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
		// The binds are cloned before the check, so a directory replaced while they were taken is seen too.
		clones, err := clonePrivateBinds(plan.Private)
		if err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
		// The check follows the mounts, so a directory replaced while they were made is seen too.
		if err := checkWatchedDirectories(plan); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
		if err := checkPathsSkippedByType(plan); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
		if err := mountPrivatePlaces(plan.Private, clones); err != nil {
			return reportFailure(at, status, exitRefused, err)
		}
		// The devpts mounts follow every other, so no bind of an ancestor such as /dev covers them.
		if plan.PrivateDevpts {
			if err := mountPrivateDevpts(); err != nil {
				return reportFailure(at, status, exitRefused, err)
			}
		}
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
	if spec.WithoutLandlock {
		err = steps.restrictWithoutLandlock(spec.Filter)
	} else {
		err = steps.restrict(spec.Rules, spec.TCPFence, spec.Filter, spec.TCPConnectPorts...)
	}
	if err != nil {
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

// endingSignals are the forwarded signals that ask the program to end.
var endingSignals = []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM}

// runProgramAsInit starts the program in a process group of its own and stays as its parent until it ends.
// As the init of a PID namespace it reaps every process of the namespace, and otherwise its own children alone.
// It relays each forwarded signal to the program's group.
// Once spec's termination grace has passed after the first of endingSignals, it kills that group with SIGKILL.
// It keeps no grace while its parent, which times it for spec, lives.
// Once that parent has died it times the grace itself.
// With spec without namespaces, it kills what is left of that group once the program has ended.
// On endStartSignal it kills that group with SIGKILL at once.
// It reports the program's start and each of its stops on status.
// With spec's terminal foreground, the program's group takes the foreground at its start and again at each SIGCONT;
// continueInBackgroundSignal continues the group without handing it the foreground.
// It answers the program's exit status, or 128 plus the number of the signal that ended it.
func runProgramAsInit(spec childSpec, status io.Writer, at mountPoint) int {
	// The kernel reparents the child before it delivers the death signal of its parent, so a changed parent says it died.
	// A death signal before the handlers below ends the child, so no later death goes unseen.
	parent := os.Getppid()
	signals := make(chan os.Signal, len(forwardedSignals)+3)
	signal.Notify(signals,
		append([]os.Signal{syscall.SIGCHLD, continueInBackgroundSignal, endStartSignal}, forwardedSignals...)...)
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
	// graceEnded fires once the termination grace after the first ending signal has passed; nil before that signal.
	var graceEnded <-chan time.Time
	for {
		var received syscall.Signal
		select {
		case <-graceEnded:
			// The SIGCHLD of the program's end follows.
			_ = syscall.Kill(-program, syscall.SIGKILL)
			continue
		case next := <-signals:
			received = next.(syscall.Signal)
		}
		timesGrace := !spec.ParentTimesGrace || os.Getppid() != parent
		if graceEnded == nil && timesGrace && slices.Contains(endingSignals, received) {
			graceEnded = time.After(spec.TerminationGrace)
		}
		// A relay to a group that has ended fails, and the SIGCHLD of the program's end follows.
		switch {
		case received == syscall.SIGCHLD:
			if exitStatus, ended := reapChildren(program, status); ended {
				// The end of a PID namespace kills what the program left running; without one the group is what is reachable.
				if spec.WithoutNamespaces {
					_ = syscall.Kill(-program, syscall.SIGKILL)
				}
				return exitStatus
			}
		case received == endStartSignal:
			_ = syscall.Kill(-program, syscall.SIGKILL)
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

// reapChildren reaps every child of the calling process that has ended, and reports a stop of program on status.
// The children of a PID namespace's init include every orphaned process of the namespace.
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

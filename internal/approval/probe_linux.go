// probe_linux.go starts the probe children and reads their ends.

package approval

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// NamespaceAttributes answers the attributes that start a child in new namespaces.
// Its user, mount, network and PID namespaces are its own.
// The child maps its own user and group to themselves.
// It holds CAP_NET_ADMIN as an ambient capability, to bring lo up, and CAP_SYS_ADMIN, to mount in its mount namespace.
// It dies with SIGKILL when the thread that started it exits, and runs in a process group of its own.
func NamespaceAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWNET | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN},
		Pdeathsig:   syscall.SIGKILL,
		Setpgid:     true,
	}
}

// runProbe runs the running binary again as the probe role, reached through commandPath, with attributes.
// It answers how the child ended with its standard output and error, or the error of a child that could not start.
func runProbe(
	commandPath []string, role string, attributes *syscall.SysProcAttr,
) (*os.ProcessState, string, string, error) {
	// Pdeathsig follows the thread that starts the child.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	child := exec.Command("/proc/self/exe")
	child.Args = append(append([]string{os.Args[0]}, commandPath...), role)
	child.SysProcAttr = attributes
	// A probe may re-enter its working directory, and the caller's may be deleted or unsearchable.
	child.Dir = "/"
	// A nil Stdin opens /dev/null, which a restriction need not grant.
	child.Stdin = strings.NewReader("")
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	if err := child.Run(); child.ProcessState == nil {
		return nil, "", "", err
	}
	return child.ProcessState, stdout.String(), stderr.String(), nil
}

// probeOutcome words how a probe child ended, with what it wrote on standard error.
func probeOutcome(state *os.ProcessState, stderr string) string {
	if written := strings.TrimSpace(stderr); written != "" {
		return state.String() + ": " + written
	}
	return state.String()
}

// ProbeNamespaces tries the namespaces of a start in a probe child reached through commandPath:
// new user, mount, network and PID namespaces, lo brought up and a read-only mount.
// It then tries a private /proc: a new proc instance of the probe's PID namespace mounted over /proc.
// It answers two errors, nil for what the child made:
// namespaces names how the namespaces failed, and proc why no private /proc was mounted.
// proc is not nil whenever namespaces is not.
func ProbeNamespaces(commandPath []string) (namespaces, proc error) {
	state, stdout, stderr, err := runProbe(commandPath, NamespacesProbeRole, NamespaceAttributes())
	if err != nil {
		return fmt.Errorf("tenter: start the namespaces probe: %w", err), errNoMountNamespace
	}
	return readNamespacesProbe(state, stdout, stderr)
}

// readNamespacesProbe reads how the namespaces probe child ended and what it wrote.
// It answers two errors, nil for what the child made:
// namespaces names how the namespaces failed, and proc why no private /proc was mounted.
func readNamespacesProbe(state *os.ProcessState, stdout, stderr string) (namespaces, proc error) {
	made := NamespacesProbeLine + "\n"
	switch {
	case state.Success() && stdout == made+ProcProbeLine+"\n":
		return nil, nil
	case state.Success() && stdout == made:
		// The probe writes the refused mount's line alone on standard error.
		if reason := strings.TrimSpace(stderr); reason != "" {
			return nil, errors.New(reason)
		}
		return nil, errors.New("tenter: the namespaces probe mounted no private /proc and wrote no reason")
	}
	return fmt.Errorf("tenter: the namespaces probe failed with %s", probeOutcome(state, stderr)), errNoMountNamespace
}

// Confined reports whether the calling process runs under a tenter restriction.
// It learns this from a probe child reached through commandPath.
// An error means the probe told neither, and is never to be read as unconfined.
func Confined(commandPath []string) (bool, error) {
	state, stdout, stderr, err := runProbe(commandPath, ConfinementProbeRole, &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL})
	if err != nil {
		return false, fmt.Errorf("tenter: start the confinement probe: %w", err)
	}
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok {
		return false, errors.New("tenter: read how the confinement probe ended")
	}
	if status.Signaled() && status.Signal() == syscall.SIGSYS {
		return true, nil
	}
	if state.Success() && stdout == ConfinementProbeLine+"\n" {
		return false, nil
	}
	return false, fmt.Errorf("tenter: the confinement probe failed with %s", probeOutcome(state, stderr))
}

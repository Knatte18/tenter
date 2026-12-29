// become.go makes a process in Go a helper of the camp daemon that started it, and holds what such a process needs:
// how it listens on a socket, and how it tells about a panic.

package program

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/login"
)

// The numbers of the open files that a helper is started with.
const (
	// daemonNumber is the helper's socket to the daemon.
	daemonNumber = 3
	// lockNumber is the lock of the daemon, which the helper holds by leaving the file open.
	lockNumber = 4
)

// BecomeHelper makes this process a helper of the camp daemon that started it, and returns the socket to that daemon.
// The process gives no core dumps, has as many open files as the machine allows, and writes no more errors.
// It ends only by itself or when it is killed, so it must end when the daemon closes the socket.
func BecomeHelper() (net.Conn, error) {
	if err := login.TurnOffCoreDumps(); err != nil {
		return nil, fmt.Errorf("turn off core dumps: %w", err)
	}
	starter, err := unix.GetsockoptUcred(daemonNumber, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return nil, fmt.Errorf("the socket to the camp daemon was not handed over: %w", err)
	}
	// Who made the socket is no longer the parent once it is gone.
	if int(starter.Pid) != os.Getppid() {
		return nil, errors.New("the camp daemon is gone")
	}
	syscall.CloseOnExec(daemonNumber)
	syscall.CloseOnExec(lockNumber)
	if err := raiseOpenFiles(); err != nil {
		return nil, fmt.Errorf("raise the limit on open files: %w", err)
	}
	handed := os.NewFile(daemonNumber, "daemon")
	defer handed.Close()
	socket, err := net.FileConn(handed)
	if err != nil {
		return nil, err
	}
	// The end of a session sends this signal to the daemon too, which then closes the socket.
	signal.Ignore(syscall.SIGTERM)
	if err := closeErrors(); err != nil {
		socket.Close()
		return nil, err
	}
	return socket, nil
}

// raiseOpenFiles raises the soft limit on open files of this process to the hard one.
func raiseOpenFiles() error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	limit.Cur = limit.Max
	return syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)
}

// closeErrors has what this process writes to its errors from now on go nowhere.
func closeErrors() error {
	nowhere, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer nowhere.Close()
	// The runtime writes the value of a panic that nothing recovers there, and the value could hold a secret.
	return unix.Dup2(int(nowhere.Fd()), int(os.Stderr.Fd()))
}

// ListenAt listens on a socket at path, in the place of one that an earlier process left there.
// Closing the listener leaves the socket on the disk.
func ListenAt(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Another process can have taken the path over by the time this one closes its socket.
	listener.SetUnlinkOnClose(false)
	return listener, nil
}

// DescribePanic returns where a panic with the value caught came from. It must be called while the panic is handled.
// It leaves out a value that is not the runtime's own, since that could hold a secret.
func DescribePanic(caught any) string {
	about := fmt.Sprintf("a value of type %T", caught)
	if err, isRuntime := caught.(runtime.Error); isRuntime {
		about = err.Error()
	}
	return fmt.Sprintf("%s\n%s", about, debug.Stack())
}

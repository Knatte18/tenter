//go:build linux

// unixlistener_linux.go binds the proxy's unix listener under its lock, replacing a socket file a killed start left.

package proxy

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// ListenUnix listens on a pathname unix socket at path whose file has mode 0700, so only the caller's uid may connect.
// From its probe of path to its listen it holds an exclusive flock on the lock file beside path.
// It creates the lock file with mode 0600.
// It removes a socket file at path whose connect is refused, as one a killed start left.
// It refuses a socket at path that accepts a connect, and a file at path that is no socket.
// Closing the listener removes the socket file.
func ListenUnix(path string) (net.Listener, error) {
	lock, err := os.OpenFile(UnixLockPath(path), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the unix socket's lock file: %w", err)
	}
	// Closing the lock file releases its flock.
	defer lock.Close()
	if err := lockExclusive(lock); err != nil {
		return nil, fmt.Errorf("lock the unix socket's lock file %s: %w", lock.Name(), err)
	}
	if err := removeStaleSocket(path); err != nil {
		return nil, err
	}
	// The umask is the process's, and no other file is created while the parent prepares its start.
	previous := unix.Umask(0o077)
	listener, err := net.Listen("unix", path)
	unix.Umask(previous)
	return listener, err
}

// removeStaleSocket removes the socket file at path when its connect is refused, and leaves a missing path as it is.
// It refuses a socket at path that accepts a connect, and a file at path that is no socket.
func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case info.Mode().Type() != fs.ModeSocket:
		return fmt.Errorf("%s is no socket, so the proxy does not replace it", path)
	}
	connection, err := net.Dial("unix", path)
	if err == nil {
		connection.Close()
		return fmt.Errorf("the socket %s accepts connections, so another process serves it", path)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("probe the socket %s: %w", path, err)
	}
	return os.Remove(path)
}

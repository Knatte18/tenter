//go:build linux

// lock_linux.go takes the exclusive flock that guards an update of the daily state file.

package proxy

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockExclusive waits for an exclusive flock on file, which closing file releases.
func lockExclusive(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX)
}

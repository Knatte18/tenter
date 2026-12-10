//go:build linux

// terminal_linux.go empties a terminal's input queue.

package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// discardPendingInput drops what was typed on terminal and not yet read.
func discardPendingInput(terminal *os.File) error {
	return unix.IoctlSetInt(int(terminal.Fd()), unix.TCFLSH, unix.TCIFLUSH)
}

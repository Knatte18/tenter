//go:build !linux

// terminal_other.go refuses to empty a terminal's input queue on a platform other than Linux.

package cli

import (
	"errors"
	"os"
)

// discardPendingInput fails with errors.ErrUnsupported, since tenter reaches the input queue on Linux alone.
func discardPendingInput(*os.File) error {
	return errors.ErrUnsupported
}

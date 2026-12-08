//go:build !linux

// lock_other.go refuses the daily state file's flock everywhere but Linux, where tenter does not start a program.

package proxy

import (
	"errors"
	"os"
)

// lockExclusive refuses with errors.ErrUnsupported.
func lockExclusive(*os.File) error {
	return errors.ErrUnsupported
}

//go:build !linux

// exchange_other.go refuses the store's system calls on platforms without them.

package approval

import (
	"errors"
	"os"
)

func exchange(newPath, oldPath string) error {
	return errors.ErrUnsupported
}

func lockStore(store string) (*os.File, error) {
	return nil, errors.ErrUnsupported
}

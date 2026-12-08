//go:build !linux

// openbeneath_other.go refuses the symlink-free open on a platform without openat2.

package beneath

import (
	"errors"
	"os"
)

// OpenBeneath refuses with errors.ErrUnsupported, since tenter opens a path beneath a root only on Linux.
func OpenBeneath(root, rel string, flags int, mode uint32) (*os.File, error) {
	return nil, errors.ErrUnsupported
}

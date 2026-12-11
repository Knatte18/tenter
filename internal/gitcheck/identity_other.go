//go:build !linux

// identity_other.go stands in for the Linux reads where tenter starts no program, so the package builds there.

package gitcheck

import (
	"errors"
	"io/fs"
	"os"
)

// fileNumbers answers zeros: no start runs here to record.
func fileNumbers(fs.FileInfo) (device, inode uint64, changed int64) {
	return 0, 0, 0
}

// openNoFollow fails with errors.ErrUnsupported.
func openNoFollow(string) (*os.File, error) {
	return nil, errors.ErrUnsupported
}

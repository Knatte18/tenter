//go:build !linux

// identity_other.go stands in for the Linux reads where tenter starts no program, so the package builds there.

package grants

import (
	"io/fs"
	"os"

	"github.com/Knatte18/tenter/internal/landlock"
)

// fileIdentity answers no identity: no rule is applied here to compare one.
func fileIdentity(fs.FileInfo) landlock.FileIdentity {
	return landlock.FileIdentity{}
}

// isRegularFileFollowingNoLink reports whether path names a regular file, following no link at its last element.
func isRegularFileFollowingNoLink(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

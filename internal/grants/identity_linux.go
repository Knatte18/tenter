//go:build linux

// identity_linux.go reads which file a path read from a listing names, by its device and inode.
// It also reads the type at a resolved path without following a symbolic link on the way.

package grants

import (
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/landlock"
)

// fileIdentity answers the identity of the file info describes.
func fileIdentity(info fs.FileInfo) landlock.FileIdentity {
	stat := info.Sys().(*syscall.Stat_t)
	return landlock.FileIdentity{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}
}

// isRegularFileFollowingNoLink reports whether path, a clean absolute path, names a regular file.
// It follows no symbolic link: one anywhere on the way, the last element included, fails with ELOOP.
func isRegularFileFollowingNoLink(path string) (bool, error) {
	how := unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS}
	descriptor, err := unix.Openat2(unix.AT_FDCWD, path, &how)
	if err != nil {
		return false, err
	}
	defer unix.Close(descriptor)
	var stat unix.Stat_t
	if err := unix.Fstat(descriptor, &stat); err != nil {
		return false, err
	}
	return stat.Mode&unix.S_IFMT == unix.S_IFREG, nil
}

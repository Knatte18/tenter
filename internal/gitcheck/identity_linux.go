//go:build linux

// identity_linux.go reads a file's device, inode and change time, and opens a file without following a link.

package gitcheck

import (
	"io/fs"
	"os"
	"syscall"
)

// fileNumbers answers the device, inode and change time in nanoseconds of the file info describes.
func fileNumbers(info fs.FileInfo) (device, inode uint64, changed int64) {
	stat := info.Sys().(*syscall.Stat_t)
	return uint64(stat.Dev), uint64(stat.Ino), stat.Ctim.Nano()
}

// openNoFollow opens path for reading with O_NOFOLLOW and O_NONBLOCK.
// A link at path fails with ELOOP, and a fifo opens without waiting for a writer.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

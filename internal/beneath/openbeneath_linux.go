//go:build linux

// openbeneath_linux.go opens paths under a root without ever following a symbolic link.

package beneath

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// OpenBeneath opens rel under root with flags and mode, and follows no symbolic link on the way.
// It opens a descriptor on root itself, then resolves rel from it with RESOLVE_NO_SYMLINKS and RESOLVE_BENEATH.
// A link anywhere on the path, or a rel that leaves root, fails with the kernel's error, which names root and rel.
func OpenBeneath(root, rel string, flags int, mode uint32) (*os.File, error) {
	rootFD, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("tenter: open the root %s: %w", root, err)
	}
	defer unix.Close(rootFD)
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Mode:    uint64(mode),
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
	}
	fd, err := unix.Openat2(rootFD, rel, &how)
	if err != nil {
		return nil, fmt.Errorf("tenter: open %s beneath %s: %w", rel, root, err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(root, rel)), nil
}

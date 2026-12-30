// Package safepath opens a path that was looked up before, without following a link that came there since.
package safepath

import (
	"io/fs"
	"os"
	"syscall"
	"unsafe"
)

const (
	// openat2Call is the number of the call openat2, which package syscall lacks.
	openat2Call = 437
	// currentFolder is AT_FDCWD.
	currentFolder = -100
	// resolveNoSymlinks is RESOLVE_NO_SYMLINKS.
	resolveNoSymlinks = 0x04
)

// openHow is struct open_how from linux/openat2.h.
type openHow struct {
	flags   uint64
	mode    uint64
	resolve uint64
}

// OpenToRead opens the file at a looked-up path for reading, and never waits for a pipe.
// A link anywhere in the path is syscall.ELOOP, since the path was looked up before the link came there.
func OpenToRead(path string) (*os.File, error) {
	const reading = syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOCTTY | syscall.O_CLOEXEC
	folder := currentFolder
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	how := openHow{flags: reading, resolve: resolveNoSymlinks}
	for {
		opened, _, errno := syscall.Syscall6(openat2Call, uintptr(folder), uintptr(unsafe.Pointer(name)),
			uintptr(unsafe.Pointer(&how)), unsafe.Sizeof(how), 0, 0)
		switch errno {
		case 0:
			return os.NewFile(opened, path), nil
		case syscall.EINTR, syscall.EAGAIN:
			// EAGAIN means that something was renamed meanwhile, so that the kernel could not be sure of the path.
			continue
		}
		return nil, &fs.PathError{Op: "open", Path: path, Err: errno}
	}
}

// open.go opens looked-up paths and makes missing folders, and never goes through a link on the way.

package safepath

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"unsafe"
)

const (
	// openat2Call is the number of the call openat2, which package syscall lacks.
	openat2Call = 437
	// onlyPath is O_PATH: the opened file stands for its path, and nothing can be read through it.
	onlyPath = 0x200000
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

// Open opens the file or folder at a looked-up path, for use as a path and not for reading.
// A link anywhere in the path is syscall.ELOOP, since the path was looked up before the link came there.
func Open(path string) (*os.File, error) {
	folder := currentFolder
	return openFrom(uintptr(folder), path, path, onlyPath)
}

// OpenToRead opens the file at a looked-up path for reading, and never waits for a pipe.
// It is otherwise as Open.
func OpenToRead(path string) (*os.File, error) {
	folder := currentFolder
	return openFrom(uintptr(folder), path, path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY)
}

// OpenIn opens the file or folder at a full path as seen by a process whose top folder is root.
// It is otherwise as Open.
func OpenIn(root *os.File, path string) (*os.File, error) {
	return openFrom(root.Fd(), "."+path, path, onlyPath)
}

// openFrom opens written with flags, and names it path. It starts in folder when written is no full path.
func openFrom(folder uintptr, written, path string, flags uint64) (*os.File, error) {
	name, err := syscall.BytePtrFromString(written)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	how := openHow{flags: flags | syscall.O_CLOEXEC, resolve: resolveNoSymlinks}
	for {
		opened, _, errno := syscall.Syscall6(openat2Call, folder, uintptr(unsafe.Pointer(name)),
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

// MakeFolder makes the folder at a looked-up path, and those around it that are missing.
// A folder that is there stays as it is.
// A link or a file in the place of a folder is syscall.ENOTDIR.
func MakeFolder(path string) error {
	const asFolder = onlyPath | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	folder, err := syscall.Open("/", asFolder, 0)
	if err != nil {
		return &fs.PathError{Op: "make folder", Path: path, Err: err}
	}
	defer func() { syscall.Close(folder) }()
	for _, name := range namesOf(path) {
		next, err := syscall.Openat(folder, name, asFolder, 0)
		if errors.Is(err, syscall.ENOENT) {
			if err := syscall.Mkdirat(folder, name, 0o755); err != nil && !errors.Is(err, syscall.EEXIST) {
				return &fs.PathError{Op: "make folder", Path: path, Err: err}
			}
			next, err = syscall.Openat(folder, name, asFolder, 0)
		}
		if err != nil {
			return &fs.PathError{Op: "make folder", Path: path, Err: err}
		}
		syscall.Close(folder)
		folder = next
	}
	return nil
}

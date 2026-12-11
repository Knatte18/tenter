// registration.go is the registration of a git_check start: the directory it registers in and the file's body.
// The freeze verb finds the starts whose trees it must freeze through these files.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// registrationDirectoryName is the name of the directory under the user's runtime directory that holds the registrations.
const registrationDirectoryName = "tenter"

// registrationWayForward is the way past a registration directory or file that cannot be made.
const registrationWayForward = "way forward: set XDG_RUNTIME_DIR to a directory the user owns with mode 0700, or drop git_check"

// registrationDirectoryForTests, when not empty, replaces the registration directory under the runtime directory.
// Only test code sets it.
var registrationDirectoryForTests string

// registration is the body of a git_check start's registration file.
type registration struct {
	// Trees are the resolved paths of the start's git_check trees.
	Trees []string
	// Writes are the resolved paths of the start's write grants.
	Writes []string
	// Cgroup is the directory of the start's cgroup.
	Cgroup string
	// Socket is the path of the socket the start's watcher serves.
	Socket string
	// TenterPid is the pid of the start's tenter.
	TenterPid int
	// WatcherPid is the pid of the start's watcher, or 0 for a watcher that is no process.
	WatcherPid int
}

// registrationDirectoryPath answers the path of the directory git_check starts register in, and makes nothing.
// It is `tenter` under the user's runtime directory.
// That is $XDG_RUNTIME_DIR when it is an absolute path, else /run/user/<uid>.
func registrationDirectoryPath() string {
	if registrationDirectoryForTests != "" {
		return registrationDirectoryForTests
	}
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(runtime) {
		runtime = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return filepath.Join(runtime, registrationDirectoryName)
}

// registrationDirectory answers the directory git_check starts register in: `tenter` under the user's runtime directory.
// It creates the directory with mode 0700 where it is missing.
// It refuses one that is not a directory owned by the process's user with mode 0700.
func registrationDirectory() (string, error) {
	return registrationDirectoryAt(registrationDirectoryPath())
}

// registrationDirectoryAt answers dir as registrationDirectory answers its directory.
// A directory another start made between the look and the make is taken like one that was there.
func registrationDirectoryAt(dir string) (string, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		err = os.Mkdir(dir, 0o700)
		if err == nil {
			// The mode of a new directory is cut by the umask only, which 0700 survives, so this restates it.
			err = os.Chmod(dir, 0o700)
			if err != nil {
				return "", fmt.Errorf("tenter: make the registration directory %s: %w; %s", dir, err, registrationWayForward)
			}
			return dir, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("tenter: make the registration directory %s: %w; %s", dir, err, registrationWayForward)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return "", fmt.Errorf("tenter: read the registration directory %s: %w; %s", dir, err, registrationWayForward)
	}
	owner, owned := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !owned || int(owner.Uid) != os.Getuid() || info.Mode().Perm() != 0o700 {
		return "", fmt.Errorf("tenter: the registration directory %s is not a directory owned by the user with mode 0700; "+
			"way forward: remove it or set its mode to 0700, or set XDG_RUNTIME_DIR to another directory, or drop git_check", dir)
	}
	return dir, nil
}

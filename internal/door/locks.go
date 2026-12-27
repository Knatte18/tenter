// locks.go removes the lock files that a git which was cut off left behind.

package door

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	lockSuffix = ".lock"
	// reftableFolder is the folder that holds the branches and tags in one of the two forms that git has for them.
	reftableFolder = "reftable"
	// branchPrefix is what the full name of every branch begins with.
	branchPrefix = "refs/heads/"
)

// The patterns of the locks that an add or a commit takes, by the folder that they lie in.
var (
	gitFolderLocks = []string{"index.lock", "HEAD.lock", "next-index-*.lock", "AUTO_MERGE.lock", "CHERRY_PICK_HEAD.lock",
		"REVERT_HEAD.lock"}
	commonFolderLocks = []string{"packed-refs.lock"}
	reftableLocks     = []string{"tables.list.lock", "*.ref.lock"}
)

// removeLocks removes the locks that the command can have made, and that git would have removed.
func (one note) removeLocks() error {
	gitFolder, commonFolder := string(one.GitFolder), string(one.CommonFolder)
	matching := func(patterns []string) func(string) bool {
		return func(name string) bool {
			return slices.ContainsFunc(patterns, func(pattern string) bool { isIt, _ := path.Match(pattern, name); return isIt })
		}
	}
	errs := []error{
		one.removeFrom(gitFolder, matching(gitFolderLocks)),
		one.removeFrom(commonFolder, matching(commonFolderLocks)),
	}
	for _, folder := range slices.Compact([]string{gitFolder, commonFolder}) {
		errs = append(errs, one.removeFrom(filepath.Join(folder, reftableFolder), matching(reftableLocks)))
	}
	if branch, isKnown := checkedOutBranch(gitFolder); isKnown {
		lock := filepath.Join(commonFolder, branch+lockSuffix)
		errs = append(errs, one.removeFrom(filepath.Dir(lock), func(name string) bool { return name == filepath.Base(lock) }))
	}
	return errors.Join(errs...)
}

// checkedOutBranch returns the full name of the branch that HEAD in gitFolder names.
// It reports false for a HEAD that names none, and for a name that could lead out of the folder of branches.
func checkedOutBranch(gitFolder string) (string, bool) {
	content, isOrdinary, err := readOrdinaryFile(filepath.Join(gitFolder, "HEAD"))
	if err != nil || !isOrdinary {
		return "", false
	}
	name, isNamed := strings.CutPrefix(strings.TrimRight(string(content), "\n"), "ref: ")
	return name, isNamed && strings.HasPrefix(name, branchPrefix) && !strings.Contains(name, "..") && !strings.Contains(name, "\x00")
}

// removeFrom removes the files in folder that isLock picks by name and that the command can have made.
// It follows no link on the way to folder, and does nothing when there is no such folder.
func (one note) removeFrom(folder string, isLock func(name string) bool) error {
	opened, err := safepath.OpenToRead(folder)
	for _, isNoFolder := range []error{fs.ErrNotExist, syscall.ENOTDIR, syscall.ELOOP} {
		if errors.Is(err, isNoFolder) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	defer opened.Close()
	if info, err := opened.Stat(); err != nil || !info.IsDir() {
		return err
	}
	names, err := opened.Readdirnames(-1)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		if isLock(name) {
			errs = append(errs, one.removeLock(opened, name))
		}
	}
	return errors.Join(errs...)
}

// removeLock removes the ordinary file name in folder, when it was made while the command ran.
func (one note) removeLock(folder *os.File, name string) error {
	const asked = unix.STATX_TYPE | unix.STATX_MTIME | unix.STATX_BTIME
	var about unix.Statx_t
	err := unix.Statx(int(folder.Fd()), name, unix.AT_SYMLINK_NOFOLLOW, asked, &about)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return &fs.PathError{Op: "look at", Path: filepath.Join(folder.Name(), name), Err: err}
	}
	made := about.Btime
	// Some file systems do not keep when a file was made. Git writes a lock right after it has made it.
	if about.Mask&unix.STATX_BTIME == 0 {
		made = about.Mtime
	}
	at := made.Sec*1e9 + int64(made.Nsec)
	if about.Mode&unix.S_IFMT != unix.S_IFREG || at < one.Began || at > one.Latest {
		return nil
	}
	if err := unix.Unlinkat(int(folder.Fd()), name, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &fs.PathError{Op: "remove", Path: filepath.Join(folder.Name(), name), Err: err}
	}
	return nil
}

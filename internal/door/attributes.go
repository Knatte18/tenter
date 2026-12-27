// attributes.go reads the info/attributes of a repository, and makes it when it is missing.

package door

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	// infoFolder and attributesFile are the names of the folder and the file in a git folder.
	infoFolder     = "info"
	attributesFile = "attributes"
)

// noFilters is the line that turns every filter off, when it stands last.
const noFilters = "\n* -filter\n"

// mostSettings is the most bytes that the guard reads of one file with settings.
const mostSettings = 1 << 20

// takeAttributes returns the content of the info/attributes in the git folder common, with a line that turns filters off.
// A mount needs a file to lie on, so it makes the file and its folder when they are missing.
func takeAttributes(common string) ([]byte, error) {
	path := filepath.Join(common, infoFolder, attributesFile)
	if err := makeAttributes(common); err != nil {
		return nil, fmt.Errorf("the git guard cannot use %s: %w", path, err)
	}
	content, isOrdinary, err := readOrdinaryFile(path)
	if err == nil && !isOrdinary {
		err = errors.New("it must be an ordinary file")
	}
	if err != nil {
		return nil, fmt.Errorf("the git guard cannot use %s: %w", path, err)
	}
	return append(content, noFilters...), nil
}

// makeAttributes makes an empty info/attributes in common when there is none, and follows no link on the way.
func makeAttributes(common string) error {
	const newFile = syscall.O_CREAT | syscall.O_EXCL | syscall.O_WRONLY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	const asFolder = syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	around, err := safepath.Open(common)
	if err != nil {
		return err
	}
	defer around.Close()
	if err := syscall.Mkdirat(int(around.Fd()), infoFolder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	folder, err := syscall.Openat(int(around.Fd()), infoFolder, asFolder, 0)
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return fmt.Errorf("%s must be a folder", filepath.Join(common, infoFolder))
	} else if err != nil {
		return err
	}
	defer syscall.Close(folder)
	file, err := syscall.Openat(folder, attributesFile, newFile, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	} else if err != nil {
		return err
	}
	return syscall.Close(file)
}

// readOrdinaryFile returns the content of the file at a looked-up path.
// It reports false for anything but an ordinary file, and refuses one that is too large.
func readOrdinaryFile(path string) (content []byte, isOrdinary bool, err error) {
	file, err := safepath.OpenToRead(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, false, err
	}
	content, err = io.ReadAll(io.LimitReader(file, mostSettings+1))
	if err == nil && len(content) > mostSettings {
		err = &os.PathError{Op: "read", Path: path, Err: syscall.EFBIG}
	}
	return content, true, err
}

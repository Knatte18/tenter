// last.go keeps a copy of the policy and packs that the last tent was made from.

package camp

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

const (
	lastFolder = "last"
	// newLastFolder holds a copy that is being written.
	newLastFolder = "last.new"
	// oldLastFolder holds the copy before, and counts as the copy while there is no other.
	oldLastFolder = "last.old"
)

// Last returns the files of the copy, by their paths in the _tenter folder, and false when none was made yet.
func (records Records) Last() (map[string][]byte, bool, error) {
	for _, name := range []string{lastFolder, oldLastFolder} {
		files, err := readFiles(filepath.Join(records.Folder, name))
		if err == nil {
			return files, true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, false, fmt.Errorf("the copy of the last policy cannot be read: %w", err)
		}
	}
	return nil, false, nil
}

// ReplaceLast replaces the copy with files, which are named by their paths in the _tenter folder.
// The records must be locked for one writer.
// When this is cut off, the copy is still the old one or already the new one.
func (records Records) ReplaceLast(files map[string][]byte) error {
	last, unfinished, old := filepath.Join(records.Folder, lastFolder),
		filepath.Join(records.Folder, newLastFolder), filepath.Join(records.Folder, oldLastFolder)
	if err := os.RemoveAll(unfinished); err != nil {
		return err
	}
	if err := os.Mkdir(unfinished, 0o700); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		file := filepath.Join(unfinished, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(file, files[name], 0o600); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(last); err == nil {
		if err := os.RemoveAll(old); err != nil {
			return err
		}
		if err := os.Rename(last, old); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(unfinished, last); err != nil {
		return err
	}
	return os.RemoveAll(old)
}

// readFiles returns the content of every file in folder, by its path there.
func readFiles(folder string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(folder, path)
		if err != nil {
			return err
		}
		files[name], err = readPlainFile(path)
		return err
	})
	return files, err
}

// readPlainFile returns the content of an ordinary file.
// It refuses a link, and does not wait for a writer when the file is a pipe.
func readPlainFile(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be an ordinary file: remove it", path)
	}
	return io.ReadAll(file)
}

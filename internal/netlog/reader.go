// reader.go reads the log back.

package netlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// Lines returns each line of the log in folder, oldest first. A folder that is missing has none.
// For a folder, a file or a line that cannot be read, it gives an error in the place of a line, and goes on.
// A link in the place of the folder or of a file is not followed.
func Lines(folder string) iter.Seq2[Line, error] {
	return func(yield func(Line, error) bool) {
		names, err := sortedNames(folder)
		if err != nil {
			yield(Line{}, err)
			return
		}
		for _, name := range names {
			if _, isLog := dayOf(name); isLog && !eachLine(filepath.Join(folder, name), yield) {
				return
			}
		}
	}
}

// sortedNames returns the names of what lies in folder, sorted, and none when it is missing.
// It refuses a link or a file in the place of the folder.
func sortedNames(folder string) ([]string, error) {
	opened, err := os.OpenFile(folder, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP):
		return nil, fmt.Errorf("%s must be a folder, and not a link or a file: remove it", folder)
	case err != nil:
		return nil, err
	}
	defer opened.Close()
	names, err := opened.Readdirnames(-1)
	slices.Sort(names)
	return names, err
}

// eachLine calls yield with each line of the file at path, until it returns false, and reports whether it never did.
func eachLine(path string, yield func(Line, error) bool) bool {
	file, err := openPlain(path)
	if err != nil {
		return yield(Line{}, err)
	}
	defer file.Close()
	texts := bufio.NewScanner(file)
	for number := 1; texts.Scan(); number++ {
		var line Line
		err := json.Unmarshal(texts.Bytes(), &line)
		if err != nil {
			line, err = Line{}, fmt.Errorf("%s:%d cannot be read: %w", path, number, err)
		}
		if !yield(line, err) {
			return false
		}
	}
	if err := texts.Err(); err != nil {
		return yield(Line{}, fmt.Errorf("%s cannot be read: %w", path, err))
	}
	return true
}

// openPlain opens the ordinary file at path for reading. It refuses a link, and does not wait for a pipe.
func openPlain(path string) (*os.File, error) {
	errNotOrdinary := fmt.Errorf("%s must be an ordinary file: remove it", path)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) {
		return nil, errNotOrdinary
	} else if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errNotOrdinary
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

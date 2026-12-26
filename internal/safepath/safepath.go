// Package safepath looks up paths one name at a time, and tells which links lie on the way.
// It also opens a path that is looked up, and makes a missing folder, without following a link that came there since.
package safepath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// maxLinks is the most links one path can lead through, as in the kernel.
const maxLinks = 40

// Link is a symbolic link on the way to a path.
type Link struct {
	// Path is where the link lies. The folder it lies in is looked up.
	Path string
	// Target is what the link holds, as it stands on the disk.
	Target string
}

// Found is what a path leads to.
type Found struct {
	// Path holds no link. The names that are missing stand last in it.
	Path string
	// Exists is false when one or more names are missing.
	Exists bool
	// Links are in the order they are followed.
	Links []Link
}

// LookUp follows each link in path, which must be a full path.
// A name that is missing is no error, unless a .. follows it, which is syscall.ENOENT.
// A file in the place of a folder is syscall.ENOTDIR, and links that lead in a ring are syscall.ELOOP.
// When a name cannot be looked at, the error comes with the Links that were followed before it.
func LookUp(path string) (Found, error) {
	found := Found{Path: "/"}
	names := strings.Split(path, "/")
	for len(names) > 0 {
		name := names[0]
		names = names[1:]
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			found.Path = filepath.Dir(found.Path)
			continue
		}
		next := filepath.Join(found.Path, name)
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			// The kernel goes up from a name only when the name is there.
			if slices.Contains(names, "..") {
				return Found{}, &fs.PathError{Op: "look up", Path: path, Err: syscall.ENOENT}
			}
			found.Path = filepath.Join(append([]string{next}, names...)...)
			return found, nil
		} else if err != nil {
			return Found{Links: found.Links}, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			found.Path = next
			continue
		}
		if len(found.Links) == maxLinks {
			return Found{}, &fs.PathError{Op: "look up", Path: path, Err: syscall.ELOOP}
		}
		target, err := os.Readlink(next)
		if err != nil {
			return Found{}, err
		}
		found.Links = append(found.Links, Link{Path: next, Target: target})
		if filepath.IsAbs(target) {
			found.Path = "/"
		}
		names = append(strings.Split(target, "/"), names...)
	}
	found.Exists = true
	return found, nil
}

// namesOf returns the names that a path consists of.
func namesOf(path string) []string {
	return strings.FieldsFunc(path, func(character rune) bool { return character == '/' })
}

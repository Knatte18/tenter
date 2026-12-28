// writers.go keeps what an agent could have written away from the command that renews a login.
// It checks the program of the command, and takes folders out of its PATH.

package login

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// Writer is a tent whose agent can write in the places that its list opens for it.
type Writer struct {
	// Tent is nil for a tent that is about to be made.
	Tent *camp.CampTent
	List place.List
}

// WritersOf returns a writer for each of tents.
// Those whose records do not say everywhere that an agent can write are in unknown instead.
func WritersOf(tents []camp.CampTent) (writers []Writer, unknown []camp.CampTent) {
	for _, tent := range tents {
		list, err := place.Decode(tent.List)
		if err != nil || len(list.Widest) == 0 {
			unknown = append(unknown, tent)
			continue
		}
		writers = append(writers, Writer{Tent: &tent, List: list})
	}
	return writers, unknown
}

// opening is a place that a tent opens for writing.
type opening struct {
	tent  *camp.CampTent
	place place.Place
}

// text says which place it is and who opens it.
func (open opening) text() string {
	if open.tent == nil {
		return open.place.Path + ", which the line opens for writing"
	}
	return fmt.Sprintf("%s, which %s, opens for writing (%s:%d)",
		open.place.Path, open.tent.Describe(), open.place.Decider.File, open.place.Decider.Line)
}

// OpenProgramError means that an agent could replace what a renew command starts.
type OpenProgramError struct {
	// Way is the path that an agent could replace: the program, a link on the way to it, or what runs it.
	Way string
	// Opened is the place that Way lies in.
	Opened place.Place
	by     opening
}

// Error implements error.
func (e *OpenProgramError) Error() string {
	return fmt.Sprintf("tenter starts %s outside the tents to renew a login, and an agent could replace it, since it lies in %s",
		e.Way, e.by.text())
}

// CheckProgram returns the full path that the program of command is started by.
// It is looked up in outsidePath, a value of PATH, when command begins with a name.
// The error is an OpenProgramError when one of writers could replace it, a link on the way to it,
// or a program that its first line names.
func CheckProgram(command []string, outsidePath string, writers []Writer) (string, error) {
	folders, name := safepath.FullFolders(outsidePath), command[0]
	if filepath.IsAbs(name) {
		folders, name = []string{filepath.Dir(name)}, filepath.Base(name)
	}
	program, found, exists := safepath.FindProgram(folders, name)
	if !exists {
		return "", fmt.Errorf("%s is not a program on this machine", command[0])
	}
	// The kernel follows no more first lines than this.
	const mostFirstLines = 5
	way := program
	for range mostFirstLines {
		if open, isOpen := openingOf(way, found, writers); isOpen {
			return "", &OpenProgramError{Way: way, Opened: open.place, by: open}
		}
		interpreter, err := interpreterOf(found.Path)
		if err != nil || interpreter == "" {
			return program, err
		}
		if found, err = safepath.LookUp(interpreter); err != nil {
			return "", err
		} else if !found.Exists {
			return "", fmt.Errorf("the first line of %s names %s, which is not on this machine", way, interpreter)
		}
		way = interpreter
	}
	return "", fmt.Errorf("%s is run by too many programs, one after the other", command[0])
}

// interpreterOf returns the full path of the program that the first line of file names, and nothing when it names none.
func interpreterOf(file string) (string, error) {
	opened, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer opened.Close()
	// The kernel looks at no more than this.
	const longest = 256
	start, err := io.ReadAll(io.LimitReader(opened, longest))
	if err != nil {
		return "", err
	}
	line, isScript := bytes.CutPrefix(start, []byte("#!"))
	if !isScript {
		return "", nil
	}
	line, _, _ = bytes.Cut(line, []byte("\n"))
	words := bytes.FieldsFunc(line, func(sign rune) bool { return sign == ' ' || sign == '\t' || sign == 0 })
	if len(words) == 0 || !filepath.IsAbs(string(words[0])) {
		return "", fmt.Errorf("the first line of %s names no program by its full path", file)
	}
	return string(words[0]), nil
}

// openingOf returns a place that one of writers can write in, and that the way along path to found leads into or through.
// It reports false when there is none.
func openingOf(path string, found safepath.Found, writers []Writer) (opening, bool) {
	ways := append([]string{found.Path}, foldersLeftIn("/", path)...)
	for _, link := range found.Links {
		ways = append(ways, link.Path)
		ways = append(ways, foldersLeftIn(filepath.Dir(link.Path), link.Target)...)
	}
	for _, writer := range writers {
		for _, way := range ways {
			if opened, isOpen := writer.List.OpenForWriting(way); isOpen {
				return opening{tent: writer.Tent, place: opened}, true
			}
		}
	}
	return opening{}, false
}

// foldersLeftIn returns the looked-up path of each folder that path, seen from folder, goes into and leaves by a "..".
// An agent that can replace such a folder by a link decides where the ".." leads.
func foldersLeftIn(folder, path string) []string {
	if filepath.IsAbs(path) {
		folder = "/"
	}
	var left []string
	names := strings.Split(path, "/")
	for i, name := range names {
		if i == 0 || name != ".." || names[i-1] == ".." {
			continue
		}
		// Joined as text, since filepath.Join would drop a .. together with a link before it.
		if found, err := safepath.LookUp(folder + "/" + strings.Join(names[:i], "/")); err == nil {
			left = append(left, found.Path)
		}
	}
	return left
}

// cleanPath returns value, a value of PATH, without the folders in which an agent could have put a program.
// takenOut names each of those, with the reason.
func cleanPath(value string, writers []Writer) (kept string, takenOut []string) {
	var left []string
	for _, folder := range filepath.SplitList(value) {
		reason := whyUnsafe(folder, writers)
		if reason == "" {
			left = append(left, folder)
		} else if text := fmt.Sprintf(`"%s", since %s`, folder, reason); !slices.Contains(takenOut, text) {
			takenOut = append(takenOut, text)
		}
	}
	return strings.Join(left, string(filepath.ListSeparator)), takenOut
}

// whyUnsafe says why a program that is found in folder could be one that an agent wrote, and nothing when it cannot be.
func whyUnsafe(folder string, writers []Writer) string {
	if !filepath.IsAbs(folder) {
		return "it is no full path"
	}
	found, err := safepath.LookUp(folder)
	if err != nil {
		return "it cannot be looked up: " + err.Error()
	}
	if open, isOpen := openingOf(folder, found, writers); isOpen {
		return "it leads to or through " + open.text()
	}
	if !found.Exists {
		return ""
	}
	for _, writer := range writers {
		for _, opened := range writer.List.Widest {
			if opened.Kind != place.Write || filepath.Dir(opened.Path) != found.Path {
				continue
			}
			if info, err := os.Lstat(opened.Path); err != nil || !info.IsDir() {
				return "it holds " + opening{tent: writer.Tent, place: opened}.text()
			}
		}
	}
	entries, err := os.ReadDir(found.Path)
	if err != nil {
		return "it cannot be listed: " + err.Error()
	}
	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink == 0 {
			continue
		}
		if reason := whyLinkUnsafe(filepath.Join(found.Path, entry.Name()), writers); reason != "" {
			return reason
		}
	}
	return ""
}

// whyLinkUnsafe says why the link at path could lead to what an agent wrote, now or later, and nothing when it cannot.
func whyLinkUnsafe(path string, writers []Writer) string {
	found, err := safepath.LookUp(path)
	var failed *fs.PathError
	switch {
	case errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOENT):
		return "the link " + path + " in it leads to nothing that can be looked up"
	case errors.As(err, &failed):
		// What lies behind a name that cannot be looked at is out of reach for an agent too, but for the name itself.
		found.Path = failed.Path
	case err != nil:
		return "the link " + path + " in it cannot be looked up: " + err.Error()
	}
	if open, isOpen := openingOf(path, found, writers); isOpen {
		return "the link " + path + " in it leads to or through " + open.text()
	}
	return ""
}

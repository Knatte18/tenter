// writers.go checks that no agent could have written the program that renews a login, before a tent is made.

package login

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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
// A tent of another version of tenter is in unknown instead.
// So is one whose list does not say everywhere that an agent can write.
func WritersOf(tents []camp.CampTent) (writers []Writer, unknown []camp.CampTent) {
	for _, tent := range tents {
		list, err := place.Decode(tent.List)
		if tent.HasOtherForm || err != nil || len(list.Widest) == 0 {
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
	by  opening
}

// Error implements error.
func (e *OpenProgramError) Error() string {
	return fmt.Sprintf("tenter starts %s outside the tents to renew a login, and an agent could replace it, since it lies in %s",
		e.Way, e.by.text())
}

// CheckProgram returns nil when the program of command can be started and none of writers could replace what it starts.
// The program is looked up in outsidePath, a value of PATH, when command begins with a name.
// The error is an OpenProgramError when one of writers could replace it, a link on the way to it,
// or a program that its first line names, and another error when it cannot be started.
func CheckProgram(command []string, outsidePath string, writers []Writer) error {
	folders, name := safepath.FullFolders(outsidePath), command[0]
	if filepath.IsAbs(name) {
		folders, name = []string{filepath.Dir(name)}, filepath.Base(name)
	}
	way, found, exists := safepath.FindProgram(folders, name)
	if !exists {
		return fmt.Errorf("%s is not a program on this machine", command[0])
	}
	// The kernel follows no more first lines than this.
	const mostFirstLines = 5
	for range mostFirstLines {
		if open, isOpen := openingOf(way, found, writers); isOpen {
			return &OpenProgramError{Way: way, by: open}
		}
		interpreter, err := interpreterOf(found.Path)
		if err != nil || interpreter == "" {
			return err
		}
		if found, err = safepath.LookUp(interpreter); err != nil {
			return err
		} else if !found.Exists {
			return fmt.Errorf("the first line of %s names %s, which is not on this machine", way, interpreter)
		}
		way = interpreter
	}
	return fmt.Errorf("%s is run by too many programs, one after the other", command[0])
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

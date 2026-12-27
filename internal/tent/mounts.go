// mounts.go turns the places of a finished list into the mounts that bwrap makes, each folder before what lies in it.

package tent

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// source is a file or folder outside that is mounted in the tent.
type source struct {
	path string
	// open may be called several times, and gives the same file each time.
	open func() (*os.File, error)
	// known is filled in when the source is opened.
	known facts
}

// newSource returns a source that is opened with open.
func newSource(path string, open func() (*os.File, error)) *source {
	from := &source{path: path}
	from.open = sync.OnceValues(func() (*os.File, error) {
		file, err := open()
		if err != nil {
			return nil, err
		}
		if from.known, err = readFacts(file); err != nil {
			file.Close()
			return nil, err
		}
		return file, nil
	})
	return from
}

// lookedUp returns the source at a looked-up path.
func lookedUp(path string) *source {
	return newSource(path, func() (*os.File, error) { return openPlace(path) })
}

// openPlace opens a looked-up path, and says what the user can do when a link has come there since.
func openPlace(path string) (*os.File, error) {
	file, err := safepath.Open(path)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("something changed a folder while tenter made the tent, so run the command again: %w", err)
	}
	return file, err
}

// planPlaces returns the arguments that open and close the places of the list, and adds the checks of them to checked.
// It puts standIn in the place of git when the tent holds that.
func planPlaces(input Input, standIn *source, checked *checks) ([]argument, error) {
	list := input.List
	places := slices.Clone(list.Places)
	isGit := func(one place.Place) bool { return one.Path == input.Git }
	if input.Git != "" && !slices.ContainsFunc(places, isGit) {
		// Git then lies in a folder that is open.
		places = append(places, place.Place{Path: input.Git, Kind: place.Read})
	}
	covers, covered, err := planCovers(list, checked)
	if err != nil {
		return nil, err
	}
	// A line can name a socket by itself, as when it has a protected name.
	places = slices.DeleteFunc(places, func(one place.Place) bool { return slices.Contains(covered, one.Path) })
	slices.SortFunc(places, func(a, b place.Place) int { return comparePaths(a.Path, b.Path) })
	held := foldersToHold(places)

	var made, sealed []argument
	for _, one := range places {
		if isGit(one) {
			made = append(made, mount("--ro-bind-fd", standIn, one.Path)...)
			checked.addMount(standIn, one.Path, true)
			continue
		}
		switch one.Kind {
		case place.Read, place.Sockets, place.Locked:
			from := lookedUp(one.Path)
			made = append(made, mount("--ro-bind-fd", from, one.Path)...)
			checked.addMount(from, one.Path, true)
		case place.Write:
			made = append(made, planWritable(one.Path, held[one.Path], checked)...)
		case place.ClosedFolder:
			// A path to something open in the folder works only when the folder can be passed through.
			var rights uint16
			if list.HasOpenPlaceBelow(one.Path) {
				rights = 0o111
			}
			made = append(made, texts("--perms", fmt.Sprintf("%04o", rights), "--tmpfs", one.Path)...)
			sealed = append(sealed, texts("--remount-ro", one.Path)...)
			checked.addClosed(one.Path, syscall.S_IFDIR|rights)
		case place.EmptyFolder:
			const rights = 0o755
			made = append(made, texts("--perms", fmt.Sprintf("%04o", rights), "--tmpfs", one.Path)...)
			sealed = append(sealed, texts("--remount-ro", one.Path)...)
			checked.addClosed(one.Path, syscall.S_IFDIR|rights)
		case place.ClosedFile:
			made = append(made, texts("--perms", "0000")...)
			made = append(made, null("--ro-bind-data")...)
			made = append(made, argument{text: one.Path})
			checked.addClosed(one.Path, syscall.S_IFREG)
		case place.Link:
			if !slices.Contains(input.SystemLinks, one.Path) {
				made = append(made, texts("--symlink", one.Target, one.Path)...)
			}
		case place.PutIn:
			copied, err := planCopy(list, one, checked)
			if err != nil {
				return nil, err
			}
			made = append(made, copied...)
		default:
			panic(fmt.Sprintf("%s has the unknown kind %d", one.Path, one.Kind))
		}
	}
	return slices.Concat(made, covers, sealed), nil
}

// planCopy returns the arguments that put a ready-made file in the tent, and adds the check of the copy to checked.
func planCopy(list place.List, file place.Place, checked *checks) ([]argument, error) {
	option := "--file"
	around, isCovered := list.Decide(filepath.Dir(file.Path))
	switch {
	case isCovered && around.Kind == place.ClosedFolder:
		// The folder's name lies on the real disk, so it can become a link after the folder is closed.
		// With --file, bwrap would then write through the link in a real file.
		option = "--ro-bind-data"
		checked.addSealedCopy(file.Path)
	case isCovered && around.Kind.IsReadable():
		// With --file, bwrap would write in the real file.
		option = "--bind-data"
		real, err := openPlace(file.Path)
		if err != nil {
			return nil, err
		}
		defer real.Close()
		known, err := readFacts(real)
		if err != nil {
			return nil, err
		}
		checked.addCopy(file.Path, known)
	}
	made := append(texts("--perms", "0600"), withContent(option, file.Content)...)
	return append(made, argument{text: file.Path}), nil
}

// planWritable returns the arguments that open path for writing, and adds the checks of them to checked.
// Linux moves no folder that something is mounted on, also when another mount hides that one.
// So the folders in held are mounted on themselves first, and the mount that is written through covers them.
func planWritable(path string, held []string, checked *checks) []argument {
	from := lookedUp(path)
	var made []argument
	if len(held) > 0 {
		// Without this mount, those in held would lie on folders in the tent's memory and not on the real ones.
		made = mount("--ro-bind-fd", from, path)
		checked.addHidden(from, true)
		for _, folder := range held {
			itself := lookedUp(folder)
			made = append(made, mount("--bind-fd", itself, folder)...)
			checked.addHidden(itself, false)
		}
	}
	checked.addMount(from, path, false)
	return append(made, mount("--bind-fd", from, path)...)
}

// foldersToHold returns, for each place open for writing, the folders between it and the places right inside it.
// The places must be sorted so that a folder comes right before all that lies in it,
// and the folders it returns are sorted the same way.
func foldersToHold(places []place.Place) map[string][]string {
	held := map[string][]string{}
	known := map[string]bool{}
	var around []place.Place
	for _, one := range places {
		for len(around) > 0 && !place.Covers(around[len(around)-1].Path, one.Path) {
			around = around[:len(around)-1]
		}
		if len(around) > 0 && around[len(around)-1].Kind == place.Write {
			region := around[len(around)-1].Path
			for folder := filepath.Dir(one.Path); folder != region && !known[folder]; folder = filepath.Dir(folder) {
				known[folder] = true
				held[region] = append(held[region], folder)
			}
		}
		around = append(around, one)
	}
	for _, folders := range held {
		slices.SortFunc(folders, comparePaths)
	}
	return held
}

// comparePaths orders paths so that a folder comes right before all that lies in it.
func comparePaths(a, b string) int {
	return slices.CompareFunc(strings.Split(a, "/"), strings.Split(b, "/"), cmp.Compare[string])
}

// mount returns the arguments that mount a source at path.
func mount(option string, from *source, path string) []argument {
	return []argument{{text: option}, {open: from.open}, {text: path}}
}

// texts returns arguments that are only text.
func texts(values ...string) []argument {
	made := make([]argument, len(values))
	for i, value := range values {
		made[i].text = value
	}
	return made
}

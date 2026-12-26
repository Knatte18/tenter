// mounts.go turns the places of a finished list into the mounts that bwrap makes, each folder before what lies in it.

package tent

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// planPlaces returns the arguments that open and close the places of the list.
func planPlaces(list place.List, systemLinks []string) ([]argument, error) {
	places := slices.Clone(list.Places)
	slices.SortFunc(places, func(a, b place.Place) int { return comparePaths(a.Path, b.Path) })
	held := foldersToHold(places)

	var made, sealed []argument
	for _, one := range places {
		switch one.Kind {
		case place.Read, place.Locked:
			made = append(made, mount("--ro-bind-fd", opener(one.Path), one.Path)...)
		case place.Write:
			made = append(made, planWritable(one.Path, held[one.Path])...)
		case place.ClosedFolder:
			// A path to something open in the folder works only when the folder can be passed through.
			rights := "0000"
			if list.HasOpenPlaceBelow(one.Path) {
				rights = "0111"
			}
			made = append(made, texts("--perms", rights, "--tmpfs", one.Path)...)
			sealed = append(sealed, texts("--remount-ro", one.Path)...)
		case place.ClosedFile:
			made = append(made, texts("--perms", "0000")...)
			made = append(made, null("--ro-bind-data")...)
			made = append(made, argument{text: one.Path})
		case place.Link:
			if !slices.Contains(systemLinks, one.Path) {
				made = append(made, texts("--symlink", one.Target, one.Path)...)
			}
		default:
			return nil, fmt.Errorf("this version of tenter cannot put %s in a tent", one.Path)
		}
	}
	return append(made, sealed...), nil
}

// planWritable returns the arguments that open path for writing.
// Linux moves no folder that something is mounted on, also when another mount hides that one.
// So the folders in held are mounted on themselves first, and the mount that is written through covers them.
func planWritable(path string, held []string) []argument {
	open := opener(path)
	var made []argument
	if len(held) > 0 {
		// Without this mount, those in held would lie on folders in the tent's memory and not on the real ones.
		made = mount("--ro-bind-fd", open, path)
		for _, folder := range held {
			made = append(made, mount("--bind-fd", opener(folder), folder)...)
		}
	}
	return append(made, mount("--bind-fd", open, path)...)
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

// opener returns a function that opens a looked-up path the first time it is called.
func opener(path string) func() (*os.File, error) {
	return sync.OnceValues(func() (*os.File, error) { return safepath.Open(path) })
}

// mount returns the arguments that mount an open file at path.
func mount(option string, open func() (*os.File, error), path string) []argument {
	return []argument{{text: option}, {open: open}, {text: path}}
}

// texts returns arguments that are only text.
func texts(values ...string) []argument {
	made := make([]argument, len(values))
	for i, value := range values {
		made[i].text = value
	}
	return made
}

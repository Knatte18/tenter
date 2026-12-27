// list.go lists every camp of the user, also those whose records cannot be read.

package camp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ListedCamp is a camp with what is known about it now.
type ListedCamp struct {
	Camp
	// IsStateKnown is false when State is only a guess, since what tells the state could not be read or understood.
	IsStateKnown bool
	// LiveTents is the number of live tents.
	LiveTents int
	// AreTentsCounted is false when there may be more live tents than LiveTents says.
	AreTentsCounted bool
	// Fault says what could not be read, and is nil when all of it could. The other fields may be empty beside it.
	Fault error
}

// List returns every camp in the state it has now, sorted by path.
func (camps Camps) List() ([]ListedCamp, error) {
	lock, err := camps.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer lock.Release()

	folders, err := camps.campFolders()
	if err != nil {
		return nil, err
	}
	var listed []ListedCamp
	for _, folder := range folders {
		listed = append(listed, describeCamp(folder))
	}
	slices.SortFunc(listed, func(a, b ListedCamp) int { return strings.Compare(a.Path, b.Path) })
	return listed, nil
}

// describeCamp returns what is known about the camp in folder. The caller must hold the lock on all camps.
func describeCamp(folder string) ListedCamp {
	read, unread := readRecord(folder)
	hasState := read.State == Started || read.State == Stopping
	if read.State != Stopping {
		// The locks tell the state of any other camp, whatever its record says.
		read.State = Started
	}
	listed := ListedCamp{Camp: read}
	judged, unjudged := judge(folder, read)
	if unjudged == nil {
		listed.Camp = judged
	}
	listed.IsStateKnown = hasState && unjudged == nil
	count, uncounted := countLiveTents(folder)
	listed.LiveTents, listed.AreTentsCounted = count, uncounted == nil
	listed.Fault = errors.Join(unread, unjudged, uncounted)
	return listed
}

// countLiveTents returns how many live tents the camp in campFolder has, whatever the form of their records.
func countLiveTents(campFolder string) (int, error) {
	folder := filepath.Join(campFolder, tentsFolder)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		isLive, err := isLocked(filepath.Join(folder, entry.Name(), lockFile))
		if err != nil {
			return count, err
		}
		if isLive {
			count++
		}
	}
	return count, nil
}

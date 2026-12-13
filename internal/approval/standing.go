// standing.go holds what a standing approval adds to the store:
// the change of files a start passes and records, and the list of the directories approved as standing.

package approval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// changeLogName names the log of the changes standing approvals let starts through, which lies beside the store.
const changeLogName = "standing-changes.jsonl"

// ChangeLogPath answers the log of the changes standing approvals let starts through: a file beside store.
func ChangeLogPath(store string) string {
	return filepath.Join(filepath.Dir(store), changeLogName)
}

// Change is a change of a config directory's files that the directory's standing approval lets a start through.
// Its exported fields make up its line in the log.
type Change struct {
	// Time is when a start recorded the change, and is zero until then.
	Time    time.Time `json:"time"`
	Dir     string    `json:"dir"`
	OldHash string    `json:"old_hash"`
	NewHash string    `json:"new_hash"`
	// Added, Removed and Modified name the files the change adds, removes and modifies, each sorted.
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Modified []string `json:"modified"`
	// files are the directory's files after the change.
	files map[string][]byte
}

// newChange answers the change from approved, a standing approval, to files, whose content hash is hash.
func newChange(approved Entry, files map[string][]byte, hash string) *Change {
	change := &Change{
		Dir: approved.Dir, OldHash: approved.Hash, NewHash: hash,
		Added: []string{}, Removed: []string{}, Modified: []string{},
		files: files,
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		old, held := approved.Files[name]
		switch {
		case !held:
			change.Added = append(change.Added, name)
		case !bytes.Equal(old, files[name]):
			change.Modified = append(change.Modified, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(approved.Files)) {
		if _, held := files[name]; !held {
			change.Removed = append(change.Removed, name)
		}
	}
	return change
}

// Record stamps the change with at and appends it as one JSON line to the log ChangeLogPath names for store.
// It then moves the standing approval in store to the changed files, so a later start compares against them;
// the approval keeps its report, commit and time.
// It holds the store's writers' lock from reading the approval until the move.
// It refuses, logging and moving nothing, unless the approval is still standing.
// The approval must also hold the files the change was found against, or the changed ones.
// Each error's text is the whole line to print.
func (c *Change) Record(store string, at time.Time) error {
	c.Time = at
	line, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("tenter: encode the change of config %s: %w", c.Dir, err)
	}
	lock, err := lockForWriting(store)
	if err != nil {
		return fmt.Errorf("tenter: lock the approval store %s to record the change of config %s under its standing approval: "+
			"%w; way forward: end a process that holds the store's lock, "+
			"or start it outside every tenter start, where tenter can write the store", store, c.Dir, err)
	}
	// Closing the file releases the lock.
	defer lock.Close()
	current, err := loadEntry(EntryPath(store, c.Dir))
	// Another start may have moved the approval to the same changed files.
	if err != nil || !current.Standing || (current.Hash != c.OldHash && current.Hash != c.NewHash) {
		return fmt.Errorf("tenter: the approval of config %s changed while this start recorded its change; start it again",
			c.Dir)
	}
	log := ChangeLogPath(store)
	if err := appendLine(log, line); err != nil {
		return fmt.Errorf("tenter: log the change of config %s under its standing approval to %s: %w; "+
			"way forward: start it outside every tenter start, where tenter can write the log, "+
			"or approve the change with tenter approve --standing", c.Dir, log, err)
	}
	current.Files, current.Hash = c.files, c.NewHash
	if err := writeLocked(store, current); err != nil {
		return fmt.Errorf("tenter: move the standing approval of config %s to its changed files: %w; "+
			"the change is logged again at the next start; "+
			"way forward: start it again, or approve the change with tenter approve --standing", c.Dir, err)
	}
	return nil
}

// appendLine appends line and a line break to the file at path in one write, creating the file with mode 0600.
func appendLine(path string, line []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	return errors.Join(err, file.Close())
}

// StandingDirectories answers the config directories store holds a standing approval of, sorted.
// A store that does not exist holds none.
// It reads each entry's record alone, and fails for one it cannot read or decode, naming the entry.
func StandingDirectories(store string) ([]string, error) {
	listed, err := os.ReadDir(store)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tenter: list the approval store %s to find the standing approvals: %w", store, err)
	}
	var dirs []string
	for _, item := range listed {
		// The writers' lock is the one file of a store.
		if !item.IsDir() {
			continue
		}
		target := filepath.Join(store, item.Name())
		encoded, err := os.ReadFile(filepath.Join(target, entryName))
		var entry Entry
		if err == nil {
			err = json.Unmarshal(encoded, &entry)
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: read the approval entry %s to find the standing approvals: %w; "+
				"way forward: remove the entry, after giving its directories the mode 0700 again where that was changed, "+
				"then run tenter approve in each config directory whose start then refuses as not approved", target, err)
		}
		if entry.Standing {
			dirs = append(dirs, entry.Dir)
		}
	}
	slices.Sort(dirs)
	return dirs, nil
}

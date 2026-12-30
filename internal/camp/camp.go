// Package camp finds the camps of one user, and keeps track of their tents.
// It holds the locks that guard what is written about them.
// It also keeps a copy of the policy and packs of a project's last tent.
// Each camp has a folder in the user's runtime folder.
// A file in it says which _tenter the camp belongs to, which path it covers, and whether it is started or stopping.
// Beside that file lie the lock and the process id of the camp daemon, and a folder for each live tent.
// The logins that the user has settled lie there too.
// The folder of a tent holds the sockets that lead out of it, and the package holds on to the tents that are served.
// The program that makes a tent holds the tent's record while the tent lives.
package camp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	recordFile = "camp.json"
	lockFile   = "lock"
	// recordVersion is the form of a camp's record, which is apart from the forms of the other records.
	recordVersion = 1
)

// ErrNoCamp means that no camp covers the folder.
var ErrNoCamp = errors.New("there is no camp here")

// State says whether a camp takes new tents.
type State string

// The states of a camp. Only a started camp takes new tents.
const (
	Started  State = "started"
	Stopping State = "stopping"
	// Crashed means that the camp was started, and has no daemon. It is never written in a record.
	Crashed State = "crashed"
	// Replacing means that the camp is getting a new daemon. It is never written in a record.
	Replacing State = "replacing"
)

// Camp is a camp that was started and is not stopped yet.
type Camp struct {
	// TenterFolder is the looked-up path of the camp's _tenter folder.
	TenterFolder string
	// Path is the looked-up path of the folder that the camp covers.
	Path  string
	State State
	// Started is when the camp was made, in seconds since 1970, and 0 when that is unknown.
	Started int64
}

// StoppingError means that the camp is stopping.
type StoppingError struct {
	Camp Camp
}

// Error implements error.
func (e *StoppingError) Error() string {
	return fmt.Sprintf("the camp of %s is stopping", e.Camp.TenterFolder)
}

// Camps is the runtime folder, where the camps of one user are marked.
// It is safe for use by several goroutines and processes at once.
type Camps struct {
	// Folder is missing until the first camp starts.
	Folder string
}

// record is the form of a camp in its file.
// Paths are bytes there, since a path need not be valid text.
type record struct {
	Version      int    `json:"version"`
	TenterFolder []byte `json:"tenter_folder"`
	Path         []byte `json:"path"`
	State        State  `json:"state"`
	// Started is missing in the records of older versions, which can read this form all the same.
	Started int64 `json:"started"`
}

// Find returns the camp whose path covers folder, in whatever state it is.
// The path of folder must be looked up.
func (camps Camps) Find(folder string) (Camp, error) {
	lock, err := camps.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return Camp{}, ErrNoCamp
	} else if err != nil {
		return Camp{}, err
	}
	defer lock.Release()

	all, err := camps.all()
	if err != nil {
		return Camp{}, err
	}
	for _, camp := range all {
		if covers(camp.Path, folder) {
			return judge(camps.folderOf(camp.TenterFolder), camp)
		}
	}
	return Camp{}, ErrNoCamp
}

// lock waits for the one lock on what is written about all camps.
func (camps Camps) lock() (*Lock, error) {
	file, err := os.OpenFile(filepath.Join(camps.Folder, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return lockAlone(file)
}

// folderOf returns the folder of the camp of tenterFolder.
// Its name is short, since the path of a socket can hold only about 100 characters.
func (camps Camps) folderOf(tenterFolder string) string {
	sum := sha256.Sum256([]byte(tenterFolder))
	return filepath.Join(camps.Folder, hex.EncodeToString(sum[:6]))
}

// all returns every camp.
func (camps Camps) all() ([]Camp, error) {
	folders, err := camps.campFolders()
	if err != nil {
		return nil, err
	}
	var all []Camp
	for _, folder := range folders {
		camp, err := readRecord(folder)
		if err != nil {
			return nil, err
		}
		all = append(all, camp)
	}
	return all, nil
}

// campFolders returns the folder of every camp. The caller must hold the lock on all camps.
func (camps Camps) campFolders() ([]string, error) {
	entries, err := os.ReadDir(camps.Folder)
	if err != nil {
		return nil, err
	}
	var folders []string
	for _, entry := range entries {
		folder := filepath.Join(camps.Folder, entry.Name())
		// A command that was killed can leave a folder without a record, and such a folder is no camp.
		if _, err := os.Lstat(filepath.Join(folder, recordFile)); errors.Is(err, fs.ErrNotExist) || !entry.IsDir() {
			continue
		} else if err != nil {
			return nil, err
		}
		folders = append(folders, folder)
	}
	return folders, nil
}

// readRecord returns the camp that the file in folder describes, in the state that was written.
// Beside an error, the camp holds what could be read.
func readRecord(folder string) (Camp, error) {
	file := filepath.Join(folder, recordFile)
	content, err := os.ReadFile(file)
	if err != nil {
		return Camp{}, err
	}
	r := record{}
	err = json.Unmarshal(content, &r)
	read := Camp{TenterFolder: string(r.TenterFolder), Path: string(r.Path), State: r.State, Started: r.Started}
	if err != nil {
		return read, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	if r.Version != recordVersion {
		return read, fmt.Errorf("%s was written by another version of tenter: stop that camp with that version", file)
	}
	return read, nil
}

// replaceFile puts content in file, so that a reader finds the old content or the new, and nothing between.
func replaceFile(file string, content []byte) error {
	if err := os.WriteFile(file+".new", content, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// covers reports whether inner is outer or lies in it.
func covers(outer, inner string) bool {
	return inner == outer || strings.HasPrefix(inner, strings.TrimSuffix(outer, "/")+"/")
}

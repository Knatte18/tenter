// Package camp keeps track of the camps of one user, and stops their tents and their daemons.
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
	"slices"
	"strings"
)

const (
	recordFile = "camp.json"
	lockFile   = "lock"
	// recordVersion is the form of a camp's record, which is apart from the forms of the other records.
	recordVersion = 1
)

var (
	// ErrNoCamp means that no camp covers the folder.
	ErrNoCamp = errors.New("there is no camp here")
	// ErrNoSession means that the folder that is to hold the runtime folder does not exist.
	ErrNoSession = errors.New("the user has no runtime folder")
)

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

// OverlapError means that a path lies inside the path of another camp, or around it.
type OverlapError struct {
	Path  string
	Other Camp
}

// Error implements error.
func (e *OverlapError) Error() string {
	return fmt.Sprintf("%s overlaps %s, which the camp of %s covers", e.Path, e.Other.Path, e.Other.TenterFolder)
}

// StoppingError means that the camp is stopping.
type StoppingError struct {
	Camp Camp
}

// Error implements error.
func (e *StoppingError) Error() string {
	return fmt.Sprintf("the camp of %s is stopping", e.Camp.TenterFolder)
}

// MovedError means that the camp was started with another path.
type MovedError struct {
	Camp Camp
	Path string
}

// Error implements error.
func (e *MovedError) Error() string {
	return fmt.Sprintf("the camp was started for %s, and the policy now leads to %s", e.Camp.Path, e.Path)
}

// Camps is the runtime folder, where the camps of one user are marked.
// It is safe for use by several goroutines and processes at once.
type Camps struct {
	// Folder is made when the first camp starts, and the folder around it must exist.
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

// MarkStopping marks the camp of tenterFolder as stopping, after which it takes no new tent.
// It waits while the camp is being replaced.
// isAgreed is asked about each live tent, and says whether that tent may be stopped.
// When it says no to any, the camp stays as it is, and the error is a LiveTentsError that names those.
func (camps Camps) MarkStopping(tenterFolder string, isAgreed func(Tent) bool) error {
	return camps.whenNotReplaced(tenterFolder, func() error { return camps.tryToMarkStopping(tenterFolder, isAgreed) })
}

// tryToMarkStopping is MarkStopping, but gives errReplacing when the camp is being replaced.
func (camps Camps) tryToMarkStopping(tenterFolder string, isAgreed func(Tent) bool) error {
	lock, err := camps.lock()
	if err != nil {
		return err
	}
	defer lock.Release()

	folder := camps.folderOf(tenterFolder)
	camp, err := readRecord(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoCamp
	} else if err != nil {
		return err
	}
	if judged, err := judge(folder, camp); err != nil {
		return err
	} else if judged.State == Replacing {
		return errReplacing
	}
	live, err := liveTents(folder)
	if err != nil {
		return err
	}
	if refused := slices.DeleteFunc(live, isAgreed); len(refused) > 0 {
		return &LiveTentsError{Camp: camp, Tents: refused}
	}
	camp.State = Stopping
	return camps.write(camp)
}

// RemoveStopped removes what is written about the camp of tenterFolder when it is stopping.
// A camp that is started, or already gone, stays as it is.
// So does one with live tents, which gives an error that names them.
// clear gets the camp's folder right before it is removed. No camp can start or stop meanwhile, so it must not take long.
// When clear returns an error, the camp stays as it is, and that error is returned.
func (camps Camps) RemoveStopped(tenterFolder string, clear func(campFolder string) error) error {
	lock, err := camps.lock()
	if err != nil {
		return err
	}
	defer lock.Release()

	folder := camps.folderOf(tenterFolder)
	camp, err := readRecord(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if camp.State != Stopping {
		return nil
	}
	// Without its folder, no command would find a tent that is still live.
	live, err := liveTents(folder)
	if err != nil {
		return err
	}
	if len(live) > 0 {
		return &LiveTentsError{Camp: camp, Tents: live}
	}
	if err := clear(folder); err != nil {
		return err
	}
	return os.RemoveAll(folder)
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

// write puts camp in its file.
func (camps Camps) write(camp Camp) error {
	folder := camps.folderOf(camp.TenterFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	content, err := json.Marshal(record{
		Version:      recordVersion,
		TenterFolder: []byte(camp.TenterFolder),
		Path:         []byte(camp.Path),
		State:        camp.State,
		Started:      camp.Started,
	})
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(folder, recordFile), content)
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

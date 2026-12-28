// tents.go keeps track of the live tents of a camp.
// Each has a folder in the camp's, with a file that is locked for as long as the process that made the tent lives.

package camp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

const (
	tentsFolder = "tents"
	tentFile    = "tent.json"
	listFile    = "list"
	// socketsFolder is short, since the path of a socket can hold only about 100 characters.
	socketsFolder = "sockets"
	// tentVersion is the form of a tent's record.
	// In form 1, tents had no folder for sockets, and form 2 had no paths of bwrap and git.
	tentVersion = 3
)

// Where the parent and the start time of a process stand in /proc/<pid>/stat, counted from 1.
const (
	parentField    = 4
	startTimeField = 22
)

// Tent describes a tent that is live, or about to be made.
type Tent struct {
	// ProcessID is that of the process that makes the tent, and ends with it.
	ProcessID int
	Program   string
	// StartFolder is the looked-up path of the folder that the program starts in.
	StartFolder string
	// Started is when the tent was asked for, in seconds since 1970, and 0 when that is unknown.
	Started int64
	// Bwrap is the full path of the bwrap that makes the tent, which no line of the policy lets an agent change.
	Bwrap string
	// Git is that of the real git outside, and is empty when the machine has none.
	Git string
	// Maker is the full path of the program that makes the tent in the place of tenter.
	// It is empty when tenter makes the tent itself, and no line of the policy lets an agent change it.
	Maker string
	// FirstProcess is the number that the tent's first process has outside, and 0 until the tent is made.
	FirstProcess int
	// FirstProcessStart is when the first process started, in the kernel's clock ticks since the machine did.
	FirstProcessStart uint64
	// HasOtherForm is true when another version of tenter made the tent, and wrote its record in a form of its own.
	// The tent can then be stopped but not served, and Program, StartFolder, Started, Bwrap, Git and Maker may be empty.
	HasOtherForm bool
}

// LiveTentsError means that the camp has live tents.
type LiveTentsError struct {
	Camp  Camp
	Tents []Tent
}

// Error implements error.
func (e *LiveTentsError) Error() string {
	return fmt.Sprintf("the camp of %s has %d live tents", e.Camp.TenterFolder, len(e.Tents))
}

// tentRecord is the form of a tent in its file.
type tentRecord struct {
	keptRecord
	shownRecord
}

// keptRecord holds what every form of a tent's record has, so that every version of tenter can stop the tent.
type keptRecord struct {
	Version   int `json:"version"`
	ProcessID int `json:"process_id"`
	firstProcessRecord
}

// firstProcessRecord holds which process is the tent's first. It is also the form of a file of its own, in every version.
type firstProcessRecord struct {
	FirstProcess      int    `json:"first_process"`
	FirstProcessStart uint64 `json:"first_process_start"`
}

// shownRecord holds the rest of what is known about a tent from its start.
// The names are bytes, since they need not be valid text.
type shownRecord struct {
	Program     []byte `json:"program"`
	StartFolder []byte `json:"start_folder"`
	Started     int64  `json:"started"`
	Bwrap       []byte `json:"bwrap"`
	Git         []byte `json:"git"`
	// Maker is missing in the records of older versions, which can read this form all the same.
	Maker []byte `json:"maker"`
}

// OwnTent is the record of a tent that this process makes, or that it cleans up after.
type OwnTent struct {
	camps  Camps
	folder string
	lock   *Lock
	tent   Tent
}

// AddTent records a tent in the camp of tenterFolder, with its finished list in the form it has in a file.
// The record lasts until it is removed or this process ends.
// It waits while the camp is being replaced, and only a started camp takes a tent.
// checkSettled gets the settled logins of the camp as they were recorded, and an error from it stops the recording.
// No others are settled until the tent is recorded.
func (camps Camps) AddTent(tenterFolder string, tent Tent, list []byte, checkSettled func(settled []byte) error) (*OwnTent, error) {
	var added *OwnTent
	err := camps.whenNotReplaced(tenterFolder, func() (err error) {
		added, err = camps.tryToAddTent(tenterFolder, tent, list, checkSettled)
		return err
	})
	return added, err
}

// LiveTents returns the live tents of the camp of tenterFolder, those that were started first before the others.
func (camps Camps) LiveTents(tenterFolder string) ([]Tent, error) {
	lock, err := camps.lock()
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	live, err := liveTents(camps.folderOf(tenterFolder))
	slices.SortFunc(live, func(a, b Tent) int {
		return cmp.Or(cmp.Compare(a.Started, b.Started), cmp.Compare(a.ProcessID, b.ProcessID))
	})
	return live, err
}

// tryToAddTent is AddTent, but gives errReplacing when the camp is being replaced.
func (camps Camps) tryToAddTent(tenterFolder string, tent Tent, list []byte,
	checkSettled func(settled []byte) error) (*OwnTent, error) {
	lock, err := camps.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoCamp
	} else if err != nil {
		return nil, err
	}
	defer lock.Release()

	campFolder := camps.folderOf(tenterFolder)
	camp, err := readRecord(campFolder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoCamp
	} else if err != nil {
		return nil, err
	}
	if camp, err = judge(campFolder, camp); err != nil {
		return nil, err
	}
	switch camp.State {
	case Stopping:
		return nil, &StoppingError{Camp: camp}
	case Replacing:
		return nil, errReplacing
	case Crashed:
		return nil, &CrashedError{Camp: camp}
	}
	settled, err := SettledIn(campFolder)
	if err != nil {
		return nil, err
	}
	if err := checkSettled(settled); err != nil {
		return nil, err
	}
	if _, err := liveTents(campFolder); err != nil {
		return nil, err
	}
	return camps.makeTent(filepath.Join(campFolder, tentsFolder), tent, list)
}

// makeTent makes the folder of a tent in folder, locked and with its files.
// The caller must hold the lock on all camps, so that nobody takes the folder for one of a tent that has ended.
func (camps Camps) makeTent(folder string, tent Tent, list []byte) (*OwnTent, error) {
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	own, err := os.MkdirTemp(folder, "")
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(own, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(own))
	}
	lock, err := lockAlone(file)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(own))
	}
	made := &OwnTent{camps: camps, folder: own, lock: lock, tent: tent}
	err = errors.Join(os.Mkdir(made.SocketFolder(), 0o700), replaceFile(filepath.Join(own, listFile), list))
	if err == nil {
		err = made.write()
	}
	if err != nil {
		lock.Release()
		return nil, errors.Join(err, os.RemoveAll(own))
	}
	return made, nil
}

// Name returns the name that the tent has in its camp.
func (own *OwnTent) Name() string {
	return filepath.Base(own.folder)
}

// SocketFolder returns the path of the folder for the sockets that lead out of the tent.
// It stays the same folder for as long as the tent lives.
func (own *OwnTent) SocketFolder() string {
	return filepath.Join(own.folder, socketsFolder)
}

// CampFolder returns the path of the folder of the tent's camp.
func (own *OwnTent) CampFolder() string {
	return filepath.Dir(filepath.Dir(own.folder))
}

// SetFirstProcess records which process is the tent's first. It must be running.
func (own *OwnTent) SetFirstProcess(process int) error {
	started, err := StartTime(process)
	if err != nil {
		return err
	}
	own.tent.FirstProcess, own.tent.FirstProcessStart = process, started
	return own.write()
}

// Remove removes the record, when the tent is gone.
func (own *OwnTent) Remove() error {
	defer own.lock.Release()
	all, err := own.camps.lock()
	if err != nil {
		return err
	}
	defer all.Release()
	return os.RemoveAll(own.folder)
}

// write puts what is known about the tent in its file.
func (own *OwnTent) write() error {
	content, err := json.Marshal(tentRecord{
		keptRecord: keptRecord{
			Version:            tentVersion,
			ProcessID:          own.tent.ProcessID,
			firstProcessRecord: firstProcessRecord{own.tent.FirstProcess, own.tent.FirstProcessStart},
		},
		shownRecord: shownRecord{
			Program: []byte(own.tent.Program), StartFolder: []byte(own.tent.StartFolder), Started: own.tent.Started,
			Bwrap: []byte(own.tent.Bwrap), Git: []byte(own.tent.Git), Maker: []byte(own.tent.Maker),
		},
	})
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(own.folder, tentFile), content)
}

// liveTents returns the live tents of the camp in campFolder, and removes the folders of those that have ended.
// The caller must hold the lock on all camps.
func liveTents(campFolder string) ([]Tent, error) {
	recorded, err := readableTents(campFolder)
	if err != nil {
		return nil, err
	}
	var live []Tent
	for _, one := range recorded {
		if one.isLive {
			live = append(live, one.tent)
		} else if err := os.RemoveAll(one.folder); err != nil {
			return nil, err
		}
	}
	return live, nil
}

// recordedTent is what the folder of a tent says.
type recordedTent struct {
	folder string
	// tent is empty when its record cannot be read.
	tent Tent
	// isLive is false when the process that made the tent has ended.
	isLive bool
	// readError is why the record of a live tent cannot be read, and nil for every other tent.
	readError error
}

// readableTents returns what recordedTents does, and an error when the record of a live tent cannot be read.
// The caller must hold the lock on all camps.
func readableTents(campFolder string) ([]recordedTent, error) {
	recorded, err := recordedTents(campFolder)
	if err != nil {
		return nil, err
	}
	for _, one := range recorded {
		if one.readError != nil {
			return nil, one.readError
		}
	}
	return recorded, nil
}

// recordedTents returns every tent that has a folder in campFolder, live or not.
// The caller must hold the lock on all camps.
func recordedTents(campFolder string) ([]recordedTent, error) {
	folder := filepath.Join(campFolder, tentsFolder)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var recorded []recordedTent
	for _, entry := range entries {
		one := recordedTent{folder: filepath.Join(folder, entry.Name())}
		if one.isLive, err = isLocked(filepath.Join(one.folder, lockFile)); err != nil {
			return nil, err
		}
		if one.tent, err = readTent(one.folder); err != nil && one.isLive {
			one.readError = err
		}
		recorded = append(recorded, one)
	}
	return recorded, nil
}

// readTent returns the tent that the files in folder describe, in whatever form.
func readTent(folder string) (Tent, error) {
	file := filepath.Join(folder, tentFile)
	content, err := os.ReadFile(file)
	if err != nil {
		return Tent{}, err
	}
	var kept keptRecord
	if err := json.Unmarshal(content, &kept); err != nil {
		return Tent{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	if err := readFirstProcess(folder, &kept.firstProcessRecord); err != nil {
		return Tent{}, err
	}
	hasOtherForm := kept.Version != tentVersion
	var shown shownRecord
	if err := json.Unmarshal(content, &shown); err != nil && !hasOtherForm {
		return Tent{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	return Tent{
		ProcessID:         kept.ProcessID,
		Program:           string(shown.Program),
		StartFolder:       string(shown.StartFolder),
		Started:           shown.Started,
		Bwrap:             string(shown.Bwrap),
		Git:               string(shown.Git),
		Maker:             string(shown.Maker),
		FirstProcess:      kept.FirstProcess,
		FirstProcessStart: kept.FirstProcessStart,
		HasOtherForm:      hasOtherForm,
	}, nil
}

// readFirstProcess puts what the file for the first process in folder says in first, when there is such a file.
func readFirstProcess(folder string, first *firstProcessRecord) error {
	file := HandedFilesIn(folder).FirstProcess
	content, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := json.Unmarshal(content, first); err != nil {
		return fmt.Errorf("%s cannot be read: %w", file, err)
	}
	return nil
}

// StartTime returns when the process with the number given started, in the kernel's clock ticks since the machine did.
// The number and the time together stand for one process, also when another gets the number later.
func StartTime(process int) (uint64, error) {
	_, started, err := readStat(process)
	return started, err
}

// readStat returns the parent of a process, and when it started in clock ticks since the machine did.
func readStat(process int) (parent int, started uint64, err error) {
	file := filepath.Join("/proc", strconv.Itoa(process), "stat")
	content, err := os.ReadFile(file)
	if err != nil {
		return 0, 0, err
	}
	// The second field is the program's name in parentheses, and can itself hold spaces and parentheses.
	fields := bytes.Fields(content[bytes.LastIndexByte(content, ')')+1:])
	const fieldsBefore = 2
	if len(fields) < startTimeField-fieldsBefore {
		return 0, 0, fmt.Errorf("%s has only %d fields", file, len(fields)+fieldsBefore)
	}
	if parent, err = strconv.Atoi(string(fields[parentField-fieldsBefore-1])); err != nil {
		return 0, 0, err
	}
	started, err = strconv.ParseUint(string(fields[startTimeField-fieldsBefore-1]), 10, 64)
	return parent, started, err
}

// Describe returns the words that tell the user which live tent is meant.
// They leave out the program and the start folder when either is unknown.
func (tent Tent) Describe() string {
	if tent.Program == "" || tent.StartFolder == "" {
		return fmt.Sprintf("a tent, which process %d runs", tent.ProcessID)
	}
	return fmt.Sprintf("the tent of %s in %s, which process %d runs", tent.Program, tent.StartFolder, tent.ProcessID)
}

// tents.go keeps track of the live tents of a camp.
// Each has a folder in the camp's, with a file that is locked for as long as the process that made the tent lives.

package camp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

const (
	tentsFolder = "tents"
	tentFile    = "tent.json"
	listFile    = "list"
)

// startTimeField is where the start time of a process stands in /proc/<pid>/stat, counted from 1.
const startTimeField = 22

// Tent describes a tent that is live, or about to be made.
type Tent struct {
	// ProcessID is that of the process that makes the tent, and ends with it.
	ProcessID int
	Program   string
	// StartFolder is the looked-up path of the folder that the program starts in.
	StartFolder string
	// FirstProcess is the number that the tent's first process has outside, and 0 until the tent is made.
	FirstProcess int
	// FirstProcessStart is when the first process started, in the kernel's clock ticks since the machine did.
	FirstProcessStart uint64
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
// Names are bytes there, since they need not be valid text.
type tentRecord struct {
	Version           int    `json:"version"`
	ProcessID         int    `json:"process_id"`
	Program           []byte `json:"program"`
	StartFolder       []byte `json:"start_folder"`
	FirstProcess      int    `json:"first_process"`
	FirstProcessStart uint64 `json:"first_process_start"`
}

// OwnTent is the record of a tent that this process makes.
type OwnTent struct {
	camps  Camps
	folder string
	lock   *Lock
	tent   Tent
}

// AddTent records a tent in the camp of tenterFolder, with its finished list in the form it has in a file.
// The record lasts until it is removed or this process ends.
// Only a camp that exists and is not stopping takes a tent.
func (camps Camps) AddTent(tenterFolder string, tent Tent, list []byte) (*OwnTent, error) {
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
	if camp.State == Stopping {
		return nil, &StoppingError{Camp: camp}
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
	err = replaceFile(filepath.Join(own, listFile), list)
	if err == nil {
		err = made.write()
	}
	if err != nil {
		lock.Release()
		return nil, errors.Join(err, os.RemoveAll(own))
	}
	return made, nil
}

// SetFirstProcess records which process is the tent's first. It must be running.
func (own *OwnTent) SetFirstProcess(process int) error {
	started, err := startTime(process)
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
		Version:           recordVersion,
		ProcessID:         own.tent.ProcessID,
		Program:           []byte(own.tent.Program),
		StartFolder:       []byte(own.tent.StartFolder),
		FirstProcess:      own.tent.FirstProcess,
		FirstProcessStart: own.tent.FirstProcessStart,
	})
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(own.folder, tentFile), content)
}

// liveTents returns the live tents of the camp in campFolder, and removes the folders of those that have ended.
// The caller must hold the lock on all camps.
func liveTents(campFolder string) ([]Tent, error) {
	recorded, err := recordedTents(campFolder)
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
	// tent is empty when the process that made it was killed before it was written.
	tent Tent
	// isLive is false when the process that made the tent has ended.
	isLive bool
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
		if one.tent, err = readTent(filepath.Join(one.folder, tentFile)); err != nil && one.isLive {
			return nil, err
		}
		recorded = append(recorded, one)
	}
	return recorded, nil
}

// readTent returns the tent that file describes.
func readTent(file string) (Tent, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return Tent{}, err
	}
	var read tentRecord
	if err := json.Unmarshal(content, &read); err != nil {
		return Tent{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	if read.Version != recordVersion {
		return Tent{}, fmt.Errorf("%s was written by another version of tenter: end that tent first", file)
	}
	return Tent{
		ProcessID:         read.ProcessID,
		Program:           string(read.Program),
		StartFolder:       string(read.StartFolder),
		FirstProcess:      read.FirstProcess,
		FirstProcessStart: read.FirstProcessStart,
	}, nil
}

// isLocked reports whether another open file holds the lock on the file at path. A missing file has none.
func isLocked(path string) (bool, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer file.Close()
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return false, nil
		case errors.Is(err, syscall.EWOULDBLOCK):
			return true, nil
		case !errors.Is(err, syscall.EINTR):
			return false, fmt.Errorf("try the lock on %s: %w", path, err)
		}
	}
}

// startTime returns when the process started, in clock ticks since the machine did.
func startTime(process int) (uint64, error) {
	file := filepath.Join("/proc", strconv.Itoa(process), "stat")
	content, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	// The second field is the program's name in parentheses, and can itself hold spaces and parentheses.
	fields := bytes.Fields(content[bytes.LastIndexByte(content, ')')+1:])
	const fieldsBefore = 2
	if len(fields) < startTimeField-fieldsBefore {
		return 0, fmt.Errorf("%s has only %d fields", file, len(fields)+fieldsBefore)
	}
	return strconv.ParseUint(string(fields[startTimeField-fieldsBefore-1]), 10, 64)
}

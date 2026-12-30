// program.go tells which process is the camp daemon, which a camp has in the background.
// The daemon holds a lock in the camp's folder for as long as it lives, and its process id lies beside the lock.
// A program that the daemon starts with the lock holds it too, until it ends.

package camp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	programLockFile = "program.lock"
	programFile     = "program.json"
	// programVersion is the form of the record of a camp daemon.
	programVersion = 1
)

// CrashedError means that the camp is started and has no daemon.
type CrashedError struct {
	Camp Camp
}

// Error implements error.
func (e *CrashedError) Error() string {
	return fmt.Sprintf("the camp of %s has crashed", e.Camp.TenterFolder)
}

// programRecord is the form of a camp daemon in its file.
type programRecord struct {
	Version   int `json:"version"`
	ProcessID int `json:"process_id"`
	// ProcessStart is when the process started, in the kernel's clock ticks since the machine did.
	ProcessStart uint64 `json:"process_start"`
}

// Program tells one daemon of a camp from another. The zero value stands for none.
type Program struct {
	ProcessID int
	// Start is when the process started, in the kernel's clock ticks since the machine did.
	Start uint64
}

// ProgramOf returns the last daemon that the camp of tenterFolder has had, which may have ended.
func (camps Camps) ProgramOf(tenterFolder string) (Program, error) {
	read, err := readProgram(camps.folderOf(tenterFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return Program{}, nil
	}
	return Program{ProcessID: read.ProcessID, Start: read.ProcessStart}, err
}

// readProgram returns what is written in folder about the camp daemon, which may have ended.
func readProgram(folder string) (programRecord, error) {
	file := filepath.Join(folder, programFile)
	content, err := os.ReadFile(file)
	if err != nil {
		return programRecord{}, err
	}
	var read programRecord
	if err := json.Unmarshal(content, &read); err != nil {
		return programRecord{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	if read.Version != programVersion {
		return programRecord{}, fmt.Errorf("%s was written by another version of tenter: stop that camp with that version", file)
	}
	return read, nil
}

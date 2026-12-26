// program.go finds the programs that the camps of a project have in the background, and ends them.

package tenttest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// CampFolder returns the folder where the project's one camp is marked.
func (project *Project) CampFolder(t *testing.T) string {
	t.Helper()
	records := project.programRecords(t)
	if len(records) != 1 {
		t.Fatalf("the project has the programs %v; want one", records)
	}
	return filepath.Dir(records[0])
}

// ProgramID returns the process id that is written for the program of the project's one camp.
func (project *Project) ProgramID(t *testing.T) int {
	t.Helper()
	return readProgramID(t, project.CampFolder(t))
}

// programRecords returns the file about the program of each camp.
func (project *Project) programRecords(t *testing.T) []string {
	t.Helper()
	records, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "program.json"))
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// readProgramID returns the process id that is written in campFolder.
func readProgramID(t *testing.T, campFolder string) int {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(campFolder, "program.json"))
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		ProcessID int `json:"process_id"`
	}
	if err := json.Unmarshal(content, &read); err != nil || read.ProcessID == 0 {
		t.Fatalf("%s holds %s, %v; want a process id", campFolder, content, err)
	}
	return read.ProcessID
}

// endPrograms kills every program that a camp of the project still has, and returns when they are gone.
func (project *Project) endPrograms(t *testing.T) {
	t.Helper()
	for _, record := range project.programRecords(t) {
		folder := filepath.Dir(record)
		lock, err := os.Open(filepath.Join(folder, "program.lock"))
		if err != nil {
			t.Error(err)
			continue
		}
		// A process id that was left behind can be that of another process by now.
		if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			if err := syscall.Kill(readProgramID(t, folder), syscall.SIGKILL); err != nil {
				t.Error(err)
			} else if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
				t.Error(err)
			}
		}
		lock.Close()
	}
}

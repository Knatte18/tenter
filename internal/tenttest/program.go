// program.go finds the programs that the camps of a project have in the background, and ends them.
// It also says how long such a program lets a login be renewed.

package tenttest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/login"
)

// renewWaitFile is the file in the folder Machine that holds how long a renew command may take.
const renewWaitFile = "renew-wait"

// EndRenewsAfter gives each renew command that the project's camps start from now on only the time wait.
func (project *Project) EndRenewsAfter(t *testing.T, wait time.Duration) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Machine, renewWaitFile), []byte(wait.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// renewLimits returns how long a renew command may take, when arguments are those of the process that runs it.
func renewLimits(arguments []string) login.Limits {
	limits := login.Limits{AskedAfter: time.Minute, KilledAfter: time.Second}
	if machine, isKnown := machineOf(arguments); isKnown {
		// Without the file, the test has asked for no other time.
		if content, err := os.ReadFile(filepath.Join(machine, renewWaitFile)); err == nil {
			if limits.AskedAfter, err = time.ParseDuration(string(content)); err != nil {
				panic(err)
			}
		}
	}
	return limits
}

// machineOf returns the folder Machine of the project whose camp a process works for, given all its arguments.
// It reports false for a process that works for none.
func machineOf(arguments []string) (string, bool) {
	if len(arguments) < 3 || !filepath.IsAbs(arguments[2]) {
		return "", false
	}
	// The folder of a camp lies in Machine, in run/tenter.
	return filepath.Dir(filepath.Dir(filepath.Dir(arguments[2]))), true
}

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

// endPrograms kills every program that a camp of the project still has.
// It returns when they are gone, and when no login is being renewed.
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
	for _, file := range project.LoginLocks(t) {
		lock, err := os.Open(file)
		if err != nil {
			t.Error(err)
			continue
		}
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			t.Error(err)
		}
		lock.Close()
	}
}

// LoginLocks returns the path of the lock for each login file that the project's camps have renewed.
func (project *Project) LoginLocks(t *testing.T) []string {
	t.Helper()
	locks, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "login-*"))
	if err != nil {
		t.Fatal(err)
	}
	return locks
}

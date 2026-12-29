// program.go finds the camp daemons of a project and their helpers, and ends the daemons.
// It also says how long a daemon waits for a helper, and how long a login may take to be renewed and git to run.

package tenttest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
)

// The files in the folder Machine that hold how long something may take.
// Each holds a whole number of milliseconds.
const (
	renewWaitFile = "renew-wait"
	gitWaitFile   = "git-wait"
	// answerWaitFile is for each answer of a helper to its daemon. Without it, the wait is that of a released tenter.
	answerWaitFile = "answer-wait"
)

// The words that start the helpers of a camp daemon.
const (
	guardWord = "guard-git"
	proxyWord = "run-as-proxy"
)

// daemonSettings returns the settings of a camp daemon of the project that has the folder machine.
func daemonSettings(machine string) program.Settings {
	renewer := programPathIn(machine, renewerFile)
	return program.Settings{
		Renewer: renewer,
		Guard:   []string{renewer, guardWord},
		Proxy:   []string{programPathIn(machine, proxyFile), proxyWord},
		// A helper has less time to end than the three seconds that a daemon gets here.
		Waits: program.Waits{Answer: answerWait(machine), End: 2500 * time.Millisecond},
	}
}

// answerWait returns how long a camp daemon of the project that has the folder machine waits for a helper's answer.
func answerWait(machine string) time.Duration {
	content, err := os.ReadFile(filepath.Join(machine, answerWaitFile))
	if errors.Is(err, fs.ErrNotExist) {
		return 20 * time.Second
	}
	milliseconds, parseErr := strconv.Atoi(string(content))
	if err := errors.Join(err, parseErr); err != nil {
		panic(err)
	}
	return time.Duration(milliseconds) * time.Millisecond
}

// runProxyWhenAsked runs as the proxy of a camp, on the test's network, when arguments ask for that.
// It never returns then. machine is the folder of the project.
func runProxyWhenAsked(arguments []string, machine string) {
	const all = 4
	if len(arguments) != all || arguments[1] != proxyWord {
		return
	}
	socket, err := program.BecomeHelper()
	if err != nil {
		panic(err)
	}
	os.Exit(proxy.Run(socket, program.Place{CampFolder: arguments[2], Records: arguments[3]}, outside(machine)))
}

// AnswerWithin gives each answer of a helper only the time wait.
// It holds for the daemons that the project's camps start from now on.
func (project *Project) AnswerWithin(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, answerWaitFile, wait)
}

// EndRenewsAfter gives each renew command that the project's camps start from now on only the time wait.
func (project *Project) EndRenewsAfter(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, renewWaitFile, wait)
}

// StopGitAfter gives each command of git, in the daemons that the project's camps start from now on, only the time wait.
func (project *Project) StopGitAfter(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, gitWaitFile, wait)
}

// writeWait puts the time wait in the file name of the folder Machine.
func (project *Project) writeWait(t *testing.T, name string, wait time.Duration) {
	t.Helper()
	milliseconds := strconv.FormatInt(wait.Milliseconds(), 10)
	if err := os.WriteFile(filepath.Join(project.Machine, name), []byte(milliseconds), 0o600); err != nil {
		t.Fatal(err)
	}
}

// GuardID returns the process id of the git guard of the daemon of the project's one camp.
func (project *Project) GuardID(t *testing.T) int {
	t.Helper()
	return project.helperID(t, guardWord)
}

// ProxyID returns the process id of the proxy of the project's one camp.
func (project *Project) ProxyID(t *testing.T) int {
	t.Helper()
	return project.helperID(t, proxyWord)
}

// helperID returns the process id of the helper that word starts, of the daemon of the project's one camp.
func (project *Project) helperID(t *testing.T, word string) int {
	t.Helper()
	daemon := project.ProgramID(t)
	lists, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", daemon))
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range lists {
		// A thread or a child that has ended meanwhile gives nothing.
		children, _ := os.ReadFile(list)
		for child := range strings.FieldsSeq(string(children)) {
			arguments, _ := os.ReadFile(filepath.Join("/proc", child, "cmdline"))
			if words := strings.Split(string(arguments), "\x00"); len(words) > 1 && words[1] == word {
				number, err := strconv.Atoi(child)
				if err != nil {
					t.Fatal(err)
				}
				return number
			}
		}
	}
	t.Fatalf("the daemon %d has no helper %s", daemon, word)
	return 0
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
		t.Fatalf("the project has the daemons %v; want one", records)
	}
	return filepath.Dir(records[0])
}

// ProgramID returns the process id that is written for the daemon of the project's one camp.
func (project *Project) ProgramID(t *testing.T) int {
	t.Helper()
	return readProgramID(t, project.CampFolder(t))
}

// programRecords returns the file about the daemon of each camp.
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

// endPrograms kills every daemon that a camp of the project still has.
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

// WaitForLock waits until no process holds the lock on file.
func WaitForLock(t *testing.T, file string) {
	t.Helper()
	opened, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if err := syscall.Flock(int(opened.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	// A process that another test is starting can hold a copy of the open file for a moment.
	// Closing the file alone would then leave it locked.
	if err := syscall.Flock(int(opened.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
}

// KillProgram kills the daemon of the project's one camp, and returns when it is gone.
func (project *Project) KillProgram(t *testing.T) {
	t.Helper()
	if err := syscall.Kill(project.ProgramID(t), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	WaitForLock(t, filepath.Join(project.CampFolder(t), "program.lock"))
}

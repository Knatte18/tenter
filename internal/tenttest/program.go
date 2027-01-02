// program.go finds the camp daemons of a project, their proxies and the door processes, and ends them.
// It also says how long a daemon waits for its proxy, and how long a login may take to be renewed and git to run.
// A script can be set to run in place of the process that renews a login.

package tenttest

import (
	"encoding/json"
	"errors"
	"fmt"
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
// Each holds a whole number of milliseconds, and the program in rust/tester reads it.
const (
	renewWaitFile = "renew-wait"
	gitWaitFile   = "git-wait"
	pushWaitFile  = "push-wait"
	// answerWaitFile is for each answer of the proxy, to tenter up and to its daemon.
	// Without it, the wait is that of a released tenter.
	answerWaitFile = "answer-wait"
)

// renewalScriptFile is the file in the folder Machine that holds the script which PlayRenewal is given.
const renewalScriptFile = "renewal-script"

// proxyWord is the argument with which the program in rust/tester starts the proxy of a camp.
const proxyWord = "run-as-proxy"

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
	place := program.Place{CampFolder: arguments[2], Records: arguments[3]}
	os.Exit(proxy.Run(socket, place, outside(machine), program.Commit()))
}

// AnswerWithin gives each answer of the proxy only the time wait.
// It holds for each later tenter up, which tries the proxy.
// It also holds for the daemons that the project's camps start from now on.
func (project *Project) AnswerWithin(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, answerWaitFile, wait)
}

// EndRenewsAfter gives each renew command that the project's camps start from now on only the time wait.
func (project *Project) EndRenewsAfter(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, renewWaitFile, wait)
}

// PlayRenewal runs the shell script in place of each later process that renews a login for the project's camps.
func (project *Project) PlayRenewal(t *testing.T, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Machine, renewalScriptFile), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
}

// StopGitAfter gives each command of git,in the daemons that the project's camps start from now on, only the time wait.
func (project *Project) StopGitAfter(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, gitWaitFile, wait)
}

// StopPushAfter does for git push what StopGitAfter does for every other command.
func (project *Project) StopPushAfter(t *testing.T, wait time.Duration) {
	t.Helper()
	project.writeWait(t, pushWaitFile, wait)
}

// writeWait puts the time wait in the file name of the folder Machine.
func (project *Project) writeWait(t *testing.T, name string, wait time.Duration) {
	t.Helper()
	milliseconds := strconv.FormatInt(wait.Milliseconds(), 10)
	if err := os.WriteFile(filepath.Join(project.Machine, name), []byte(milliseconds), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ProxyID returns the process id of the proxy of the project's one camp.
func (project *Project) ProxyID(t *testing.T) int {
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
			if words := strings.Split(string(arguments), "\x00"); len(words) > 1 && words[1] == proxyWord {
				number, err := strconv.Atoi(child)
				if err != nil {
					t.Fatal(err)
				}
				return number
			}
		}
	}
	t.Fatalf("the daemon %d has no proxy", daemon)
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
	return readProcessID(t, filepath.Join(project.CampFolder(t), "program.json"))
}

// DoorID returns the process id that is written for the door process of the project's one camp.
func (project *Project) DoorID(t *testing.T) int {
	t.Helper()
	return readProcessID(t, filepath.Join(project.CampFolder(t), "door.json"))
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

// readProcessID returns the process id that is written in the file record of a camp.
func readProcessID(t *testing.T, record string) int {
	t.Helper()
	content, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		ProcessID int `json:"process_id"`
	}
	if err := json.Unmarshal(content, &read); err != nil || read.ProcessID == 0 {
		t.Fatalf("%s holds %s, %v; want a process id", record, content, err)
	}
	return read.ProcessID
}

// endPrograms ends every daemon and every door process that a camp of the project still has.
// It returns when they are gone, with the commands that ran outside, and when no login is being renewed.
func (project *Project) endPrograms(t *testing.T) {
	t.Helper()
	for _, record := range project.programRecords(t) {
		folder := filepath.Dir(record)
		if _, err := os.Stat(filepath.Join(folder, "door.json")); err == nil {
			// It stops its commands only when it is asked to end.
			endProcess(t, filepath.Join(folder, "door"), syscall.SIGTERM)
		}
		endProcess(t, filepath.Join(folder, "program"), syscall.SIGKILL)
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

// endProcess sends the signal to the process of a camp when it still runs, and returns when it is gone.
// files is the path that the names of its lock and its record begin with.
func endProcess(t *testing.T, files string, signal syscall.Signal) {
	t.Helper()
	lock, err := os.Open(files + ".lock")
	if err != nil {
		t.Error(err)
		return
	}
	defer lock.Close()
	// A process id that was left behind can be that of another process by now.
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		return
	}
	// The process of the camp can be gone while the lock is still taken.
	// A process that another test is starting can hold a copy of the open file for a moment.
	if err := syscall.Kill(readProcessID(t, files+".json"), signal); err != nil && !errors.Is(err, syscall.ESRCH) {
		t.Error(err)
	} else if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Error(err)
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

// program_test.go tests the camp daemon: how up, run and down use it, and how it ends.

package cli_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// waitForBlockedProcess returns when the process with the number given waits for a lock on a file.
func waitForBlockedProcess(t *testing.T, number int) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		locks, err := os.ReadFile("/proc/locks")
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(locks)) {
			// The kernel marks a lock that is waited for with an arrow.
			if fields := strings.Fields(line); slices.Contains(fields, "->") && slices.Contains(fields, strconv.Itoa(number)) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the process %d waits for no lock:\n%s", number, locks)
		}
	}
}

// waitUntilEnded returns when there is no process with the number given.
func waitUntilEnded(t *testing.T, number int) {
	t.Helper()
	// A process that has ended keeps its number for a moment.
	for deadline := time.Now().Add(30 * time.Second); !errors.Is(syscall.Kill(number, 0), syscall.ESRCH); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the process %d has not ended", number)
		}
	}
}

func TestCampNeedsItsDaemon(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	campFolder, first := project.CampFolder(t), project.ProgramID(t)
	hasCrashed := "the camp of " + filepath.Join(project.Folder, "_tenter") + " has crashed: run tenter up"
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")

	if session, err := unix.Getsid(first); err != nil || session != first {
		t.Errorf("the daemon is in the session %d, %v; want one of its own, %d", session, err, first)
	}
	limits, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", first))
	if err != nil || !strings.Contains(strings.Join(strings.Fields(string(limits)), " "), "Max core file size 0 0 ") {
		t.Errorf("the daemon has the limits\n%s, %v; want no core dumps", limits, err)
	}
	// The kernel closes this file for others when the process gives no core dump, whatever takes the dumps.
	if _, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", first)); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("reading the daemon's variables gives %v; want them closed", err)
	}

	tent := project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...)
	_, endInput := tenttest.StartReady(t, tent)
	policy, err := os.ReadFile(policyFile)
	if err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrote: [.]")
	mustRefuse(t, project, policyFile+":2: ", "up")
	if after := project.ProgramID(t); after != first || isFree(t, filepath.Join(campFolder, "program.lock")) {
		t.Errorf("a refused tenter up left the daemon %d; want %d live", after, first)
	}
	project.Write(t, "_tenter/policy.yaml", string(policy))

	project.MustRun(t, "up")
	if project.ProgramID(t) == first {
		t.Error("tenter up left the old daemon")
	}

	// The test marks the camp as being replaced itself, so that the run surely meets the mark.
	mark, err := os.Open(filepath.Join(campFolder, "replacing"))
	if err != nil {
		t.Fatal(err)
	}
	defer mark.Close()
	if err := syscall.Flock(int(mark.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	meanwhile := project.Command("run", "true")
	if err := meanwhile.Start(); err != nil {
		t.Fatal(err)
	}
	waitForBlockedProcess(t, meanwhile.Process.Pid)
	// A tenter up waits for the mark too, after its list was answered, and nobody else may then change the packs.
	replacing := project.Command("up")
	if err := replacing.Start(); err != nil {
		t.Fatal(err)
	}
	waitForBlockedProcess(t, replacing.Process.Pid)
	if isFree(t, filepath.Join(project.Folder, ".tenter")) {
		t.Error("tenter up has let go of .tenter before the new daemon serves")
	}
	mark.Close()
	if err := meanwhile.Wait(); err != nil {
		t.Errorf("tenter run of a camp being replaced ended with %v; want it to wait", err)
	}
	if err := replacing.Wait(); err != nil {
		t.Errorf("tenter up of a camp being replaced ended with %v; want it to wait", err)
	}

	guard := project.GuardID(t)
	project.KillProgram(t)
	waitUntilEnded(t, guard)
	mustRefuse(t, project, hasCrashed, "run", "true")
	if said, code := project.Tenter(t, "show"); code != 0 {
		t.Errorf("tenter show in a crashed camp ended with %d: %s", code, said)
	}
	// The daemon cannot write its process id while a folder has the name of the file it writes it to first.
	inTheWay := filepath.Join(campFolder, "program.json.new")
	if err := os.Mkdir(inTheWay, 0o700); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, project, "the camp has crashed, since its new daemon did not start: ", "up")
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, project, hasCrashed, "run", "true")
	if said := project.MustRun(t, "up"); !strings.Contains(said, "tenter: warning: the camp of "+filepath.Dir(policyFile)+" had crashed") {
		t.Errorf("tenter up of a crashed camp said %q; want a warning that says so", said)
	}
	project.MustRun(t, "run", "true")

	if err := syscall.Kill(project.GuardID(t), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	tenttest.WaitForLock(t, filepath.Join(campFolder, "program.lock"))
	mustRefuse(t, project, hasCrashed, "run", "true")
	const ended = "the camp daemon ended, since its helper guard-git failed: "
	faults, err := os.ReadFile(filepath.Join(project.Folder, ".tenter", "faults"))
	if err != nil || !strings.Contains(string(faults), ended) {
		t.Errorf("the file of faults holds %q, %v; want %q in it", faults, err, ended)
	}
	project.MustRun(t, "up")
	project.MustRun(t, "run", "true")
	if err := errors.Join(endInput(), tent.Wait()); err != nil {
		t.Errorf("the tent from before ended with %v; want it to have lived on", err)
	}

	project.KillProgram(t)
	project.MustRun(t, "down")
	project.MustRun(t, "up")
	last, err := os.Open(filepath.Join(campFolder, "program.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer last.Close()
	project.MustRun(t, "down")
	if err := syscall.Flock(int(last.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("the daemon lives after tenter down: %v", err)
	}
	if left, err := os.ReadDir(filepath.Dir(campFolder)); err != nil || len(left) != 1 || left[0].Name() != "lock" {
		t.Errorf("tenter down left %v, %v; want only the lock", left, err)
	}
}

func TestDaemonEndsWithTheFolderOfItsCamp(t *testing.T) {
	t.Parallel()
	const remove, replace = `rm -r "$CAMP"`, `mv "$CAMP" "$CAMP.gone" && mkdir "$CAMP"`
	tests := []struct {
		name string
		// script runs in the project's folder, and has the camp's folder in CAMP.
		script string
		// fault is part of what the file of faults must hold, and empty when the daemon can write none.
		fault string
	}{
		{"removed", remove, " is gone\n"},
		{"replaced", replace, "another folder has taken the place of "},
		{"without .tenter", "rm -r .tenter && " + remove, " is gone\n"},
		{"with a link for the faults", "touch target && ln -s ../target .tenter/faults && " + remove, ""},
		{"with a pipe for the faults", "mkfifo .tenter/faults && " + remove, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewCamp(t, "write: [.]")
			campFolder := project.CampFolder(t)
			lock, err := os.Open(filepath.Join(campFolder, "program.lock"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { lock.Close() })
			script := exec.Command("sh", "-ec", tt.script)
			script.Dir, script.Env = project.Folder, append(os.Environ(), "CAMP="+campFolder)
			if got := tenttest.Run(t, script); got.Code != 0 {
				t.Fatal(got.Errors)
			}
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			if tt.fault == "" {
				if target, err := os.ReadFile(filepath.Join(project.Folder, "target")); len(target) > 0 {
					t.Errorf("the daemon wrote %q, %v through the link", target, err)
				}
				return
			}
			faults, err := os.ReadFile(filepath.Join(project.Folder, ".tenter", "faults"))
			if err != nil || !strings.Contains(string(faults), tt.fault) {
				t.Errorf("the file of faults holds %q, %v; want %q in it", faults, err, tt.fault)
			}
		})
	}
}

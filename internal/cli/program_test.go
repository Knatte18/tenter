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

// answerInPlaceOfProxy has a program called name be the proxy of the project from now on, and returns its path.
// The program gives the answer to the first message, and does nothing more until its socket is closed.
func answerInPlaceOfProxy(t *testing.T, project *tenttest.Project, name, answer string) string {
	t.Helper()
	path := filepath.Join(project.Machine, name)
	writeProgram(t, path, "read -r first <&3\necho '"+answer+"' >&3\ncat <&3 >/dev/null")
	project.CarryTrafficWith(t, path)
	return path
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
	for name, number := range map[string]int{"daemon": first, "proxy": project.ProxyID(t)} {
		limits, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", number))
		if err != nil || !strings.Contains(strings.Join(strings.Fields(string(limits)), " "), "Max core file size 0 0 ") {
			t.Errorf("the %s has the limits\n%s, %v; want no core dumps", name, limits, err)
		}
		// The kernel closes this file for others when the process gives no core dump, whatever takes the dumps.
		if _, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", number)); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("reading the variables of the %s gives %v; want them closed", name, err)
		}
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
	otherVersion := answerInPlaceOfProxy(t, project, "other-version", `{"version":99,"refusal":null}`)
	mustRefuse(t, project, otherVersion+" cannot carry the network traffic of the tents: it is of another version of tenter: "+
		"install all of tenter's files from the same version", "up")
	if after := project.ProgramID(t); after != first || isFree(t, filepath.Join(campFolder, "program.lock")) {
		t.Errorf("with a proxy that does not fit, tenter up left the daemon %d; want %d live", after, first)
	}
	project.MustRun(t, "run", "true")
	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	project.CarryTrafficWith(t, own)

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

	proxy := project.ProxyID(t)
	// A process that is stopped does nothing by itself, so only the kernel can end this one.
	if err := syscall.Kill(proxy, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	project.KillProgram(t)
	waitUntilEnded(t, proxy)
	mustRefuse(t, project, hasCrashed, "run", "true")
	if said, code := project.Tenter(t, "show"); code != 0 {
		t.Errorf("tenter show in a crashed camp ended with %d: %s", code, said)
	}
	// The daemon cannot write its process id while a folder has the name of the file it writes it to first.
	inTheWay := filepath.Join(campFolder, "program.json.new")
	if err := os.Mkdir(inTheWay, 0o700); err != nil {
		t.Fatal(err)
	}
	const untold = "/.tenter/faults tells why the camp daemon ended"
	said, code := project.Tenter(t, "up")
	if code != 125 || !strings.Contains(said, "tenter: error: the camp has crashed, since its new daemon did not start: ") {
		t.Errorf("tenter up with no way to start a daemon ended with %d and said %q; want 125, and why", code, said)
	}
	if !strings.Contains(said, "tenter: warning: nothing in ") || !strings.Contains(said, untold) {
		t.Errorf("tenter up after the daemon was killed said %q; want that nothing tells why it ended", said)
	}
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, project, hasCrashed, "run", "true")
	if said := project.MustRun(t, "up"); !strings.Contains(said, "tenter: warning: the camp of "+filepath.Dir(policyFile)+" had crashed") {
		t.Errorf("tenter up of a crashed camp said %q; want a warning that says so", said)
	}
	project.MustRun(t, "run", "true")

	programLock := filepath.Join(campFolder, "program.lock")
	if err := syscall.Kill(project.ProxyID(t), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	tenttest.WaitForLock(t, programLock)
	mustRefuse(t, project, hasCrashed, "run", "true")
	const ended = "the camp daemon ended, since its helper tenter-proxy failed: "
	faults, err := os.ReadFile(filepath.Join(project.Folder, ".tenter", "faults"))
	if err != nil || !strings.Contains(string(faults), ended) {
		t.Errorf("the file of faults holds %q, %v; want %q in it", faults, err, ended)
	}
	if said := project.MustRun(t, "up"); strings.Contains(said, untold) {
		t.Errorf("tenter up said %q; want it to leave that out when the file of faults tells it", said)
	}
	project.MustRun(t, "run", "true")
	if err := errors.Join(endInput(), tent.Wait()); err != nil {
		t.Errorf("the tent from before ended with %v; want it to have lived on", err)
	}

	for _, command := range []string{"up", "down"} {
		project.KillProgram(t)
		// The test holds the lock for a while, as a proxy does that is still ending when its daemon is gone.
		ending, err := os.Open(programLock)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(ending.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(time.Second, func() { ending.Close() })
		project.MustRun(t, command)
	}
	otherCommit := answerInPlaceOfProxy(t, project, "other-commit",
		`{"version":2,"commit":"NThmOWNmN2ExYzBkNGU1YjZhNzk4ZjBlMWQyYzNiNGE1OTY4Nzc2Ng==","refusal":null}`)
	want := "tenter: warning: " + otherCommit + " was built from commit 58f9cf7a1c0d, and tenter from "
	if said := project.MustRun(t, "up"); !strings.Contains(said, want) {
		t.Errorf("with a proxy of another commit, tenter up said %q; want %q", said, want)
	}
	project.CarryTrafficWith(t, own)
	if said := project.MustRun(t, "up"); strings.Contains(said, "was built from") {
		t.Errorf("with a proxy that does not know its commit, tenter up said %q; want nothing about that", said)
	}
	proxy = project.ProxyID(t)
	last, err := os.Open(filepath.Join(campFolder, "program.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer last.Close()
	project.MustRun(t, "down")
	if err := syscall.Flock(int(last.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("the daemon lives after tenter down: %v", err)
	}
	waitUntilEnded(t, proxy)
	if left, err := os.ReadDir(filepath.Dir(campFolder)); err != nil || len(left) != 1 || left[0].Name() != "lock" {
		t.Errorf("tenter down left %v, %v; want only the lock", left, err)
	}
}

func TestProxyThatHangsHoldsUpOnlyItsOwnCamp(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.AnswerWithin(t, 10*time.Second)
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]")
	project.MustRun(t, "up")
	campFolder, proxy := project.CampFolder(t), project.ProxyID(t)
	other := besides(t, project, "other")
	other.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]")
	other.MustRun(t, "up")
	if err := syscall.Kill(proxy, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}

	waiting := project.Command("run", "true")
	if err := waiting.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if waiting.ProcessState == nil {
			_ = waiting.Process.Kill()
			_ = waiting.Wait()
		}
	})
	// The git doorman makes this socket for a tent that has git, just before the daemon asks the proxy.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		doors, err := filepath.Glob(filepath.Join(campFolder, "tents", "*", "sockets", "door"))
		if err != nil {
			t.Fatal(err)
		}
		if len(doors) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon was not asked to serve the tent")
		}
	}
	other.MustRun(t, "down")
	if isFree(t, filepath.Join(campFolder, "program.lock")) {
		t.Error("the camp crashed before the other one was stopped; want the tent to wait meanwhile")
	}

	if err := waiting.Wait(); waiting.ProcessState.ExitCode() != 125 {
		t.Errorf("the tenter run that waited ended with %v; want 125", err)
	}
	tenttest.WaitForLock(t, filepath.Join(campFolder, "program.lock"))
	waitUntilEnded(t, proxy)
	mustRefuse(t, project, "the camp of "+filepath.Join(project.Folder, "_tenter")+" has crashed: run tenter up", "run", "true")
	const reason = "the camp daemon ended, since its helper tenter-proxy failed: it gave no answer in time"
	faults, err := os.ReadFile(filepath.Join(project.Folder, ".tenter", "faults"))
	if err != nil || !strings.Contains(string(faults), reason) {
		t.Errorf("the file of faults holds %q, %v; want %q in it", faults, err, reason)
	}
	project.MustRun(t, "up")
	project.MustRun(t, "run", "true")
}

func TestProxyThatReadsNoMoreFailsItsCamp(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.AnswerWithin(t, 10*time.Second)
	// The message about a tent holds every address, and is then far larger than the buffer of a socket.
	var policy strings.Builder
	policy.WriteString("path: ..\nwrite: [.]\nnetwork:\n")
	for number := range 8000 {
		fmt.Fprintf(&policy, "  - a%d.example.com\n", number)
	}
	project.Write(t, "_tenter/policy.yaml", policy.String())
	project.MustRun(t, "up", "--yes")
	campFolder := project.CampFolder(t)
	if err := syscall.Kill(project.ProxyID(t), syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}

	if said, code := project.Tenter(t, "run", "true"); code != 125 {
		t.Errorf("tenter run ended with %d and said %q; want 125", code, said)
	}
	// The daemon has written why it ended once it has let go of its lock.
	tenttest.WaitForLock(t, filepath.Join(campFolder, "program.lock"))
	const reason = "the camp daemon ended, since its helper tenter-proxy failed: it reads no more"
	faults, err := os.ReadFile(filepath.Join(project.Folder, ".tenter", "faults"))
	if err != nil || !strings.Contains(string(faults), reason) {
		t.Errorf("the file of faults holds %q, %v; want %q in it", faults, err, reason)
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
			campFolder, daemon := project.CampFolder(t), project.ProgramID(t)
			lock, err := os.Open(filepath.Join(campFolder, "program.lock"))
			if err != nil {
				t.Fatal(err)
			}
			script := exec.Command("sh", "-ec", tt.script)
			script.Dir, script.Env = project.Folder, append(os.Environ(), "CAMP="+campFolder)
			if got := tenttest.Run(t, script); got.Code != 0 {
				t.Fatal(got.Errors)
			}
			waitUntilEnded(t, daemon)
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			// The clean-up finds the lock taken for a while, though the daemon is gone.
			time.AfterFunc(500*time.Millisecond, func() { lock.Close() })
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

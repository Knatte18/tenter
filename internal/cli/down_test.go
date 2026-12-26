// down_test.go tests that tenter down stops live tents, also those that do not end by themselves.

package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// ignoreAsking is a shell script that runs its arguments as a command, and lives on when the tent is asked to end.
// The shell waits, since the attacking program ends when it is asked, whatever it inherits.
const ignoreAsking = `trap "" TERM; "$@"; exec sleep 1000`

// isFree reports whether no process holds the lock on file.
func isFree(t *testing.T, file string) bool {
	t.Helper()
	opened, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	return syscall.Flock(int(opened.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

func TestDownStopsLiveTents(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]")
	locks := []string{"asked", "ignoring", "stopped", "unread"}
	var tents []*exec.Cmd
	for _, tent := range []struct{ script, lock string }{
		{`exec "$@"`, locks[0]},
		{ignoreAsking, locks[1]},
		{`exec "$@"`, locks[2]},
		// Nobody reads what this one writes, so its tenter run cannot end by itself.
		{`trap "" TERM; "$@" < /dev/null; yes`, locks[3]},
	} {
		attack := tenttest.Attack(t, "leave-behind", tent.lock)
		command := project.Command(append([]string{"run", "sh", "-c", tent.script, "sh"}, attack...)...)
		startReady(t, command)
		tents = append(tents, command)
	}
	if err := tents[2].Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}

	stopping := project.Command("down", "--yes")
	var said strings.Builder
	stopping.Stderr = &said
	if err := stopping.Start(); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		meanwhile := project.Command("run", "sleep", "1000")
		if err := meanwhile.Start(); err != nil {
			t.Fatal(err)
		}
		tents = append(tents, meanwhile)
	}
	if err := stopping.Wait(); err != nil {
		t.Errorf("tenter down ended with %v: %s", err, said.String())
	}
	for _, lock := range locks {
		if !isFree(t, filepath.Join(project.Folder, lock)) {
			t.Errorf("a process of the tent %s lives after tenter down", lock)
		}
	}
	for _, tent := range tents {
		if err := tent.Wait(); err == nil {
			t.Errorf("%v ended well; want it stopped or refused", tent.Args)
		}
	}
	left, err := os.ReadDir(filepath.Join(project.Machine, "run", "tenter"))
	if err != nil || len(left) != 1 || left[0].Name() != "lock" {
		t.Errorf("tenter down left %v, %v; want only the lock", left, err)
	}
}

func TestDownThatWasKilledIsFinishedByTheNext(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]")
	project.Write(t, "inner/_tenter/policy.yaml", "path: ..")
	attack := tenttest.Attack(t, "leave-behind", "held")
	tent := project.Command(append([]string{"run", "sh", "-c", ignoreAsking, "sh"}, attack...)...)
	startReady(t, tent)

	killed := project.Command("down", "--yes")
	if err := killed.Start(); err != nil {
		t.Fatal(err)
	}
	marks := filepath.Join(project.Machine, "run", "tenter", "*", "camp.json")
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		files, err := filepath.Glob(marks)
		if err != nil || len(files) != 1 {
			t.Fatalf("the camp is marked by %v, %v; want one file", files, err)
		}
		if content, err := os.ReadFile(files[0]); err == nil && strings.Contains(string(content), "stopping") {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("tenter down did not mark the camp as stopping: %s, %v", content, err)
		}
	}
	if err := killed.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = killed.Wait()

	isStopping := "the camp of " + filepath.Join(project.Folder, "_tenter") + " is stopping: run tenter down"
	mustRefuse(t, project, isStopping, "run", "true")
	mustRefuse(t, project, isStopping, "up")
	inner := filepath.Join(project.Folder, "inner")
	mustRefuse(t, project, filepath.Join(inner, "_tenter", "policy.yaml")+":1: "+inner+" overlaps ", "up", "inner")
	if isFree(t, filepath.Join(project.Folder, "held")) {
		t.Error("the tent is gone before the second tenter down")
	}
	mustRun(t, project, "down", "--yes")
	if !isFree(t, filepath.Join(project.Folder, "held")) {
		t.Error("a process of the tent lives after the second tenter down")
	}
	mustRun(t, project, "up", "inner")
}

func TestDownAsksBeforeItStopsATent(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]")
	tent := project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...)
	startReady(t, tent)
	for _, answer := range []struct{ keys, want string }{
		{"\r", "nothing was stopped"},
		{"y\r", "is stopped"},
	} {
		terminal := tenttest.NewTerminal(t, 40, 400)
		terminal.Start(t, project.Command("down"))
		terminal.WaitFor(t, "[y/N]")
		if answer.keys == "y\r" {
			mustRun(t, project, "run", "true")
		}
		terminal.Type(t, answer.keys)
		terminal.WaitFor(t, answer.want)
	}
	if err := tent.Wait(); err == nil {
		t.Error("the tent ended well after the answer y; want it stopped")
	}
}

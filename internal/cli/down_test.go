// down_test.go tests that tenter down stops live tents, also those that do not end by themselves, and nothing else.
// It also tests that a test run which is killed leaves none.

package cli_test

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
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
	project := tenttest.NewCamp(t, "write: [.]")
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
		tenttest.StartReady(t, command)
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

func TestDownKillsNoProcessThatGotTheNumberOfAGoneOne(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		// later is how much later the process started than the one that the record names, in clock ticks.
		later uint64
		// ending is the signal that ends the process. The test sends TERM once tenter down is done.
		ending syscall.Signal
	}{
		{"the number of a gone process", 1, syscall.SIGTERM},
		{"the process itself", 0, syscall.SIGKILL},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewCamp(t, "write: [.]")
			attack := tenttest.Attack(t, "leave-behind", "held")
			tent := project.Command(append([]string{"run", "sh", "-c", ignoreAsking, "sh"}, attack...)...)
			tenttest.StartReady(t, tent)

			outside := exec.Command("sleep", "1000")
			if err := outside.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = outside.Process.Kill() })
			started, err := tenttest.StartTime(outside.Process.Pid)
			if err != nil {
				t.Fatal(err)
			}
			file, _ := recordOf(t, project, tent)
			first := fmt.Sprintf(`{"first_process": %d, "first_process_start": %d}`, outside.Process.Pid, started-tt.later)
			if err := os.WriteFile(camp.HandedFilesIn(filepath.Dir(file)).FirstProcess, []byte(first), 0o600); err != nil {
				t.Fatal(err)
			}

			project.MustRun(t, "down", "--yes")
			_ = tent.Wait()
			// A process that was killed already keeps the signal that ended it.
			if err := outside.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			_ = outside.Wait()
			if status := outside.ProcessState.Sys().(syscall.WaitStatus); status.Signal() != tt.ending {
				t.Errorf("the process outside was ended by %v; want %v", status.Signal(), tt.ending)
			}
		})
	}
}

func TestNothingIsLeftOfATestRunThatIsKilled(t *testing.T) {
	t.Parallel()
	const cutOff = "TENTTEST_CUT_OFF"
	if os.Getenv(cutOff) != "" {
		project := tenttest.NewCamp(t, "write: [.]")
		tent := project.Command(append([]string{"run"}, tenttest.Attack(t, "leave-behind", "held")...)...)
		tenttest.StartReady(t, tent)
		// Only a kill ends a tenter run that is stopped.
		if err := tent.Process.Signal(syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("%s %d %s\n", filepath.Dir(project.Folder), tent.Process.Pid, project.CampFolder(t))
		// This run must end when the run that started it is gone, which closes its input.
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}

	cut := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cut.Env = append(os.Environ(), cutOff+"=yes")
	line, _ := tenttest.StartReady(t, cut)
	var base, campFolder string
	var tent int
	if _, err := fmt.Sscan(line, &base, &tent, &campFolder); err != nil {
		t.Fatalf("the test run to cut off said %q: %v", line, err)
	}
	locks := []string{filepath.Join(base, "project", "held"), filepath.Join(campFolder, "program.lock")}
	t.Cleanup(func() {
		if !isFree(t, locks[0]) {
			_ = syscall.Kill(tent, syscall.SIGKILL)
		}
		// A camp daemon that is left ends when its folder is gone.
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
	})
	if err := cut.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for _, lock := range locks {
		for ; !isFree(t, lock); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("a process holds %s after the test run was killed", lock)
				break
			}
		}
	}
}

func TestDownThatWasKilledIsFinishedByTheNext(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	project.Write(t, "inner/_tenter/policy.yaml", "path: ..")
	attack := tenttest.Attack(t, "leave-behind", "held")
	tent := project.Command(append([]string{"run", "sh", "-c", ignoreAsking, "sh"}, attack...)...)
	tenttest.StartReady(t, tent)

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
	project.MustRun(t, "down", "--yes")
	if !isFree(t, filepath.Join(project.Folder, "held")) {
		t.Error("a process of the tent lives after the second tenter down")
	}
	project.MustRun(t, "up", "inner")
}

func TestDownAsksBeforeItStopsATent(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	tent := project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...)
	tenttest.StartReady(t, tent)
	for _, answer := range []struct{ keys, want string }{
		{"\r", "nothing was stopped"},
		{"y\r", "is stopped"},
	} {
		terminal := tenttest.NewTerminal(t, 40, 400)
		terminal.Start(t, project.Command("down"))
		terminal.WaitFor(t, "[y/N]")
		if answer.keys == "y\r" {
			project.MustRun(t, "run", "true")
		}
		terminal.Type(t, answer.keys)
		terminal.WaitFor(t, answer.want)
	}
	if err := tent.Wait(); err == nil {
		t.Error("the tent ended well after the answer y; want it stopped")
	}
}

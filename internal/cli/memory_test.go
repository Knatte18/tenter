// memory_test.go tests the line memory of a policy with real tents, in real groups of the user's systemd.

package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// wayToSystemd returns the variables that lead to the user's systemd, each as NAME=value.
func wayToSystemd(t *testing.T) []string {
	t.Helper()
	var variables []string
	for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value := os.Getenv(name); value != "" {
			variables = append(variables, name+"="+value)
		}
	}
	if len(variables) == 0 {
		t.Fatal("no variable leads to the user's systemd, which these tests need")
	}
	return variables
}

// newLimitedCamp returns a project whose camp is started with limit under memory, on line 2 of its policy.
// The attacking program is open in its tents.
func newLimitedCamp(t *testing.T, limit string) *tenttest.Project {
	t.Helper()
	project := tenttest.NewProject(t)
	project.Variables = wayToSystemd(t)
	project.Write(t, "_tenter/policy.yaml",
		"path: ..\nmemory: "+limit+"\nwrite: [.]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	project.MustRun(t, "up")
	return project
}

// groupOfProcess returns the folder of the group that the process is in.
func groupOfProcess(t *testing.T, process string) string {
	t.Helper()
	_, path, isFound := strings.Cut(readFile(t, filepath.Join("/proc", process, "cgroup")), "0::")
	if !isFound {
		t.Fatalf("process %s is in no group of cgroup v2", process)
	}
	return filepath.Join("/sys/fs/cgroup", strings.TrimSpace(path))
}

// groupOfTent returns the folder of the group of the live tent that command runs, and its limit in bytes.
func groupOfTent(t *testing.T, command *exec.Cmd) (folder, limit string) {
	t.Helper()
	tree := processTree(t, command.Process.Pid)
	own := groupOfProcess(t, tree[0])
	for _, process := range tree[1:] {
		if folder := groupOfProcess(t, process); folder != own {
			return folder, strings.TrimSpace(readFile(t, filepath.Join(folder, "memory.max")))
		}
	}
	t.Fatalf("none of the processes %v is in a group of its own", tree)
	return "", ""
}

// waitUntilGroupIsGone returns when the group with the folder is gone, and fails the test when it stays.
func waitUntilGroupIsGone(t *testing.T, folder string) {
	t.Helper()
	const patience, pause = 30 * time.Second, 10 * time.Millisecond
	for deadline := time.Now().Add(patience); ; time.Sleep(pause) {
		if _, err := os.Stat(folder); errors.Is(err, fs.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the group %s is still there", folder)
		}
	}
}

// startedWith returns the command, started in a group of its own that may use as much memory as limit says.
func startedWith(limit string, command *exec.Cmd) *exec.Cmd {
	starter := exec.Command("systemd-run", append([]string{"--user", "--scope", "--quiet", "--collect",
		"--property=MemoryMax=" + limit, "--property=MemorySwapMax=0", "--"}, command.Args...)...)
	starter.Dir, starter.Env = command.Dir, command.Env
	return starter
}

func TestOnlyTheProgramThatMeetsTheLimitOnMemoryIsEnded(t *testing.T) {
	t.Parallel()
	limited := newLimitedCamp(t, "100M")
	// It has no way to the user's systemd either, which a policy without the line does not need.
	free := tenttest.NewCamp(t, "write: [.]")
	const script = `"$@" < /dev/null; echo "ended with $?"; rm -f /tmp/full ~/full; echo went on; exit 7`
	for _, attack := range [][]string{
		{"use-memory", "150"},
		{"fill", "/tmp/full", "150"},
		{"fill", "HOME/full", "150"},
	} {
		run := func(project *tenttest.Project) tenttest.Finished {
			arguments := make([]string, len(attack))
			for i, argument := range attack {
				arguments[i] = strings.Replace(argument, "HOME", project.Home, 1)
			}
			command := tenttest.Attack(t, arguments[0], arguments[1:]...)
			return tenttest.Run(t, project.Command(append([]string{"run", "sh", "-c", script, "sh"}, command...)...))
		}
		got := run(limited)
		if got.Output != "ended with 137\nwent on\n" || got.Code != 7 {
			t.Errorf("%v with a limit gave %q and %d; want it killed, and the shell to go on and end with 7\n%s",
				attack, got.Output, got.Code, got.Errors)
		}
		want := "the tent met its limit of 100M of memory, and 1 program in it was ended: to give it more, raise the line memory (" +
			filepath.Join(limited.Folder, "_tenter", "policy.yaml") + ":2)\n"
		if !strings.Contains(got.Errors, want) {
			t.Errorf("%v with a limit: tenter said %q; want %q in it", attack, got.Errors, want)
		}
		if got := run(free); got.Output != "done\nended with 0\nwent on\n" || got.Code != 7 || strings.Contains(got.Errors, "limit") {
			t.Errorf("%v without a limit gave %q, %d and %q; want it to work", attack, got.Output, got.Code, got.Errors)
		}
	}
	if told := limited.InTent(t, ".", "cat /etc/tenter"); !strings.Contains(told.Output, "share 100M of memory") {
		t.Errorf("the tent tells its agent\n%s; want the limit in it", told.Output)
	}
	if shown, _ := free.Tenter(t, "show"); !strings.Contains(shown, "memory:\n  no limit\n") {
		t.Errorf("tenter show printed\n%s; want it to say that there is no limit", shown)
	}
}

func TestEachTentHasTheWholeLimitInAGroupThatEndsWithIt(t *testing.T) {
	t.Parallel()
	project := newLimitedCamp(t, "100M")
	attack := append([]string{"run"}, tenttest.Attack(t, "use-memory", "70")...)
	ended, killed := project.Command(attack...), project.Command(attack...)
	// Together they use more than the limit, and both hold their memory until their input ends.
	_, endInput := tenttest.StartReady(t, ended)
	tenttest.StartReady(t, killed)
	endedGroup, endedLimit := groupOfTent(t, ended)
	killedGroup, killedLimit := groupOfTent(t, killed)
	if want := strconv.Itoa(100 << 20); endedLimit != want || killedLimit != want || endedGroup == killedGroup {
		t.Errorf("the tents have the limits %s in %s and %s in %s; want %s in a group each",
			endedLimit, endedGroup, killedLimit, killedGroup, want)
	}
	if swap := readFile(t, filepath.Join(endedGroup, "memory.swap.max")); swap != "0\n" {
		t.Errorf("the limit on swap is %q; want 0", swap)
	}
	if err := errors.Join(endInput(), ended.Wait()); err != nil {
		t.Errorf("a tent below its limit ended with %v", err)
	}
	waitUntilGroupIsGone(t, endedGroup)
	if err := killed.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitUntilGroupIsGone(t, killedGroup)
}

func TestTentGetsNoMoreMemoryThanItsStarter(t *testing.T) {
	t.Parallel()
	project := newLimitedCamp(t, "300M")
	attack := append([]string{"run"}, tenttest.Attack(t, "use-memory", "150")...)
	got := tenttest.Run(t, startedWith("80M", project.Command(attack...)))
	const want = "the tent met the limit of 80M of memory that tenter run itself was started with, and 1 program in it was ended"
	if got.Code != 137 || !strings.Contains(got.Errors, want) {
		t.Errorf("a tent with a starter of 80M ended with %d and said %q; want 137 and %q", got.Code, got.Errors, want)
	}

	attack = append([]string{"run"}, tenttest.Attack(t, "use-memory", "10")...)
	live := startedWith("80M", project.Command(attack...))
	tenttest.StartReady(t, live)
	group, limit := groupOfTent(t, live)
	if limit != strconv.Itoa(80<<20) {
		t.Errorf("the limit of the tent is %s; want that of its starter", limit)
	}
	// Everything that the starter's group holds is killed in one blow.
	starter := groupOfProcess(t, strconv.Itoa(live.Process.Pid))
	if err := os.WriteFile(filepath.Join(starter, "cgroup.kill"), []byte("1"), 0); err != nil {
		t.Fatal(err)
	}
	waitUntilGroupIsGone(t, group)
}

func TestTentWhoseMemoryCannotBeLimitedIsNotStarted(t *testing.T) {
	t.Parallel()
	project := newLimitedCamp(t, "100M")
	way := project.Variables
	real, err := exec.LookPath("systemd-run")
	if err != nil {
		t.Fatal(err)
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Fatal(err)
	}
	// Each folder comes first in PATH, and holds a stand-in for systemd-run.
	standIn := func(name, script string) string {
		folder := filepath.Join(project.Machine, name)
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "systemd-run"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return "PATH=" + folder + ":" + tenttest.SearchPath()
	}
	onlyBwrap := filepath.Join(project.Machine, "only-bwrap")
	if err := os.Mkdir(onlyBwrap, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bwrap, filepath.Join(onlyBwrap, "bwrap")); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name      string
		variables []string
		reason    string
	}{
		{"no systemd to reach", []string{"XDG_RUNTIME_DIR=" + project.Machine}, "Failed to connect"},
		{"no systemd-run", append([]string{"PATH=" + onlyBwrap}, way...), "no folder in PATH has it"},
		{"no group", append([]string{standIn("no-group", `until [ "$1" = -- ]; do shift; done; shift; exec "$@"`)}, way...),
			"systemd-run gave it no group of its own"},
		{"no right to limit memory", append([]string{standIn("no-limit", `for word; do
	shift
	case $word in --property=MemoryMax=*) ;; *) set -- "$@" "$word" ;; esac
done
exec `+real+` "$@"`)}, way...), "systemd set the limit max in place of 104857600"},
	} {
		project.Variables = tt.variables
		for _, arguments := range [][]string{{"run", "touch", "started"}, {"up"}} {
			output, code := project.Tenter(t, arguments...)
			if code != 125 || !strings.Contains(output, tt.reason) || !strings.Contains(output, "take the line memory out of the policy") {
				t.Errorf("%s: tenter %v ended with %d and said %q; want 125, %q and the way round",
					tt.name, arguments, code, output, tt.reason)
			}
		}
	}
	if state := tenttest.StateOf(t, filepath.Join(project.Folder, "started")); state != "gone" {
		t.Errorf("the program left %s; want it never started", state)
	}
}

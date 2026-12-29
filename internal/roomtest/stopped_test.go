// stopped_test.go tests that nothing is left of a git command that is stopped, and that the next one works.

package roomtest_test

import (
	"bytes"
	"encoding/json"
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

	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

// commitUntilHeld starts a tent that commits in the repository main of project, and returns when git holds its lock.
// Git then waits for a reader of a pipe, for as long as it may.
// It returns the tent, what the tent writes as errors, and the number of the first process of git's room.
func commitUntilHeld(t *testing.T, project *tenttest.Project) (tent *exec.Cmd, errors *bytes.Buffer, firstProcess int) {
	t.Helper()
	gitFolder := filepath.Join(project.Folder, "main", ".git")
	pipe := filepath.Join(gitFolder, "COMMIT_EDITMSG")
	if err := os.Remove(pipe); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Fatal(err)
	}
	tent, errors = project.Command("run", "sh", "-c", "git commit --quiet -am held"), &bytes.Buffer{}
	tent.Dir, tent.Stderr = filepath.Join(project.Folder, "main"), errors
	if err := tent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if tent.ProcessState == nil {
			_ = tent.Process.Kill()
			_ = tent.Wait()
		}
	})
	for deadline := time.Now().Add(30 * time.Second); len(locksIn(t, gitFolder)) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			// The command writes to errors until it has ended.
			_ = tent.Process.Kill()
			_ = tent.Wait()
			t.Fatalf("waited in vain until git holds its lock: the commit ended with %v and wrote %q",
				tent.ProcessState, errors.String())
		}
	}
	written, err := filepath.Glob(filepath.Join(project.CampFolder(t), "commands", "*"))
	if err != nil || len(written) != 1 {
		t.Fatalf("the notes of commands are %q, %v; want one", written, err)
	}
	content, err := os.ReadFile(written[0])
	if err != nil {
		t.Fatal(err)
	}
	var noted struct {
		RoomFolder []byte `json:"room_folder"`
	}
	if err := json.Unmarshal(content, &noted); err != nil {
		t.Fatalf("the note of the command is %s: %v", content, err)
	}
	if content, err = os.ReadFile(filepath.Join(string(noted.RoomFolder), "first-process")); err != nil {
		t.Fatal(err)
	}
	var first struct {
		FirstProcess int `json:"first_process"`
	}
	if err := json.Unmarshal(content, &first); err != nil || first.FirstProcess == 0 {
		t.Fatalf("the file about the first process is %s, %v; want a process in it", content, err)
	}
	return tent, errors, first.FirstProcess
}

// waitUntil returns when isSo reports true, and fails the test when it does not come to that.
func waitUntil(t *testing.T, what string, isSo func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !isSo(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

// locksIn returns the lock files below gitFolder.
func locksIn(t *testing.T, gitFolder string) []string {
	t.Helper()
	var locks []string
	err := filepath.WalkDir(gitFolder, func(path string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".lock") {
			locks = append(locks, path)
		}
		// Git removes files meanwhile.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return locks
}

func TestNoLockIsRemovedWhileARoomCanStillStartGit(t *testing.T) {
	t.Parallel()
	campFolder, gitFolder := t.TempDir(), t.TempDir()
	room := filepath.Join(campFolder, "rooms", "one")
	lock, notePath := filepath.Join(gitFolder, "index.lock"), filepath.Join(campFolder, "commands", "one")
	note, err := json.Marshal(map[string]any{"version": 2, "git_folder": []byte(gitFolder), "common_folder": []byte(gitFolder),
		"began": 0, "latest": time.Now().Add(time.Hour).UnixNano(), "room_folder": []byte(room)})
	if err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string][]byte{lock: nil, notePath: note, filepath.Join(room, "lock"): nil} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The program that makes the room holds this lock until it ends.
	held, err := os.Open(filepath.Join(room, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	maker := tenttest.CopyTentMaker(t, filepath.Join(t.TempDir(), "tenter-tent"))
	question, err := json.Marshal(map[string]any{"camp_folder": []byte(campFolder)})
	if err != nil {
		t.Fatal(err)
	}
	clearUp := func() error {
		command := exec.Command(maker, "clear-up-after-git")
		command.Stdin = bytes.NewReader(question)
		written, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		var answer struct {
			Error []byte `json:"error"`
		}
		if err := json.Unmarshal(written, &answer); err != nil {
			t.Fatal(err)
		}
		if answer.Error != nil {
			return errors.New(string(answer.Error))
		}
		return nil
	}
	if err := clearUp(); err == nil {
		t.Error("the clearing up gave no error while the room could still start git")
	}
	for _, path := range []string{lock, notePath, room} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("while the room could still start git, something was removed: %v", err)
		}
	}
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := clearUp(); err != nil {
		t.Errorf("once the program had ended, the clearing up gave %v", err)
	}
	for _, path := range []string{lock, notePath, filepath.Dir(room)} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("once the program had ended, %s gives %v; want it gone", path, err)
		}
	}
}

func TestNothingIsLeftOfAStoppedCommand(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	main := project.MakeRepository(t, "main")
	gitFolder, campFolder := filepath.Join(main, ".git"), project.CampFolder(t)
	const limit = 20 * time.Second
	project.StopGitAfter(t, limit)
	project.MustRun(t, "up")

	killBeside := func() {
		// A guard that runs could see the closed socket before the kernel kills it, and end git in good order.
		if err := syscall.Kill(project.GuardID(t), syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		project.KillProgram(t)
		if locks := locksIn(t, gitFolder); len(locks) == 0 {
			t.Error("git left no lock when the camp daemon was killed, so the test shows nothing")
		}
	}
	// The git that waits is the only child of the first process of its room.
	var held int
	crashGit := func(*exec.Cmd) {
		content, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", held, held))
		if err != nil {
			t.Fatal(err)
		}
		git, err := strconv.Atoi(strings.TrimSpace(string(content)))
		if err != nil {
			t.Fatalf("the processes of the room are %q; want git alone", content)
		}
		// Git removes no lock at this signal.
		if err := syscall.Kill(git, syscall.SIGBUS); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		stop func(tent *exec.Cmd)
		// said is part of what the agent is told.
		said string
		// stopsDaemon is true when the daemon ends, and with it its git guard.
		stopsDaemon bool
	}{
		{"the time limit", func(*exec.Cmd) {}, "git had not ended after 20s and was stopped", false},
		{"a crash of git", crashGit, "", false},
		// The new daemon has a limit that no command below reaches.
		{"tenter up", func(*exec.Cmd) {
			project.StopGitAfter(t, 10*time.Minute)
			project.MustRun(t, "up")
		}, "the git guard gave no answer", true},
		{"the end of the tent", func(tent *exec.Cmd) { _ = tent.Process.Kill() }, "", false},
		{"a killed daemon and tenter up", func(*exec.Cmd) {
			killBeside()
			project.MustRun(t, "up")
		}, "the git guard gave no answer", true},
		{"a killed daemon and tenter down", func(*exec.Cmd) {
			killBeside()
			project.MustRun(t, "down", "--yes")
			if _, err := os.Lstat(campFolder); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("after tenter down, the folder of the camp gives %v; want none", err)
			}
		}, "", true},
	}
	want := ""
	for _, tt := range tests {
		project.Write(t, "main/kept", tt.name)
		tent, written, firstProcess := commitUntilHeld(t, project)
		held = firstProcess
		// The room for questions is there too while git does the command.
		guard := project.GuardID(t)
		rooms := processesBelow(guard)
		if !slices.Contains(rooms, firstProcess) {
			t.Errorf("%s: the git guard has the processes %v; want %d among them", tt.name, rooms, firstProcess)
		}
		if tt.stopsDaemon {
			rooms = append(rooms, guard)
		}
		tt.stop(tent)
		_ = tent.Wait()
		if !strings.Contains(written.String(), tt.said) || tent.ProcessState.ExitCode() == 0 {
			t.Errorf("%s: the commit ended with %v and wrote %q; want it to fail with %q", tt.name, tent.ProcessState, written.String(), tt.said)
		}
		isCleared := func() bool {
			notes, notesErr := filepath.Glob(filepath.Join(campFolder, "commands", "*"))
			folders, foldersErr := filepath.Glob(filepath.Join(campFolder, "rooms", "*"))
			return notesErr == nil && foldersErr == nil && len(notes)+len(folders) == 0 && len(locksIn(t, gitFolder)) == 0
		}
		// Only the end of the tent is something that nobody waits for the guard to act on.
		if tent.ProcessState.ExitCode() != -1 && !isCleared() {
			t.Errorf("%s left the locks %q, a note or the folder of a room", tt.name, locksIn(t, gitFolder))
		}
		// A process that has ended keeps its number for a moment.
		waitUntil(t, "nothing is left after "+tt.name,
			func() bool {
				lives := func(process int) bool { return !errors.Is(syscall.Kill(process, 0), syscall.ESRCH) }
				return isCleared() && !slices.ContainsFunc(rooms, lives)
			})
		if err := os.Remove(filepath.Join(gitFolder, "COMMIT_EDITMSG")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(campFolder); errors.Is(err, fs.ErrNotExist) {
			project.MustRun(t, "up")
		}
		if got := project.InTent(t, "main", "git commit --quiet -am '"+tt.name+"'"); got.Code != 0 {
			t.Errorf("%s: the next commit ended with %d: %s", tt.name, got.Code, got.Errors)
		}
		want = tt.name + "\n" + want
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); seen != want+"before\n" {
		t.Errorf("the commits are %q; want %q and the first", seen, want)
	}
}

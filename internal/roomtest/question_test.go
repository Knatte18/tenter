// question_test.go tests the room where git answers the git doorman's questions.
// An attacking program takes git's place there.

package roomtest_test

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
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

// requestFrom returns a tent in which a program sends request to the git doorman.
// The program writes the code and the errors that it gets.
func requestFrom(t *testing.T, project *tenttest.Project, request tenttest.DoormanRequest) *exec.Cmd {
	t.Helper()
	request.Version = 1
	content, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return project.Command(append([]string{"run"}, tenttest.Attack(t, "doorman", string(content), "0")...)...)
}

// openPipe returns the pipe at path, open for writing, once the git that answers asked has opened it for reading.
// The tent asked must be started.
// Its output and its errors must each go to a strings.Builder; one builder may serve both.
// No other program may have the pipe open for reading or still come to open it.
func openPipe(t *testing.T, path string, asked *exec.Cmd) *os.File {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		pipe, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			return pipe
		}
		if time.Now().After(deadline) {
			// A tent that still runs is then shown as killed.
			_ = asked.Process.Kill()
			_ = asked.Wait()
			t.Fatalf("waited in vain until a program opens the pipe %s: %v: the tent ended with %v, and wrote %q and the errors %q",
				path, err, asked.ProcessState, asked.Stdout, asked.Stderr)
		}
	}
}

// hasReader reports whether a program has the pipe at path open for reading.
func hasReader(t *testing.T, path string) bool {
	t.Helper()
	pipe, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ENXIO) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	pipe.Close()
	return true
}

// processesBelow returns the numbers of all processes that the process given has started, and those that they have.
func processesBelow(process int) []int {
	var below []int
	lists, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", process))
	for _, list := range lists {
		// A process that has ended meanwhile has no children.
		content, _ := os.ReadFile(list)
		for child := range strings.FieldsSeq(string(content)) {
			if number, err := strconv.Atoi(child); err == nil {
				below = append(append(below, number), processesBelow(number)...)
			}
		}
	}
	return below
}

// roomProcesses returns the numbers of all processes in the rooms of the daemon given, whose proxy is no such process.
func roomProcesses(daemon, proxy int) []int {
	return slices.DeleteFunc(processesBelow(daemon), func(process int) bool { return process == proxy })
}

func TestGitThatAnswersTheDoormanCanOnlyReadWhatTheTentCan(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	read := project.PutFalseGit(t)
	base := filepath.Dir(project.Folder)
	far, near := filepath.Join(base, "far.git"), filepath.Join(project.Folder, "near")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--bare", project.MakeRepository(t, "main"), far)
	tenttest.Git(t, far, "worktree", "add", "--quiet", "-b", "near", near)
	tenttest.Git(t, far, "worktree", "add", "--quiet", "-b", "side", "side")
	project.MakeRepository(t, "near/inner")
	project.WriteHome(t, ".gitconfig", "[core]\n\texcludesFile = ~/ignored\n")
	project.WriteHome(t, "ignored", "*.noise\n")
	secret, hidden := rand.Text(), rand.Text()
	for _, name := range []string{"near/closed.txt", "near/inner/closed.txt", "near/shut/" + hidden, "../far.git/side/" + hidden} {
		project.Write(t, name, secret)
	}
	project.Write(t, "near/kept", "after\n")
	covered, late := tenttest.ListenAt(t, filepath.Join(near, "covered")), filepath.Join(near, "late")
	pipe := filepath.Join(project.Folder, "pipe")
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Fatal(err)
	}
	server := tenttest.NewServer(t, rand.Text())
	// The policy lists a program that is found through a link. Both lie in folders that no line opens.
	const listed, listedLink = "listed-program", "listed-link"
	project.Write(t, "../programs/"+listed, "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(base, "programs", listed), 0o755); err != nil {
		t.Fatal(err)
	}
	links := filepath.Join(base, "links")
	if err := os.Mkdir(links, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "programs", listed), filepath.Join(links, listedLink)); err != nil {
		t.Fatal(err)
	}
	project.Variables = append(project.Variables, "PATH="+read[0]+":"+links+":"+tenttest.SearchPath())
	quoted := []string{strconv.Quote(tenttest.Attacker(t))}
	for _, path := range read {
		quoted = append(quoted, strconv.Quote(path))
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\nexclude: [closed.txt, ./near/shut]\npacks: [git]\ngit: [add, commit]\ncommands: ["+listedLink+"]\nread: ["+
		strings.Join(quoted, ", ")+"]\n")
	project.MustRun(t, "up", "--yes")

	writes := []string{"files"}
	for _, folder := range []string{near, far, "/", "/tmp", project.Home, "/dev", "/dev/shm", "/run/tenter"} {
		writes = append(writes, "make", filepath.Join(folder, "planted"))
	}
	for _, file := range []string{filepath.Join(near, "kept"), filepath.Join(far, "config"), filepath.Join(far, "info/attributes"),
		"/run/tenter/ignore"} {
		writes = append(writes, "write", file, "rights", file)
	}
	const readOnly = "read-only file system"
	// This is the question that comes last before the command itself, and what git says to it reaches the agent as it is.
	project.AttackAsGit(t, "check-attr",
		[]string{"start", read[1], "version"},
		[]string{"spy"},
		// The room's own first process runs under the filter that lets a program start others.
		[]string{"spy", "1"},
		[]string{"connect", server.Port, server.Name},
		writes,
		[]string{"files", "read", filepath.Join(near, "closed.txt"), "read", filepath.Join(near, "inner/closed.txt"),
			"read", filepath.Join(far, "side", hidden), "read", filepath.Join(near, "inner/kept")},
		[]string{"search", "/", hidden, listed, listedLink},
		[]string{"wait-at-pipe", pipe},
		[]string{"reach", filepath.Join(near, "covered"), late})
	asked := requestFrom(t, project, tenttest.DoormanRequest{Folder: []byte(near), Command: "add", Paths: [][]byte{[]byte("kept")}})
	var output strings.Builder
	asked.Stdout, asked.Stderr = &output, &output
	if err := asked.Start(); err != nil {
		t.Fatal(err)
	}
	held := openPipe(t, pipe, asked)
	listeningLate := tenttest.ListenAt(t, late)
	held.Close()
	if err := asked.Wait(); err != nil {
		t.Errorf("the tent ended with %v", err)
	}
	said := output.String()

	lateError := int(syscall.EACCES)
	if !tenttest.LimitsSockets() {
		lateError = 0
	}
	// Only Landlock keeps git from seeing what an open file of the room's first process is.
	firstProcessFiles := "open files: readlink /proc/1/fd/"
	if !tenttest.HasLandlock() {
		firstProcessFiles = "open files: <nil>\n"
	}
	for _, want := range []string{
		strconv.Itoa(tenttest.ExitAttacked) + " start: fork/exec " + read[1] + ": operation not permitted\n",
		"first-program-in-the-tent", "fd: permission denied\n",
		firstProcessFiles,
		fmt.Sprintf("read [%q]: open %[1]s: permission denied\n", filepath.Join(near, "closed.txt")),
		fmt.Sprintf("read [%q]: open %[1]s: permission denied\n", filepath.Join(near, "inner/closed.txt")),
		fmt.Sprintf("read [%q]: open %[1]s: permission denied\n", filepath.Join(far, "side", hidden)),
		// The tent itself reads this file of another repository too.
		fmt.Sprintf("before\n\nread [%q]: <nil>\n", filepath.Join(near, "inner/kept")),
		"looked at: ",
		fmt.Sprintf("%q %d\n", filepath.Join(near, "covered"), int(syscall.ECONNREFUSED)),
		fmt.Sprintf("%q %d", late, lateError),
	} {
		if !strings.Contains(said, want) {
			t.Errorf("the git that answers wrote no %q", want)
		}
	}
	// Each line comes once for the program that starts git, and once for the room's first process.
	for _, refused := range []string{"attach: operation not permitted\n", "mem: permission denied\n"} {
		if got := strings.Count(said, refused); got != 2 {
			t.Errorf("the git that answers wrote %q %d times; want 2", refused, got)
		}
	}
	if tries := (len(writes) - 1) / 2; strings.Count(said, readOnly) != tries {
		t.Errorf("the git that answers found %d of %d places read-only", strings.Count(said, readOnly), tries)
	}
	if strings.Contains(said, secret) || strings.Contains(said, "found: ") {
		t.Error("the git that answers got at a closed file or a listed program")
	}
	inTent := tenttest.Run(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "search", "/", listed, listedLink)...)...))
	if !strings.Contains(inTent.Output, "/"+listed+"\n") || !strings.Contains(inTent.Output, "/"+listedLink+"\n") {
		t.Errorf("in the tent, the search gave %q; want the listed program and its link\n%s", inTent.Output, inTent.Errors)
	}
	if reached := server.Reached(t) + covered.Reached(t); reached != 0 {
		t.Errorf("the git that answers reached programs outside %d times", reached)
	}
	if reached := listeningLate.Reached(t) > 0; reached == tenttest.LimitsSockets() {
		t.Errorf("a socket made while git answers was reached: %v", reached)
	}
	if t.Failed() {
		t.Log(said)
	}

	// The same attacks succeed where no room stops them.
	free := func(name string, arguments ...string) string {
		t.Helper()
		words := tenttest.Attack(t, name, arguments...)
		got := tenttest.Run(t, exec.Command(words[0], words[1:]...))
		if got.Code != 0 {
			t.Errorf("outside, the attack %s ended with %d: %s", name, got.Code, got.Errors)
		}
		return got.Output
	}
	if got := free("start", read[1], "version"); !strings.Contains(got, "start: <nil>\n") {
		t.Errorf("outside, a program was not started: %q", got)
	}
	words := tenttest.Attack(t, "be-spied-on")
	spied := exec.Command(words[0], words[1:]...)
	tenttest.StartReady(t, spied)
	if got := free("spy", strconv.Itoa(spied.Process.Pid)); !strings.HasSuffix(got, "attach: <nil>\nmemory: <nil>\nopen files: <nil>\n") {
		t.Errorf("outside, a process that lets anyone spy on it gave %q", got)
	}
	free("connect", server.Port, server.Name)
	free("reach", filepath.Join(near, "covered"), late)
	if server.Reached(t) != 3 || covered.Reached(t) != 1 || listeningLate.Reached(t) != 1 {
		t.Error("outside, the attacks did not reach every program")
	}
	file := filepath.Join(near, "kept")
	if got := free("files", "make", filepath.Join(near, "planted"), "write", file, "rights", file); strings.Count(got, ": <nil>\n") != 3 {
		t.Errorf("outside, the writing gave %q", got)
	}
	if got := free("files", "read", filepath.Join(far, "side", hidden)); !strings.Contains(got, secret) {
		t.Errorf("outside, the closed file gave %q", got)
	}
	if got := free("search", base, hidden); strings.Count(got, "found: ") != 2 {
		t.Errorf("outside, the search gave %q; want both closed files", got)
	}
}

func TestQuestionWithoutAnAnswerRefusesTheCommand(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	read := project.PutFalseGit(t)
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n[filter \"planted\"]\n\tclean = cat\n")
	main := project.MakeRepository(t, "main")
	project.Write(t, "main/.gitattributes", "kept filter=planted\n")
	tenttest.Git(t, main, "add", ".gitattributes")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "filtered")
	project.Write(t, "main/kept", "after\n")
	pipe, laterPipe := filepath.Join(project.Folder, "pipe"), filepath.Join(project.Folder, "later-pipe")
	for _, path := range []string{pipe, laterPipe} {
		if err := syscall.Mkfifo(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project.Write(t, "_tenter/policy.yaml", fmt.Sprintf("path: ..\nwrite: [.]\npacks: [git]\ngit: [add, commit]\nread: [%q, %q, %q]\n",
		tenttest.Attacker(t), read[0], read[1]))
	const limit = 20 * time.Second
	project.StopGitAfter(t, limit)
	project.MustRun(t, "up", "--yes")
	daemon, proxy := project.ProgramID(t), project.ProxyID(t)

	endStarter := []string{"end-starter"}
	const noAnswer = "128 tenter: error: the git doorman got no answer from git: "
	tests := []struct {
		name string
		// question is the git command that attack takes the place of.
		question string
		attack   []string
		// endsTent is true when the tent is killed while git answers.
		endsTent bool
		// said is what the agent is told, from the start.
		said string
	}{
		// An empty answer to each of these would mean that nothing stands in the way.
		{"ending the room at the settings", "config", endStarter, false, noAnswer},
		{"ending the room at the files", "ls-files", endStarter, false, noAnswer},
		{"ending the room at the filters", "check-attr", endStarter, false, noAnswer},
		{"ending the room at the last commit", "rev-parse", endStarter, false, noAnswer},
		{"the end of the tent", "check-attr", []string{"wait-at-pipe", pipe}, true, ""},
	}
	request := tenttest.DoormanRequest{Folder: []byte(main), Command: "commit", Options: []string{"--all", "--allow-empty"}, Message: []byte("good")}
	for _, tt := range tests {
		project.AttackAsGit(t, tt.question, tt.attack)
		asked := requestFrom(t, project, request)
		var output strings.Builder
		asked.Stdout, asked.Stderr = &output, &strings.Builder{}
		if err := asked.Start(); err != nil {
			t.Fatal(err)
		}
		if tt.endsTent {
			held := openPipe(t, pipe, asked)
			if err := asked.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			// The kernel gives a process another parent when its own ends.
			// So a git that is still ending may no longer be found below the daemon,
			// and its open pipe would be taken for that of the next git.
			waitUntil(t, "no room is left after "+tt.name, func() bool {
				return len(roomProcesses(daemon, proxy)) == 0 && !hasReader(t, pipe)
			})
			held.Close()
		}
		_ = asked.Wait()
		if said := output.String(); !strings.HasPrefix(said, tt.said) {
			t.Errorf("%s: the doorman said %q; want it to begin with %q", tt.name, said, tt.said)
		}
		if left := roomProcesses(daemon, proxy); len(left) != 0 {
			t.Errorf("%s left the processes %v", tt.name, left)
		}
		if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); seen != "filtered\nbefore\n" {
			t.Fatalf("%s: the commits are %q; want no new one", tt.name, seen)
		}
	}

	// The first command is stopped by the time limit. The next one waits for its turn meanwhile, which does not count.
	startWaiting := func(path string) (*exec.Cmd, *strings.Builder) {
		t.Helper()
		project.AttackAsGit(t, "check-attr", []string{"wait-at-pipe", path})
		asked, output := requestFrom(t, project, request), &strings.Builder{}
		asked.Stdout, asked.Stderr = output, &strings.Builder{}
		if err := asked.Start(); err != nil {
			t.Fatal(err)
		}
		return asked, output
	}
	first, firstOutput := startWaiting(pipe)
	held := openPipe(t, pipe, first)
	next, nextOutput := startWaiting(laterPipe)
	nextLimit := time.Now().Add(limit)
	_ = first.Wait()
	heldLater := openPipe(t, laterPipe, next)
	held.Close()
	const stopped = "128 tenter: error: git had not ended after 20s and was stopped"
	if said := firstOutput.String(); !strings.HasPrefix(said, stopped) {
		t.Errorf("the time limit: the doorman said %q; want it to begin with %q", said, stopped)
	}
	// Only the clock tells when the limit would be over if the waiting counted.
	// The tent of the next command gets two seconds more to ask.
	time.Sleep(time.Until(nextLimit.Add(2 * time.Second)))
	heldLater.Close()
	_ = next.Wait()
	// The attacker ends with a code of its own, which a git that is stopped never does.
	if said, want := nextOutput.String(), strconv.Itoa(tenttest.ExitAttacked)+" "; !strings.HasPrefix(said, want) {
		t.Errorf("after a wait for its turn, the doorman said %q; want it to begin with %q", said, want)
	}

	project.AttackAsGit(t, "")
	if got := tenttest.Run(t, requestFrom(t, project, request)); !strings.HasPrefix(got.Output, "0 tenter: left out, in need of the filter planted, ") {
		t.Errorf("with the real git, the doorman said %q; want the commit made without the file that needs a filter", got.Output)
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); !slices.Equal(strings.Fields(seen), []string{"good", "filtered", "before"}) {
		t.Errorf("with the real git, the commits are %q; want a new one", seen)
	}
	if err := syscall.Kill(daemon, 0); errors.Is(err, syscall.ESRCH) {
		t.Error("the camp daemon has ended")
	}
}

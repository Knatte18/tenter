// released_test.go tests the released files beside each other, with the camp daemon and the proxy that cmd builds.

package roomtest_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// startReleasedDaemon starts the file at path as the daemon of the project's camp, as tenter up would.
// It returns once the daemon serves.
// The daemon is found by its record at the end of the test, as any other.
func startReleasedDaemon(t *testing.T, project *tenttest.Project, path, campFolder string) {
	t.Helper()
	answers, theirAnswers, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer answers.Close()
	theirVariables, variables, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command(path, "camp-daemon", campFolder, filepath.Join(project.Folder, ".tenter"))
	daemon.Dir, daemon.Env = "/", []string{}
	daemon.ExtraFiles = []*os.File{theirAnswers, theirVariables}
	daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = daemon.Start()
	theirAnswers.Close()
	theirVariables.Close()
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewEncoder(variables).Encode(map[string][][]byte{
		"environment": {[]byte("HOME=" + project.Home), []byte("PATH=" + tenttest.SearchPath())}})
	// The daemon reads until the end.
	if err := errors.Join(err, variables.Close()); err != nil {
		t.Fatal(err)
	}
	var said struct {
		Serves bool   `json:"serves"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(answers).Decode(&said); err != nil || !said.Serves {
		t.Fatalf("the released daemon answered %+v, %v; want that it serves", said, err)
	}
	if err := daemon.Process.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestReleasedFilesMakeACommitTogether(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]\ngit: [add, commit]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	main := project.MakeRepository(t, "main")
	folder := t.TempDir()
	tenter, proxy := tenttest.CopyTentMaker(t, filepath.Join(folder, "tenter")), filepath.Join(folder, "tenter-proxy")
	// A camp of the released file would lie in the runtime folder of the user who runs the tests, so none is started.
	mustSay := func(want string, code int, file string, arguments ...string) {
		t.Helper()
		command := exec.Command(file, arguments...)
		command.Dir, command.Env = project.Folder, []string{"HOME=" + project.Home, "PATH=" + tenttest.SearchPath()}
		if got := tenttest.Run(t, command); got.Code != code || !strings.Contains(got.Output+got.Errors, want) {
			t.Errorf("%s %q ended with %d, printed %q and said %q; want %d and %q", file, arguments, got.Code, got.Output, got.Errors, code, want)
		}
	}
	mustSay("tenter carries the network traffic of tents with "+proxy+", and there is no such file", 125, tenter, "up")
	// Go keeps the result of a test run until a file changes that the run has looked at.
	if _, err := os.Stat(filepath.Join("..", "..", "cmd", "tenter-proxy", "main.go")); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", proxy, "github.com/Knatte18/tenter/cmd/tenter-proxy")
	if got := tenttest.Run(t, build); got.Code != 0 {
		t.Fatalf("go build ended with %d: %s", got.Code, got.Errors)
	}
	mustSay("\nUsage: tenter ", 0, tenter, "--help")
	mustSay("tenter up starts it", 125, proxy, "--help")

	campFolder := project.CampFolder(t)
	project.KillProgram(t)
	// The daemon serves only once the proxy beside it is ready.
	startReleasedDaemon(t, project, tenter, campFolder)
	var started []string
	for _, process := range processesBelow(project.ProgramID(t)) {
		arguments, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", process))
		file, _, _ := strings.Cut(string(arguments), "\x00")
		started = append(started, file)
	}
	if !slices.Equal(started, []string{proxy}) {
		t.Errorf("the daemon has started %q; want only %s", started, proxy)
	}
	got := project.InTent(t, "main", "git commit --quiet --allow-empty -m released")
	if got.Code != 0 {
		t.Errorf("the commit ended with %d: %s", got.Code, got.Errors)
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); seen != "released\nbefore\n" {
		t.Errorf("the commits are %q; want the new one after the first", seen)
	}
}

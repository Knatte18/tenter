// released_test.go tests the released files beside each other, with the camp daemon and the proxy that cmd builds.

package roomtest_test

import (
	"encoding/gob"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// startReleasedDaemon starts the file tenter as the daemon of the project's camp, as tenter up would.
// It returns once the daemon serves.
// The daemon is found by its record at the end of the test, as any other.
func startReleasedDaemon(t *testing.T, project *tenttest.Project, tenter, campFolder string) {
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
	defer variables.Close()
	daemon := exec.Command(tenter, "camp-daemon", campFolder, filepath.Join(project.Folder, ".tenter"))
	daemon.Dir, daemon.Env = "/", []string{}
	daemon.ExtraFiles = []*os.File{theirAnswers, theirVariables}
	daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = daemon.Start()
	theirAnswers.Close()
	theirVariables.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(variables).Encode([]string{"HOME=" + project.Home, "PATH=" + tenttest.SearchPath()}); err != nil {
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
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	main := project.MakeRepository(t, "main")
	folder := t.TempDir()
	maker := tenttest.CopyTentMaker(t, filepath.Join(folder, "tenter-tent"))
	for _, name := range []string{"tenter", "tenter-proxy"} {
		// Go keeps the result of a test run until a file changes that the run has looked at.
		if _, err := os.Stat(filepath.Join("..", "..", "cmd", name, "main.go")); err != nil {
			t.Fatal(err)
		}
		build := exec.Command("go", "build", "-o", filepath.Join(folder, name), "github.com/Knatte18/tenter/cmd/"+name)
		if got := tenttest.Run(t, build); got.Code != 0 {
			t.Fatalf("go build ended with %d: %s", got.Code, got.Errors)
		}
	}

	campFolder := project.CampFolder(t)
	project.KillProgram(t)
	// The daemon serves only once the proxy beside it is ready.
	startReleasedDaemon(t, project, filepath.Join(folder, "tenter"), campFolder)
	arguments, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", project.GuardID(t)))
	if err != nil || !strings.HasPrefix(string(arguments), maker+"\x00") {
		t.Errorf("the git guard was started as %q, %v; want from %s", arguments, err, maker)
	}
	got := project.InTent(t, "main", "git commit --quiet --allow-empty -m released")
	if got.Code != 0 {
		t.Errorf("the commit ended with %d: %s", got.Code, got.Errors)
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); seen != "released\nbefore\n" {
		t.Errorf("the commits are %q; want the new one after the first", seen)
	}
}

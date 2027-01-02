// maker_test.go tests which program the git doorman lets make the rooms.

package roomtest_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestNoAgentCanReplaceTheProgramThatMakesTheRooms(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]\ngit: [add, commit]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	main := project.MakeRepository(t, "main")
	waitFor := func(name string) {
		t.Helper()
		waitUntil(t, "the tent writes "+name, func() bool { _, err := os.Lstat(filepath.Join(project.Folder, name)); return err == nil })
	}
	first := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "first", "tenter"))
	project.MakeTentsWith(t, first)
	early := project.Command("run", "sh", "-c", `cd main; touch ../ready
while [ ! -e ../go ]; do sleep 0.01; done; git commit --quiet --allow-empty -m early; touch ../committed
while [ ! -e ../again ]; do sleep 0.01; done; git commit --quiet --allow-empty -m refused`)
	var said strings.Builder
	early.Stderr = &said
	if err := early.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor("ready")

	// The file that made the tent is gone. The doorman's own program is a link that no tent can change,
	// and the file it leads to lies at first where no tent can change it either.
	second := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "second", "tenter"))
	maker := filepath.Join(project.Machine, "tenter")
	if err := errors.Join(os.Remove(first), os.Symlink(second, maker)); err != nil {
		t.Fatal(err)
	}
	project.MakeTentsWith(t, maker)
	project.MustRun(t, "up", "--yes")
	project.Write(t, "go", "")
	waitFor("committed")

	// The link now leads to a file that the first tent can write, and that those after the new policy cannot.
	replaceable := tenttest.CopyTentMaker(t, filepath.Join(project.Folder, "tools", "tenter"))
	if err := errors.Join(os.Remove(maker), os.Symlink(replaceable, maker)); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [./main]\npacks: [git]\ngit: [add, commit]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	project.MustRun(t, "up", "--yes")
	project.Write(t, "again", "")
	_ = early.Wait()
	if code := early.ProcessState.ExitCode(); code != 128 || !strings.Contains(said.String(), "could then replace "+maker) {
		t.Errorf("where an agent can replace the program, the commit ended with %d and wrote %q; want a refusal that names %s",
			code, said.String(), maker)
	}
	if got := project.InTent(t, "main", "git commit --quiet --allow-empty -m late"); got.Code != 0 {
		t.Errorf("where no agent can replace the program, the commit ended with %d: %s", got.Code, got.Errors)
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); seen != "late\nearly\nbefore\n" {
		t.Errorf("the commits are %q; want one while no agent can replace the program, and the late one", seen)
	}
}

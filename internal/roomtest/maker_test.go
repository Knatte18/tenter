// maker_test.go tests which program the git guard lets make the rooms.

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
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	main := project.MakeRepository(t, "main")
	// The tents are made through a link that no tent can change.
	// The file it leads to lies at first where no tent can change it either.
	first := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "first", "tenter-tent"))
	maker := filepath.Join(project.Machine, "tenter-tent")
	if err := os.Symlink(first, maker); err != nil {
		t.Fatal(err)
	}
	project.MakeTentsWith(t, maker)
	early := project.Command("run", "sh", "-c",
		"touch ready; while [ ! -e go ]; do sleep 0.01; done; cd main && git commit --quiet --allow-empty -m early")
	var said strings.Builder
	early.Stderr = &said
	if err := early.Start(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the tent runs", func() bool { _, err := os.Lstat(filepath.Join(project.Folder, "ready")); return err == nil })

	// The link now leads to a file that the first tent can write, and that those after the new policy cannot.
	replaceable := tenttest.CopyTentMaker(t, filepath.Join(project.Folder, "tools", "tenter-tent"))
	if err := errors.Join(os.Remove(maker), os.Symlink(replaceable, maker)); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [./main]\npacks: [git]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	project.MustRun(t, "up", "--yes")
	project.Write(t, "go", "")
	_ = early.Wait()
	if code := early.ProcessState.ExitCode(); code != 128 || !strings.Contains(said.String(), "could then replace "+maker) {
		t.Errorf("where an agent can replace the program, the commit ended with %d and wrote %q; want a refusal that names %s",
			code, said.String(), maker)
	}
	if got := project.InTent(t, "main", "git commit --quiet --allow-empty -m late"); got.Code != 0 {
		t.Errorf("where no agent can replace the program, the commit ended with %d: %s", got.Code, got.Errors)
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%s"); seen != "late\nbefore\n" {
		t.Errorf("the commits are %q; want only the late one after the first", seen)
	}
}

// sockets_test.go tests which programs outside a tent can be reached through their socket files.

package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestSocketsOutsideAnswerOnlyUnderSockets(t *testing.T) {
	t.Parallel()
	tenttest.EachMaker(t, func(t *testing.T, maker tenttest.Maker) {
		t.Parallel()
		const lines = "write: [., ./service/open]\nsockets: [./service]\nexclude: [./service/shut]"
		project := maker.NewCamp(t, lines, "./read")
		at := func(path string) string { return filepath.Join(project.Folder, path) }
		refused, denied := int(syscall.ECONNREFUSED), int(syscall.EACCES)
		sockets := []struct {
			path string
			// inTent is the number of the error in the tent, and 0 for a socket that answers.
			inTent int
		}{
			{"read/s", refused}, {"read/a\nb/s", refused}, {"work/s", refused},
			{"service/s", 0}, {"service/deep/s", 0}, {"service/shut/s", denied}, {"service/open/s", refused},
		}
		var paths []string
		var want, all string
		listening := map[string]*tenttest.SocketFile{}
		for _, one := range sockets {
			listening[one.path] = tenttest.ListenAt(t, at(one.path))
			paths = append(paths, one.path)
			want += fmt.Sprintf("%q %d\n", one.path, one.inTent)
			all += fmt.Sprintf("%q 0\n", one.path)
		}

		reach := tenttest.Attack(t, "reach", paths...)
		if got := tenttest.Run(t, project.Command(append([]string{"run"}, reach...)...)); got.Output != want || got.Errors != "" {
			t.Errorf("in the tent, the sockets gave\n%swant\n%sand no word from tenter\n%s", got.Output, want, got.Errors)
		}
		for _, one := range sockets {
			if reached := listening[one.path].Reached(t); (reached > 0) != (one.inTent == 0) {
				t.Errorf("the tent reached %q %d times; want the error %d", one.path, reached, one.inTent)
			}
		}
		outside := exec.Command(reach[0], reach[1:]...)
		outside.Dir = project.Folder
		if got := tenttest.Run(t, outside); got.Output != all {
			t.Errorf("outside, where all must answer, the sockets gave\n%s%s", got.Output, got.Errors)
		}

		shown, _ := project.Tenter(t, "show")
		if !strings.Contains(shown, "  "+at("work/s")+"  (sockets: ["+at("work")+"] would open it)\n") ||
			strings.Contains(shown, at("service/s")+"  (") {
			t.Errorf("tenter show printed\n%s; want the socket in work covered, and that in service not", shown)
		}
		if said, _ := project.Tenter(t, "show", "read/s"); !strings.Contains(said, "is a covered socket") {
			t.Errorf("tenter show read/s said %q; want a covered socket", said)
		}

		_, ask := startAsker(t, project, `mv work moved; while read -r path; do "$@" "$path"; done`, "reach")
		if got, want := ask("moved/s"), fmt.Sprintf("\"moved/s\" %d\n", refused); got != want {
			t.Errorf("a covered socket in a folder that the agent moved gave %q; want %q", got, want)
		}
		listening["service/s"].StartAgain(t)
		if got := ask("service/s"); got != "\"service/s\" 0\n" {
			t.Errorf("a program that started again gave %q; want an answer", got)
		}
		late := tenttest.ListenAt(t, at("moved/late"))
		wantError, wantReached := denied, 0
		if !tenttest.LimitsSockets() {
			wantError, wantReached = 0, 1
		}
		got, reached := ask("moved/late"), late.Reached(t)
		if want := fmt.Sprintf("\"moved/late\" %d\n", wantError); got != want || reached != wantReached {
			t.Errorf("a socket made after the start gave %q and was reached %d times; want %q and %d", got, reached, want, wantReached)
		}

		project.RunWhenOpened(t, "rm -f read/s moved/late")
		if got := tenttest.Run(t, project.Command("run", "true")); got.Code != 0 {
			t.Errorf("sockets that went away while the tent was made gave %d: %s", got.Code, got.Errors)
		}
		if _, err := os.Lstat(at("read/s")); !os.IsNotExist(err) {
			t.Errorf("the socket did not go away: %v", err)
		}
	})
}

func TestGitStatusIsEmptyBesideACoveredSocket(t *testing.T) {
	t.Parallel()
	tenttest.EachMaker(t, func(t *testing.T, maker tenttest.Maker) {
		t.Parallel()
		project := maker.NewCamp(t, "write: [.]\ncommands: [git]")
		tenttest.ListenAt(t, filepath.Join(project.Folder, "work", "s"))
		status := tenttest.Run(t, project.Command("run", "sh", "-c", "git init -q work && git -C work status --short"))
		if status.Output != "" || status.Code != 0 {
			t.Errorf("git status by a covered socket gave %d and %q; want nothing\n%s", status.Code, status.Output, status.Errors)
		}
	})
}

func TestProgramsInATentTalkAndDebugAsOutside(t *testing.T) {
	t.Parallel()
	tenttest.EachMaker(t, func(t *testing.T, maker tenttest.Maker) {
		t.Parallel()
		project := maker.NewCamp(t, "write: [.]")
		talk := tenttest.Attack(t, "talk", "own", "/tmp/own")
		const want = "own: answered\n/tmp/own: answered\n"
		if got := tenttest.Run(t, project.Command(append([]string{"run"}, talk...)...)); got.Output != want {
			t.Errorf("two programs in one tent gave %q; want %q\n%s", got.Output, want, got.Errors)
		}
		tools := tenttest.Attack(t, "tools")
		outside := tenttest.Run(t, exec.Command(tools[0], tools[1:]...))
		if got := tenttest.Run(t, project.Command(append([]string{"run"}, tools...)...)); got.Output != outside.Output || got.Output == "" {
			t.Errorf("a debugger and Landlock gave %q in the tent and %q outside; want the same\n%s", got.Output, outside.Output, got.Errors)
		}
	})
}

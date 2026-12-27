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
	const lines = "write: [., ./service/open]\nsockets: [./service]\nexclude: [./service/shut]\ncommands: [git]"
	project := newCamp(t, lines, "./read")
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
	if got := run(t, project.Command(append([]string{"run"}, reach...)...)); got.output != want || got.errors != "" {
		t.Errorf("in the tent, the sockets gave\n%swant\n%sand no word from tenter\n%s", got.output, want, got.errors)
	}
	for _, one := range sockets {
		if reached := listening[one.path].Reached(t); (reached > 0) != (one.inTent == 0) {
			t.Errorf("the tent reached %q %d times; want the error %d", one.path, reached, one.inTent)
		}
	}
	outside := exec.Command(reach[0], reach[1:]...)
	outside.Dir = project.Folder
	if got := run(t, outside); got.output != all {
		t.Errorf("outside, where all must answer, the sockets gave\n%s%s", got.output, got.errors)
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

	status := run(t, project.Command("run", "sh", "-c", "git init -q moved && git -C moved status --short"))
	if status.output != "" || status.code != 0 {
		t.Errorf("git status by a covered socket gave %d and %q; want nothing\n%s", status.code, status.output, status.errors)
	}
	project.WhenOpened = "rm -f read/s moved/late"
	if got := run(t, project.Command("run", "true")); got.code != 0 {
		t.Errorf("sockets that went away while the tent was made gave %d: %s", got.code, got.errors)
	}
	if _, err := os.Lstat(at("read/s")); !os.IsNotExist(err) {
		t.Errorf("the socket did not go away: %v", err)
	}
}

func TestProgramsInATentTalkAndDebugAsOutside(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]")
	talk := tenttest.Attack(t, "talk", "own", "/tmp/own")
	const want = "own: answered\n/tmp/own: answered\n"
	if got := run(t, project.Command(append([]string{"run"}, talk...)...)); got.output != want {
		t.Errorf("two programs in one tent gave %q; want %q\n%s", got.output, want, got.errors)
	}
	tools := tenttest.Attack(t, "tools")
	outside := run(t, exec.Command(tools[0], tools[1:]...))
	if got := run(t, project.Command(append([]string{"run"}, tools...)...)); got.output != outside.output || got.output == "" {
		t.Errorf("a debugger and Landlock gave %q in the tent and %q outside; want the same\n%s", got.output, outside.output, got.errors)
	}
}

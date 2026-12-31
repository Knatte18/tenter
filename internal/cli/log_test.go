// log_test.go tests that what tents ask for is in the log, whatever happens to the folder it lies in.

package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestLogTellsWhatTheTentsAskedFor(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\nnetwork: ['open.test:80']")
	routeToServer(t, project, "open.test", "23.1.2.3")
	tent, fetch := startFetcher(t, project)
	records := filepath.Join(project.Folder, ".tenter")
	// shows returns what a command prints, and fails the test when a part of want is missing.
	shows := func(when string, arguments []string, want ...string) string {
		t.Helper()
		printed, code := project.Tenter(t, arguments...)
		if code != 0 {
			t.Errorf("%s, tenter %v ended with %d: %s", when, arguments, code, printed)
		}
		for _, part := range want {
			if !strings.Contains(printed, part) {
				t.Errorf("%s, tenter %v printed\n%s; want it to hold %q", when, arguments, printed, part)
			}
		}
		if strings.Contains(printed, "  .  ") {
			t.Errorf("%s, tenter %v printed\n%s; want the name of the folder, and no .", when, arguments, printed)
		}
		return withSameTimes(printed)
	}
	inProject := func(script string) {
		t.Helper()
		command := exec.Command("sh", "-ec", script)
		command.Dir = project.Folder
		if got := tenttest.Run(t, command); got.Code != 0 {
			t.Fatalf("%s: %s", script, got.Errors)
		}
	}
	mustServe := func(when string) {
		t.Helper()
		if got := fetch("http://open.test/"); got != "200 \"served\"\n" {
			t.Errorf("%s, a request gave %s; want the answer of the server", when, got)
		}
	}
	log, refused := []string{"log"}, []string{"log", "--refused"}

	shows("before any request", log, "tenter: nothing is logged\n")
	shows("before any request", refused, "tenter: nothing is logged as refused\n")
	mustServe("at first")
	fetch("https://first.test/")
	const wantLog = "TIME                 FOLDER   ADDRESS       RESULT\n" +
		sameTime + "  project  open.test:80  let through\n" +
		sameTime + "  project  first.test    refused, not listed\n"
	if printed := shows("at first", log); printed != wantLog {
		t.Errorf("tenter log printed\n%s; want\n%s", printed, wantLog)
	}

	inProject("rm -r .tenter")
	fetch("https://second.test/")
	shows("after .tenter was removed", log, "second.test")
	if ignored, err := os.ReadFile(filepath.Join(records, ".gitignore")); err != nil || string(ignored) != "*\n" {
		t.Errorf("the new .tenter has the .gitignore %q, %v; want *", ignored, err)
	}

	inProject("rm -r .tenter && mkdir target && ln -s target .tenter")
	fetch("https://third.test/")
	mustServe("with a link for .tenter")
	shows("with a link for .tenter", log, "must be a folder, and not a link or a file: remove it")
	if left, err := os.ReadDir(filepath.Join(project.Folder, "target")); err != nil || len(left) > 0 {
		t.Errorf("the camp daemon wrote %v, %v through the link", left, err)
	}
	inProject("rm .tenter")
	fetch("https://fourth.test/")
	shows("after the link was removed", log, "without a line of their own: ", "1 refused, not listed\n", "fourth.test")

	inProject(`for log in .tenter/network-*.log; do rm "$log" && mkfifo "$log"; done`)
	fetch("https://fifth.test/")
	mustServe("with a pipe for the log")
	shows("with a pipe for the log", log, "must be an ordinary file: remove it")
	if faults, err := os.ReadFile(filepath.Join(records, "faults")); err != nil || !strings.Contains(string(faults), "must be an ordinary file: remove it") {
		t.Errorf("the file of faults holds %q, %v; want what to remove", faults, err)
	}
	inProject("rm .tenter/network-*.log")
	fetch("https://sixth.test/")
	fetch("https://seventh.test/")

	project.Write(t, "src/file", "")
	below := *project
	below.Folder = filepath.Join(project.Folder, "src")
	other, fetchOther := startFetcher(t, &below)
	// An answer shows that the tent is recorded.
	if got := fetchOther("http://open.test/"); got != "200 \"served\"\n" {
		t.Errorf("another tent got %s; want the answer of the server", got)
	}
	wantList := "PROGRAM  FOLDER       STARTED              PROCESS  WITHOUT\n" +
		fmt.Sprintf("sh       project      %s  %-7d  -\n", sameTime, tent.Process.Pid) +
		fmt.Sprintf("sh       project/src  %s  %-7d  -\n", sameTime, other.Process.Pid)
	if printed := shows("with a camp daemon", []string{"list"}); printed != wantList {
		t.Errorf("tenter list printed\n%s; want the oldest tent first, and no crash:\n%s", printed, wantList)
	}
	tenttest.CheckTentMaker(t, other.Process.Pid)
	project.KillProgram(t)
	if printed := shows("without a camp daemon", []string{"list"}, "has crashed"); !strings.HasSuffix(printed, "\n"+wantList) {
		t.Errorf("without a camp daemon, tenter list printed\n%s; want it to end with\n%s", printed, wantList)
	}
	shows("without a camp daemon", log, "  project      sixth.test    refused, not listed\n", "seventh.test",
		"  project/src  open.test:80  let through\n")
	want := ""
	for _, row := range [][3]string{
		{"ADDRESS", "RESULT", "OPENED BY"},
		{"sixth.test", "refused, not listed", "network: [sixth.test]"},
		{"seventh.test", "refused, not listed", "network: [seventh.test]"},
		{"-", "1 more refusals have no address in the log", "-"},
	} {
		want += fmt.Sprintf("%-12s  %-42s  %s\n", row[0], row[1], row[2])
	}
	if printed := shows("without a camp daemon", refused); printed != want {
		t.Errorf("tenter log --refused printed %q; want %q", printed, want)
	}
}

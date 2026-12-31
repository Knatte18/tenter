// maker_test.go tests what tenter up says when the machine makes no tents, or lacks the program tenter-proxy.
// It also tests what tenter tells about a tent that the program of an older version made.

package cli_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestUpSaysWhatTheMachineLacksToMakeTents(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	// The commands are for a machine that no test has, so only their text is tested.
	const forUbuntu = "this machine does not let bwrap make tents without sudo. On Ubuntu 24.04, an administrator allows it " +
		"once by turning on Ubuntu's own profile for bwrap, which the package apparmor-profiles holds: " +
		"sudo apt install apparmor-profiles && " +
		"sudo cp /usr/share/apparmor/extra-profiles/bwrap-userns-restrict /etc/apparmor.d/ && " +
		"sudo apparmor_parser -r /etc/apparmor.d/bwrap-userns-restrict"
	for number, tt := range []struct{ said, advice string }{
		{"bwrap: Unknown option --ro-bind-fd", "this bwrap lacks an option"},
		{"bwrap: setting up uid map: Permission denied", forUbuntu},
		{"bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted", forUbuntu},
		{"bwrap: Creating new namespace failed: nesting depth or /proc/sys/user/max_*_namespaces exceeded (ENOSPC)",
			"this machine has no namespace left for bwrap"},
	} {
		folder := filepath.Join(project.Machine, "bwrap-"+strconv.Itoa(number))
		writeProgram(t, filepath.Join(folder, "bwrap"), "echo '"+tt.said+"' >&2; exit 1")
		project.Variables = []string{"PATH=" + folder + ":" + tenttest.SearchPath()}
		mustRefuse(t, project, "bwrap could not make the tent: "+tt.said+": "+tt.advice, "up")
		if left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "try-*")); err != nil || len(left) > 0 {
			t.Errorf("tenter up left %v, %v of the tent that it tried; want nothing", left, err)
		}
	}
	project.Variables = []string{"PATH=" + t.TempDir()}
	mustRefuse(t, project, "tenter makes tents with bwrap, and no folder in PATH has it: install the package bubblewrap", "up")

	project.Variables = nil
	project.Write(t, "_tenter/policy.yaml", "path: ..\nread: [/proc]")
	const notTried = "tenter: warning: tenter has not tried whether this machine can make tents, since this policy gives none here: "
	if said := project.MustRun(t, "up"); !strings.Contains(said, notTried+project.Folder+"/_tenter/policy.yaml:2: /proc is a place") {
		t.Errorf("tenter up with a policy that gives no list said %q; want a warning with the line", said)
	}
	project.MustRun(t, "down")
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	missingProxy := filepath.Join(project.Machine, "tenter-proxy")
	project.CarryTrafficWith(t, missingProxy)
	mustRefuse(t, project, "tenter carries the network traffic of tents with "+missingProxy+", and there is no such file", "up")
}

func TestTentMadeByTheVersionBeforeEndsWithItsCodeAndItsNewNames(t *testing.T) {
	t.Parallel()
	examples, err := filepath.Abs(oldExamples)
	if err != nil {
		t.Fatal(err)
	}
	project := tenttest.NewCamp(t, "write: [.]")
	maker := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "maker"))
	// The stand-in does what is seen of such a program: it leaves its outcome, and becomes tenter with the lock still held.
	// script is what happens before that, where $folder is the folder of the tent.
	endAfter := func(script string) {
		t.Helper()
		standIn := filepath.Join(project.Machine, "stand-in")
		writeProgram(t, standIn, `test "$1" = make || exec '`+maker+`' "$@"
folder=$(dirname "$2")
`+script+`
for file in /proc/$$/fd/*; do
	case "$(readlink "$file")" in "$folder/lock" | "$folder/lock (deleted)") number=${file##*/} ;; esac
done
exec '`+strings.Join(project.Command("end-of-the-tent").Args, "' '")+`' "$folder" "$number" 7`)
		project.MakeTentsWith(t, standIn)
	}
	mustLeaveNoRecord := func() {
		t.Helper()
		left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "tents", "*"))
		if err != nil || len(left) > 0 {
			t.Errorf("the tent left %v, %v; want no record", left, err)
		}
	}

	made := filepath.Join(project.Folder, "new", ".git")
	leaveOutcome := "cp '" + filepath.Join(examples, "outcome.json") + `' "$folder/outcome"`
	leaveOldList := "base64 -d '" + filepath.Join(examples, "finished-list.base64") + `' > "$folder/list"`
	for _, tt := range []struct{ script, said string }{
		{"mkdir -p '" + made + "'\n" + leaveOutcome, made + " was not there when the tent started"},
		{leaveOldList + "\n" + leaveOutcome, "tenter: warning: tenter cannot look for new protected names and links, " +
			"since the list of the tent was written by another version of tenter: look yourself for new names such as .git"},
		{`echo { > "$folder/list"` + "\n" + leaveOutcome, "since the list of the tent is damaged: look yourself for new names such as .git"},
		{`rm -r "$folder"`, "since the record of the tent is gone: look yourself for new names such as .git"},
	} {
		endAfter(tt.script)
		got := tenttest.Run(t, project.Command("run", "true"))
		if got.Code != 7 || !strings.Contains(got.Errors, tt.said) {
			t.Errorf("the tent ended with %d and said %q; want 7 and %q", got.Code, got.Errors, tt.said)
		}
		mustLeaveNoRecord()
	}

	// The end of the tent catches signals before it reads the outcome, and here that is a pipe.
	waiting := filepath.Join(project.Machine, "waiting")
	endAfter(`mkfifo "$folder/outcome"; echo "$folder/outcome" > '` + waiting + `.new'; mv '` + waiting + `.new' '` + waiting + "'")
	for signal, name := range map[syscall.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT"} {
		run := project.Command("run", "true")
		var said bytes.Buffer
		run.Stdout, run.Stderr = &said, &said
		if err := run.Start(); err != nil {
			t.Fatal(err)
		}
		waitForFile(t, waiting)
		// This waits until the pipe is opened at the other end too.
		pipe, err := os.OpenFile(strings.TrimSpace(readFile(t, waiting)), os.O_WRONLY, 0)
		if err := errors.Join(err, os.Remove(waiting), run.Process.Signal(signal)); err != nil {
			t.Fatal(err)
		}
		_, err = pipe.WriteString(readFile(t, filepath.Join(examples, "outcome.json")))
		if err := errors.Join(err, pipe.Close()); err != nil {
			t.Error(err)
		}
		_ = run.Wait()
		want := "tenter: warning: the search for new protected names and links was cut off by a signal: " + name + "\n"
		if run.ProcessState.ExitCode() != 7 || said.String() != want {
			t.Errorf("tenter run ended with %v and said %q; want the program's own 7 and %q", run.ProcessState, said.String(), want)
		}
		mustLeaveNoRecord()
	}
}

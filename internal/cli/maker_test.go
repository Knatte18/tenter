// maker_test.go tests what tenter up says when the machine makes no tents, or lacks a program of tenter's own.
// It also tests what tenter tells about a tent that the program of an older version made.

package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestUpSaysWhatTheMachineLacksToMakeTents(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	old := filepath.Join(project.Machine, "old")
	writeProgram(t, filepath.Join(old, "bwrap"), "echo 'bwrap: Unknown option --ro-bind-fd' >&2; exit 1")
	project.Variables = []string{"PATH=" + old + ":" + tenttest.SearchPath()}
	const bwrapSaid = "bwrap could not make the tent: bwrap: Unknown option --ro-bind-fd: this bwrap lacks an option"
	mustRefuse(t, project, bwrapSaid, "up")
	if left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "try-*")); err != nil || len(left) > 0 {
		t.Errorf("tenter up left %v, %v of the tent that it tried; want nothing", left, err)
	}

	project.Variables = nil
	missingProxy := filepath.Join(project.Machine, "tenter-proxy")
	project.CarryTrafficWith(t, missingProxy)
	mustRefuse(t, project, "tenter carries the network traffic of tents with "+missingProxy+", and there is no such file", "up")
	missing := filepath.Join(project.Machine, "tenter-tent")
	project.MakeTentsWith(t, missing)
	mustRefuse(t, project, "tenter makes tents with "+missing+", and there is no such file", "up")
}

func TestTentMadeByTheVersionBeforeEndsWithItsCodeAndItsNewNames(t *testing.T) {
	t.Parallel()
	example, err := filepath.Abs(filepath.Join("..", "..", "examples", "v1.1.0", "outcome.json"))
	if err != nil {
		t.Fatal(err)
	}
	project := tenttest.NewCamp(t, "write: [.]")
	made := filepath.Join(project.Folder, "new", ".git")
	maker := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "maker"))
	standIn := filepath.Join(project.Machine, "stand-in")
	// The stand-in does what is seen of such a program: it leaves its outcome, and becomes tenter with the lock still held.
	writeProgram(t, standIn, `test "$1" = make || exec '`+maker+`' "$@"
folder=$(dirname "$2")
mkdir -p '`+made+`'
cp '`+example+`' "$folder/outcome"
for file in /proc/$$/fd/*; do
	test "$(readlink "$file")" != "$folder/lock" || number=${file##*/}
done
exec '`+strings.Join(project.Command("end-of-the-tent").Args, "' '")+`' "$folder" "$number" 7`)
	project.MakeTentsWith(t, standIn)

	got := tenttest.Run(t, project.Command("run", "true"))
	if want := made + " was not there when the tent started"; got.Code != 7 || !strings.Contains(got.Errors, want) {
		t.Errorf("the tent ended with %d and said %q; want 7 and %q", got.Code, got.Errors, want)
	}
}

// maker_test.go tests what tenter up says when the machine makes no tents,
// and that the tests see which program made a tent.

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestUpSaysWhatIsMissingWhenBwrapFails(t *testing.T) {
	t.Parallel()
	tenttest.EachMaker(t, func(t *testing.T, maker tenttest.Maker) {
		t.Parallel()
		project := maker.NewProject(t)
		project.Write(t, "_tenter/policy.yaml", "path: ..")
		old := filepath.Join(project.Machine, "old")
		writeProgram(t, filepath.Join(old, "bwrap"), "echo 'bwrap: Unknown option --ro-bind-fd' >&2; exit 1")
		project.Variables = []string{"PATH=" + old + ":" + tenttest.SearchPath()}
		const bwrapSaid = "bwrap could not make the tent: bwrap: Unknown option --ro-bind-fd: this bwrap lacks an option"
		mustRefuse(t, project, bwrapSaid, "up")
		if left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "try-*")); err != nil || len(left) > 0 {
			t.Errorf("tenter up left %v, %v of the tent that it tried; want nothing", left, err)
		}
	})
}

func TestTentOfTheGoCodeIsSeenWhereTheRustProgramIsWanted(t *testing.T) {
	t.Parallel()
	project := tenttest.RustMaker(t).NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	project.MustRun(t, "up")
	if err := os.Remove(filepath.Join(project.Machine, "tent-maker")); err != nil {
		t.Fatal(err)
	}
	if said, code := project.Tenter(t, "up"); code != 125 || !strings.Contains(said, "the Go code made this tent") {
		t.Errorf("with a tent of the Go code, tenter up ended with %d and said %q; want it to fail for that reason", code, said)
	}
}

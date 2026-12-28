// maker_test.go tests what tenter up says when the machine makes no tents.

package cli_test

import (
	"path/filepath"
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
	missing := filepath.Join(project.Machine, "tenter-tent")
	project.MakeTentsWith(t, missing)
	mustRefuse(t, project, "tenter makes tents with "+missing+", and there is no such file", "up")
}

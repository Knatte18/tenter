// testmain_test.go runs the package's tests.
// A copy of the test binary run with the child variable set runs the child body it names instead.

package landlock_test

import (
	"os"
	"testing"
)

// childEnv names the variable that turns the test binary into the child-process body it names.
const childEnv = "TENTER_CHILD"

// childBodies holds the child-process bodies by name; a file only one platform compiles adds its own.
var childBodies = map[string]func() int{}

func TestMain(m *testing.M) {
	if body := childBodies[os.Getenv(childEnv)]; body != nil {
		os.Exit(body())
	}
	os.Exit(m.Run())
}

// nested.go decides whether a start is nested in another tenter start.

package approval

import (
	"os"
	"slices"
	"strings"
)

// uidMapPath is the file the kernel shows the calling process's uid map in.
const uidMapPath = "/proc/self/uid_map"

// initialUIDMap is the fields of the initial user namespace's uid map, which maps every uid to itself.
var initialUIDMap = []string{"0", "0", "4294967295"}

// Nested reports whether the calling process runs nested in another tenter start.
// It does when the confinement probe, reached through commandPath, reports a tenter restriction.
// /proc/self/uid_map must then show a user namespace below the initial one.
// A probe that tells neither, or a map that cannot be read, answers false.
// Any user namespace below the initial one meets the second condition, so a true answer proves no outer tenter start.
func Nested(commandPath []string) bool {
	confined, err := Confined(commandPath)
	if err != nil || !confined {
		return false
	}
	uidMap, err := os.ReadFile(uidMapPath)
	return err == nil && belowInitialUserNamespace(string(uidMap))
}

// belowInitialUserNamespace reports whether uidMap, a uid_map file's content, is other than the initial namespace's map.
func belowInitialUserNamespace(uidMap string) bool {
	return !slices.Equal(strings.Fields(uidMap), initialUIDMap)
}

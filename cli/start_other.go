//go:build !linux

// start_other.go refuses a start on a platform without the namespaces tenter starts a program in.

package cli

import (
	"errors"

	"github.com/Knatte18/tenter/tenter"
)

// printForbiddenRenames does nothing: no start on this platform mounts anything, so none keeps a path from appearing.
func printForbiddenRenames([]tenter.ForbiddenPath, mountPoint) {}

// errNoNamespaces is the refusal of a start on a platform other than Linux.
var errNoNamespaces = errors.New("tenter: starting a confined program needs the namespaces of Linux")

// startConfined refuses with exitRefused, since tenter starts a confined program on Linux alone.
func startConfined(preparedStart, string, []string, confinement, mountPoint) (int, error) {
	return exitRefused, errNoNamespaces
}

// gitWatcher stands for tenter's end of the git check's watcher, which only Linux runs.
type gitWatcher struct{}

// runGitWatcher refuses with exitRefused, since the git check's watcher runs on Linux alone.
func runGitWatcher(at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

// runFreeze refuses with exitRefused, since the starts it freezes run on Linux alone.
func runFreeze(_ string, _ []string, at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

// runFreezeCommand refuses with exitRefused, since the freeze verb runs its command on Linux alone.
func runFreezeCommand(_ []string, at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

// runChild refuses with exitRefused, since tenter starts a confined program on Linux alone.
func runChild(_ []string, at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

// runNamespacesProbe refuses with exitRefused, since the namespaces are those of Linux.
func runNamespacesProbe(at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

// runConfinementProbe refuses with exitRefused, since the restriction is that of Linux.
func runConfinementProbe(at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

// runRestrictedChild refuses with exitRefused, since tenter starts a confined program on Linux alone.
func runRestrictedChild(_ confinement, at mountPoint) int {
	return fail(at, exitRefused, errNoNamespaces)
}

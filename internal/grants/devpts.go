// devpts.go decides whether a grant reaches the pseudo-terminals under /dev/pts.
// It refuses a grant on one entry under /dev/pts in every start,
// and a grant that reaches /dev/pts in a start that can show no private devpts instance.

package grants

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/landlock"
)

// devptsPath is where the devpts instance holding the pseudo-terminals is mounted.
const devptsPath = "/dev/pts"

// devptsMultiplexer is the name of a devpts instance's multiplexer node, whose open makes a new pseudo-terminal.
const devptsMultiplexer = "ptmx"

// devptsOpeningAccess holds the rights by which a process opens or drives a pseudo-terminal:
// reading a file, writing a file and ioctl on a device.
const devptsOpeningAccess = landlock.AccessReadFile | landlock.AccessWriteFile | landlock.AccessIoctlDev

// ReachesDevpts reports whether a grant with the Landlock rights access on path reaches /dev/pts.
// path carries every link resolved.
// It does when path lies at, beneath or above /dev/pts with access holding read-file, write-file or device ioctl.
// /dev/pts is compared with its own links resolved.
// A grant on the multiplexer /dev/pts/ptmx does not, since opening it makes a new pseudo-terminal and reaches no other.
// It fails when the links of /dev/pts cannot be resolved.
func ReachesDevpts(path string, access uint64) (bool, error) {
	devpts, err := resolveDevpts()
	if err != nil {
		return false, err
	}
	return reachesDevpts(path, access, devpts), nil
}

// reachesDevpts reports whether a grant on path with access reaches devpts, the resolved path of /dev/pts.
func reachesDevpts(path string, access uint64, devpts string) bool {
	if access&devptsOpeningAccess == 0 || path == filepath.Join(devpts, devptsMultiplexer) {
		return false
	}
	return liesAtOrBeneath(path, devpts) || liesAtOrBeneath(devpts, path)
}

// resolveDevpts answers /dev/pts with every link on its path resolved, as far as the path exists.
func resolveDevpts() (string, error) {
	devpts, err := resolveExistingLinks(devptsPath)
	if err != nil {
		return "", fmt.Errorf("tenter: resolve %s: %w", devptsPath, err)
	}
	return devpts, nil
}

// CheckDevptsEntries refuses a grant on one entry under /dev/pts other than the multiplexer /dev/pts/ptmx.
// Such an entry names a pseudo-terminal by its number, which the host reuses.
// It first compares each grant's path of grantList, as places expand it, with /dev/pts and its resolved form.
// That path is taken before glob matching and link resolution.
// So it refuses an entry that does not exist, and a pattern such as /dev/pts/*.
// It then refuses a grant of resolved, the grants resolved on the machine, whose path lies beneath the resolved /dev/pts.
func CheckDevptsEntries(grantList map[string]Grant, places GrantPlaces, resolved []PathGrant) error {
	devpts, err := resolveDevpts()
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(grantList)) {
		expanded, err := ExpandGrantPath(grantList[name].Path, places)
		if err != nil {
			return fmt.Errorf("tenter: the grant %s %w", name, err)
		}
		if isDevptsEntry(expanded, devptsPath) || isDevptsEntry(expanded, devpts) {
			return devptsEntryRefusal(name, "names", expanded)
		}
	}
	for _, grant := range resolved {
		if isDevptsEntry(grant.Path, devpts) {
			return devptsEntryRefusal(grant.Name, "resolves to", grant.Path)
		}
	}
	return nil
}

// isDevptsEntry reports whether path lies beneath root, a path of /dev/pts, and is not its multiplexer.
func isDevptsEntry(path, root string) bool {
	return path != root && liesAtOrBeneath(path, root) && path != filepath.Join(root, devptsMultiplexer)
}

// devptsEntryRefusal answers the refusal of the grant name, which relation path, an entry under /dev/pts.
func devptsEntryRefusal(name, relation, path string) error {
	return fmt.Errorf("tenter: the grant %s %s %s, one entry under %s, which names a pseudo-terminal by a number "+
		"the host reuses; way forward: drop the grant", name, relation, path, devptsPath)
}

// CheckDevptsWithoutNamespaces refuses a resolved grant that reaches /dev/pts, for a start without namespaces.
// A grant reaches it when its path lies at, beneath or above /dev/pts with read-file, write-file or device ioctl rights.
// /dev/pts is compared with its own links resolved.
// A grant on /dev/pts/ptmx does not reach it.
// Without a mount namespace no private devpts instance can be shown,
// and a rule on /dev/pts or above it covers every pseudo-terminal of the user.
func CheckDevptsWithoutNamespaces(resolved []PathGrant) error {
	devpts, err := resolveDevpts()
	if err != nil {
		return err
	}
	for _, grant := range resolved {
		if reachesDevpts(grant.Path, grant.Access, devpts) {
			return fmt.Errorf("tenter: the grant %s reaches %s, and a start without namespaces shows no private devpts "+
				"instance there, so the program could open every pseudo-terminal of the user; "+
				"way forward: drop the grant, or allow unprivileged user namespaces", grant.Name, devptsPath)
		}
	}
	return nil
}

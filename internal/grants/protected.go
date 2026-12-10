// protected.go is the covered-path check: it lists the files of a policy tenter trusts.
// It refuses a grant that lets the program write or remove one, or open one.
// A start that mounts read-only paths may lift the write and removal refusal for a file one of them covers.

package grants

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/proxy"
)

// ProtectedFile is a file tenter trusts and the program must not write or remove, such as the events file.
// Some such files, such as a lock file, the program must not open at all.
type ProtectedFile struct {
	// Name names the file in a refusal, such as `the events file`.
	Name string
	// Path is the file's path, which must exist, since the check resolves its links.
	Path string
	// AnyAccess refuses a grant that covers the file with any access, where a false value refuses write and removal alone.
	// A process that opens a lock file can hold its flock, which locks whatever mode the file was opened with.
	AnyAccess bool
	// RenamedByTenter marks a file tenter replaces by a rename while a start runs.
	// The rename would detach a read-only mount over the file, so such a mount lifts no refusal for it.
	RenamedByTenter bool
}

// ProtectedFiles answers the files of policy, loaded from the grants file at grantsPath, that a grant must not reach.
// The `~` of a path stands for the home directory places names.
// The program must not write or remove the grants file, the events file or the daily state file.
// It must not write or remove a file holding a token a trusted route accepts either.
// It must not open the daily lock file, the unix socket's lock file or a trusted route's credential file at all.
func ProtectedFiles(policy Policy, grantsPath string, places GrantPlaces) ([]ProtectedFile, error) {
	files := []ProtectedFile{{Name: "the grants file", Path: grantsPath}}
	proxyPolicy := policy.Network.Proxy
	if proxyPolicy == nil {
		return files, nil
	}
	listed := []ProtectedFile{{Name: "the events file", Path: proxyPolicy.Events}}
	if daily := proxyPolicy.Untrusted.Daily; daily != nil {
		listed = append(listed,
			ProtectedFile{Name: "the daily state file", Path: daily.State, RenamedByTenter: true},
			ProtectedFile{Name: "the daily lock file", Path: proxy.DailyLockPath(daily.State), AnyAccess: true})
	}
	if proxyPolicy.UnixSocket != "" {
		listed = append(listed, ProtectedFile{
			Name: "the unix socket's lock file", Path: proxy.UnixLockPath(proxyPolicy.UnixSocket), AnyAccess: true,
		})
	}
	for _, name := range slices.Sorted(maps.Keys(proxyPolicy.Trusted)) {
		route := proxyPolicy.Trusted[name]
		listed = append(listed, ProtectedFile{
			Name: "the credential file of the trusted route " + name, Path: route.Credential.File, AnyAccess: true,
		})
		for _, token := range route.AuthorizationTokens {
			listed = append(listed, ProtectedFile{Name: "a token file of the trusted route " + name, Path: token.File})
		}
	}
	for _, file := range listed {
		expanded, err := ExpandGrantPath(file.Path, places)
		if err != nil {
			return nil, fmt.Errorf("tenter: %s %w", file.Name, err)
		}
		file.Path = expanded
		files = append(files, file)
	}
	return files, nil
}

// CheckProtectedFiles refuses a resolved grant that covers one of files with write.
// It refuses a directory's grant that covers one with the right to remove files, as socket does.
// A removed events or state file loses what it recorded.
// It refuses a grant that covers a file whose AnyAccess is set with any access.
// A grant covers a file when the file, with every link of its path resolved, lies at or beneath the grant's path.
// A file the grant reaches through a hard link or a bind mount under another path is not seen.
// It fails for a file whose path does not resolve.
func CheckProtectedFiles(resolved []PathGrant, files []ProtectedFile) error {
	return CheckProtectedFilesUnderReadOnlyPaths(resolved, files, nil)
}

// CheckProtectedFilesUnderReadOnlyPaths refuses what CheckProtectedFiles refuses, for a start that mounts mounts.
// It lifts the write and removal refusal for a file that lies at or beneath a mount once its links are resolved.
// The refusal stays when a link on the file's path lies in a directory a write grant covers.
// The refusal stays for a file whose AnyAccess or RenamedByTenter is set.
// It holds only for a start that mounts mounts before the program starts.
func CheckProtectedFilesUnderReadOnlyPaths(resolved []PathGrant, files []ProtectedFile, mounts []ReadOnlyMount) error {
	for _, file := range files {
		absolute, err := filepath.Abs(file.Path)
		if err != nil {
			return fmt.Errorf("tenter: resolve %s %s: %w", file.Name, file.Path, err)
		}
		target, links, err := resolveLinks(absolute)
		if err != nil {
			return fmt.Errorf("tenter: resolve %s %s: %w", file.Name, file.Path, err)
		}
		keptReadOnly := !file.AnyAccess && !file.RenamedByTenter && liesUnderMount(target, mounts) &&
			!slices.ContainsFunc(links, func(link pathLink) bool {
				_, covered := writeGrantCovering(link.dir, resolved)
				return covered
			})
		for _, grant := range resolved {
			if !liesAtOrBeneath(target, grant.Path) {
				continue
			}
			if file.AnyAccess {
				return fmt.Errorf("tenter: the grant %s covers %s %s, so the program could open it",
					grant.Name, file.Name, file.Path)
			}
			if keptReadOnly {
				continue
			}
			if grant.Writes() {
				return fmt.Errorf("tenter: the grant %s covers %s %s with write, so the program could rewrite it",
					grant.Name, file.Name, file.Path)
			}
			if grant.Removes() {
				return fmt.Errorf("tenter: the grant %s covers %s %s with the right to remove files, so the program could remove it",
					grant.Name, file.Name, file.Path)
			}
		}
	}
	return nil
}

// liesUnderMount reports whether path, a clean absolute path, lies at or beneath one of mounts.
func liesUnderMount(path string, mounts []ReadOnlyMount) bool {
	return slices.ContainsFunc(mounts, func(mount ReadOnlyMount) bool { return liesAtOrBeneath(path, mount.Path) })
}

// liesAtOrBeneath reports whether path, a clean absolute path, is root or lies beneath it.
func liesAtOrBeneath(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

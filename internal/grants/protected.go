// protected.go is the covered-path check: it lists the files of a policy tenter trusts.
// It refuses a grant that lets the program write or remove one, or open one.
// A start that mounts read-only paths may lift the write and removal refusal for a file one of them covers.
// It also keeps the program's write and socket grants off the approval record:
// the approval store, the change log and staging directories beside it and the links on their paths.
// It keeps every grant off the store's lock file, and names those files.
// It also keeps write and socket grants off each config directory approved as standing.
// A read-only mount over such a directory lifts that refusal.

package grants

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/internal/proxy"
)

// approvalStoreBeneathHome is where the approval store lies beneath the user's home directory.
const approvalStoreBeneathHome = ".local/state/tenter/approved"

// approvalChangeLogName names the log of the changes standing approvals let starts through, which lies beside the store.
const approvalChangeLogName = "standing-changes.jsonl"

// ApprovalChangeLogPath answers the log of the changes standing approvals let starts through: a file beside store.
func ApprovalChangeLogPath(store string) string {
	return filepath.Join(filepath.Dir(store), approvalChangeLogName)
}

// ApprovalLockPath answers the file the writers of store lock, which lies beside store.
func ApprovalLockPath(store string) string {
	return store + ".lock"
}

// ApprovalStagingPrefix answers what the path of each directory a writer of store builds an entry in opens with.
// Such a directory lies beside store.
func ApprovalStagingPrefix(store string) string {
	return store + ".new-"
}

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

// ProtectedFiles answers the files of policy that a grant must not reach, none without a proxy.
// The `~` of a path stands for the home directory places names.
// The program must not write or remove the events file or the daily state file.
// It must not write or remove a file holding a token a trusted route accepts either.
// It must not open the daily lock file, the unix socket's lock file or a trusted route's credential file at all.
// A route without a credential has no credential file.
func ProtectedFiles(policy Policy, places GrantPlaces) ([]ProtectedFile, error) {
	proxyPolicy := policy.Network.Proxy
	if proxyPolicy == nil {
		return nil, nil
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
		if route.Credential.File != "" {
			listed = append(listed, ProtectedFile{
				Name: "the credential file of the trusted route " + name, Path: route.Credential.File, AnyAccess: true,
			})
		}
		for _, token := range route.AuthorizationTokens {
			listed = append(listed, ProtectedFile{Name: "a token file of the trusted route " + name, Path: token.File})
		}
	}
	files := make([]ProtectedFile, 0, len(listed))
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
// A grant of listing a directory alone does not count for a file beneath it, since listing opens no file.
// A grant covers a file when the file, with every link of its path resolved, lies at or beneath the grant's path.
// A file the grant reaches through a hard link or a bind mount under another path is not seen.
// It fails for a file whose path does not resolve.
func CheckProtectedFiles(resolved []PathGrant, files []ProtectedFile) error {
	return CheckProtectedFilesUnderReadOnlyPaths(resolved, files, nil)
}

// CheckProtectedFilesUnderReadOnlyPaths refuses what CheckProtectedFiles refuses, for a start that mounts mounts.
// It lifts the write and removal refusal for a file that lies at or beneath a mount once its links are resolved.
// The refusal stays when a link on the file's path lies in a directory a write or socket grant covers.
// The refusal stays for a file whose AnyAccess or RenamedByTenter is set.
// It holds only for a start that mounts mounts before the program starts.
func CheckProtectedFilesUnderReadOnlyPaths(resolved []PathGrant, files []ProtectedFile, mounts []ReadOnlyMount) error {
	for _, file := range files {
		absolute, err := filepath.Abs(file.Path)
		if err != nil {
			return fmt.Errorf("tenter: resolve %s %s: %w", file.Name, file.Path, err)
		}
		resolution, err := resolveLinks(absolute)
		if err != nil {
			return fmt.Errorf("tenter: resolve %s %s: %w", file.Name, file.Path, err)
		}
		target := resolution.target
		keptReadOnly := !file.AnyAccess && !file.RenamedByTenter && liesUnderMount(target, mounts) &&
			!slices.ContainsFunc(resolution.links, func(link pathLink) bool {
				_, covered := removingGrantCovering(link.dir, resolved)
				return covered
			})
		for _, grant := range resolved {
			if !liesAtOrBeneath(target, grant.Path) {
				continue
			}
			if file.AnyAccess {
				if grant.Access == landlock.AccessReadDir && target != grant.Path {
					continue
				}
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

// ApprovalStorePath answers the directory of the approval store: .local/state/tenter/approved under the user's home.
// The home directory is the one the password database gives the user, read with no environment variable.
func ApprovalStorePath() (string, error) {
	account, err := user.LookupId(fmt.Sprint(os.Getuid()))
	if err != nil {
		return "", fmt.Errorf("tenter: find the home directory in the password database: %w", err)
	}
	if !filepath.IsAbs(account.HomeDir) {
		return "", fmt.Errorf("tenter: the password database gives the home directory %q, which is no absolute path",
			account.HomeDir)
	}
	return filepath.Join(account.HomeDir, approvalStoreBeneathHome), nil
}

// CheckApprovalStore refuses a resolved grant that reaches the approval record of store, the approval store's directory.
// A grant with write or socket must not cover the store or the change log beside it.
// Nor may it lie inside the store or a directory beside it that a writer builds an entry in.
// No grant may cover the writers' lock file beside the store, since a process that opens it can hold its flock;
// a grant of listing a directory alone does not count for a file beneath it.
// No link on the path of the store or the change log may lie in a directory a write or socket grant covers.
// The program could replace such a link and keep approvals of its own where the next start reads them.
// None of these need exist: their links are resolved as far as their paths exist.
func CheckApprovalStore(resolved []PathGrant, store string) error {
	target, err := resolveRecordPath(resolved, "the approval store", store)
	if err != nil {
		return err
	}
	changeLog := ApprovalChangeLogPath(store)
	changeLogTarget, err := resolveRecordPath(resolved, "the standing change log", changeLog)
	if err != nil {
		return err
	}
	lock := ApprovalLockPath(store)
	lockTarget, err := resolveExistingLinks(lock)
	if err != nil {
		return fmt.Errorf("tenter: resolve the approval store's lock file %s: %w", lock, err)
	}
	parent, err := resolveExistingLinks(filepath.Dir(store))
	if err != nil {
		return fmt.Errorf("tenter: resolve the directory of the approval store %s: %w", store, err)
	}
	stagingPrefix := ApprovalStagingPrefix(filepath.Join(parent, filepath.Base(store)))
	for _, grant := range resolved {
		changes := grant.Writes() || grant.Access&landlock.AccessMakeSocket != 0
		listingBeneath := grant.Access == landlock.AccessReadDir && lockTarget != grant.Path
		switch {
		case changes && liesAtOrBeneath(target, grant.Path):
			return fmt.Errorf("tenter: the grant %s covers the approval store %s with write or socket, "+
				"so the program could rewrite an approval", grant.Name, store)
		case changes && liesAtOrBeneath(grant.Path, target):
			return fmt.Errorf("tenter: the grant %s lies inside the approval store %s with write or socket, "+
				"so the program could rewrite an approval", grant.Name, store)
		case changes && liesAtOrBeneath(changeLogTarget, grant.Path):
			return fmt.Errorf("tenter: the grant %s covers the standing change log %s with write or socket, "+
				"so the program could erase what standing approvals let through", grant.Name, changeLog)
		case changes && strings.HasPrefix(grant.Path, stagingPrefix):
			return fmt.Errorf("tenter: the grant %s lies inside a staging directory of the approval store %s "+
				"with write or socket, so the program could rewrite an approval", grant.Name, store)
		case !listingBeneath && liesAtOrBeneath(lockTarget, grant.Path):
			return fmt.Errorf("tenter: the grant %s covers the approval store's lock file %s, "+
				"so the program could hold the lock and block every approval", grant.Name, lock)
		}
	}
	return nil
}

// resolveRecordPath answers path, the path of name, a part of the approval record, with every link on it resolved.
// It refuses a link on the way that lies in a directory a write or socket grant of resolved covers.
func resolveRecordPath(resolved []PathGrant, name, path string) (string, error) {
	resolution, err := resolveLinks(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return "", fmt.Errorf("tenter: resolve %s %s: %w", name, path, err)
	}
	for _, link := range resolution.links {
		if grant, covered := removingGrantCovering(link.dir, resolved); covered {
			return "", fmt.Errorf("tenter: the path %s of %s passes through the link %s, which lies in a directory "+
				"the grant %s covers with write or socket; the program could replace the link and point the path elsewhere",
				path, name, link.path, grant.Name)
		}
	}
	return resolution.target, nil
}

// standingWayForward is the way past a grant that reaches a config directory approved as standing.
const standingWayForward = "so the program could change what a later start accepts unasked; " +
	"way forward: keep it read-only with a read_only entry at or above it, which a start with namespaces mounts, " +
	"or end its standing approval with tenter approve --revoke-standing"

// CheckStandingDirectories refuses a resolved grant with write or socket that covers one of dirs, or lies inside one.
// dirs are config directories approved as standing, whose changed files a later start accepts without a new approval.
// A directory that lies at or beneath one of mounts once its links are resolved is kept read-only, and refuses nothing.
// A directory need not exist: its links are resolved as far as its path exists.
func CheckStandingDirectories(resolved []PathGrant, dirs []string, mounts []ReadOnlyMount) error {
	for _, dir := range dirs {
		target, err := resolveExistingLinks(dir)
		if err != nil {
			return fmt.Errorf("tenter: resolve the standing config directory %s: %w", dir, err)
		}
		if liesUnderMount(target, mounts) {
			continue
		}
		for _, grant := range resolved {
			if !grant.Writes() && grant.Access&landlock.AccessMakeSocket == 0 {
				continue
			}
			if liesAtOrBeneath(target, grant.Path) {
				return fmt.Errorf("tenter: the grant %s covers the standing config directory %s with write or socket, %s",
					grant.Name, dir, standingWayForward)
			}
			if liesAtOrBeneath(grant.Path, target) {
				return fmt.Errorf("tenter: the grant %s lies inside the standing config directory %s with write or socket, %s",
					grant.Name, dir, standingWayForward)
			}
		}
	}
	return nil
}

// resolveExistingLinks answers path, an absolute path, with every link on the way resolved, a dangling one included.
// From the first name that does not exist, or lies below a name that is no directory, the rest is joined unresolved.
func resolveExistingLinks(path string) (string, error) {
	resolution, err := resolveLinks(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return resolution.target, nil
	}
	return resolution.target, err
}

// liesUnderMount reports whether path, a clean absolute path, lies at or beneath one of mounts.
func liesUnderMount(path string, mounts []ReadOnlyMount) bool {
	return slices.ContainsFunc(mounts, func(mount ReadOnlyMount) bool { return liesAtOrBeneath(path, mount.Path) })
}

// liesAtOrBeneath reports whether path, a clean absolute path, is root or lies beneath it.
func liesAtOrBeneath(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

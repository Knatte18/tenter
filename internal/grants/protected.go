// protected.go is the covered-path check: it refuses a grant that lets the program write or open a file tenter trusts.

package grants

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ProtectedFile is a file tenter trusts and the program must not write, such as the grants file or the events file.
// Some such files, such as a lock file, the program must not open at all.
type ProtectedFile struct {
	// Name names the file in a refusal, such as `the events file`.
	Name string
	// Path is the file's path, which must exist, since the check resolves its links.
	Path string
	// AnyAccess refuses a grant that covers the file with any access, where a false value refuses write alone.
	// A process that opens a lock file can hold its flock, which locks whatever mode the file was opened with.
	AnyAccess bool
}

// CheckProtectedFiles refuses a resolved grant that covers one of files with write.
// It refuses a grant that covers a file whose AnyAccess is set with any access.
// A grant covers a file when the file, with every link of its path resolved, lies at or beneath the grant's path.
// A file the grant reaches through a hard link or a bind mount under another path is not seen.
// It fails for a file whose path does not resolve.
func CheckProtectedFiles(resolved []PathGrant, files []ProtectedFile) error {
	for _, file := range files {
		absolute, err := filepath.Abs(file.Path)
		if err != nil {
			return fmt.Errorf("tenter: resolve %s %s: %w", file.Name, file.Path, err)
		}
		target, err := filepath.EvalSymlinks(absolute)
		if err != nil {
			return fmt.Errorf("tenter: resolve %s %s: %w", file.Name, file.Path, err)
		}
		for _, grant := range resolved {
			if !liesAtOrBeneath(target, grant.Path) {
				continue
			}
			if file.AnyAccess {
				return fmt.Errorf("tenter: the grant %s covers %s %s, so the program could open it",
					grant.Name, file.Name, file.Path)
			}
			if grant.Writes() {
				return fmt.Errorf("tenter: the grant %s covers %s %s with write, so the program could rewrite it",
					grant.Name, file.Name, file.Path)
			}
		}
	}
	return nil
}

// liesAtOrBeneath reports whether path, a clean absolute path, is root or lies beneath it.
func liesAtOrBeneath(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

// commit.go finds the commit that this program was built from.

package program

import (
	_ "embed"
	"runtime/debug"
	"strings"
)

// archivedCommit holds the commit in a source folder that git archive made, and what git was to fill in elsewhere.
//
//go:embed archived-commit
var archivedCommit string

// Commit returns the full name of the commit that this program was built from, and nothing when that is not known.
func Commit() string {
	// The build can name the commit of a repository further out that an archive was unpacked in.
	if archived := strings.TrimSpace(archivedCommit); !strings.HasPrefix(archived, "$") {
		return archived
	}
	built, isKnown := debug.ReadBuildInfo()
	if !isKnown {
		return ""
	}
	for _, setting := range built.Settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}
	return ""
}

// resolve.go resolves a grant list on the machine: it expands each path, matches its pattern and follows its links.
// It also builds the Landlock rules of the resolved path grants.

package grants

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/landlock"
)

// ResolvePathGrants resolves grants on this machine in the order of their names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches, in sorted order.
// A path that does not exist gets no grant, so a grant naming a file this machine lacks grants nothing.
// A grant carries the path with every symbolic link resolved, which is what its rule covers.
func ResolvePathGrants(grants map[string]Grant, places GrantPlaces) ([]PathGrant, error) {
	var resolved []PathGrant
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		grant := grants[name]
		path, err := ExpandGrantPath(grant.Path, places)
		if err != nil {
			return nil, fmt.Errorf("tenter: the grant %s %w", name, err)
		}
		matches := []string{path}
		if strings.Contains(filepath.Base(path), globMeta) {
			if matches, err = filepath.Glob(path); err != nil {
				return nil, fmt.Errorf("tenter: the grant %s holds no valid pattern: %w", name, err)
			}
		}
		for _, match := range matches {
			target, err := filepath.EvalSymlinks(match)
			if err != nil {
				continue
			}
			info, err := os.Stat(target)
			if err != nil {
				continue
			}
			resolved = append(resolved, PathGrant{
				Name:   name,
				Path:   target,
				Named:  match,
				Access: GrantAccess(grant.Access),
				Dir:    info.IsDir(),
			})
		}
	}
	return resolved, nil
}

// RulesFromPathGrants answers one Landlock rule per resolved path grant, in their order, labelled with the grant's name.
// A rule on a single file drops the rights Landlock refuses on a path that is not a directory.
// A single file left with no right, such as one granted socket alone, gets no rule.
func RulesFromPathGrants(grants []PathGrant) []landlock.Rule {
	rules := make([]landlock.Rule, 0, len(grants))
	for _, grant := range grants {
		access := grant.Access
		if !grant.Dir {
			access &^= landlock.AccessDirectoryOnly
		}
		// Landlock refuses a rule that grants no right.
		if access == 0 {
			continue
		}
		rules = append(rules, landlock.Rule{Path: grant.Path, Access: access, Source: grant.Name, Dir: grant.Dir})
	}
	return rules
}

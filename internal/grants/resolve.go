// resolve.go resolves a grant list on the machine: it expands each path, matches its pattern and follows its links.
// It also builds the Landlock rules of the resolved path grants.

package grants

import (
	"fmt"
	"io/fs"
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
// A grant with except on a directory resolves into one grant on each child the directory holds now.
// It leaves out the excepted names and every link, and adds a grant of listing alone on the directory.
// It refuses a grant with except on an existing path that is no directory, and on a directory it cannot list.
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
		access := GrantAccess(grant.Access)
		for _, match := range matches {
			target, err := filepath.EvalSymlinks(match)
			if err != nil {
				continue
			}
			info, err := os.Stat(target)
			if err != nil {
				continue
			}
			if len(grant.Except) == 0 {
				resolved = append(resolved, PathGrant{Name: name, Path: target, Named: match, Access: access, Dir: info.IsDir()})
				continue
			}
			if !info.IsDir() {
				return nil, fmt.Errorf("tenter: the grant %s sets except on %s, which is no directory; "+
					"except leaves out children of a directory", name, match)
			}
			children, err := resolveChildGrants(name, match, target, access, grant.Except)
			if err != nil {
				return nil, err
			}
			resolved = append(resolved, children...)
		}
	}
	return resolved, nil
}

// resolveChildGrants answers the grant name of access on the directory dir, found at named.
// It leaves out the children except names.
// Landlock grants a rule's rights on everything beneath its path,
// so each child dir holds now gets a grant of its own, and dir takes the right to list it alone, where access holds it.
// A child that is a link gets no grant, so its target stays out of reach unless another grant covers it,
// and a child made later gets none either.
func resolveChildGrants(name, named, dir string, access uint64, except []string) ([]PathGrant, error) {
	var resolved []PathGrant
	if listing := access & landlock.AccessReadDir; listing != 0 {
		resolved = append(resolved, PathGrant{Name: name, Path: dir, Named: named, Access: listing, Dir: true})
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("tenter: the grant %s sets except on %s, which tenter cannot list: %w", name, named, err)
	}
	for _, entry := range entries {
		if slices.Contains(except, entry.Name()) || entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		resolved = append(resolved, PathGrant{
			Name: name, Path: filepath.Join(dir, entry.Name()), Named: filepath.Join(named, entry.Name()),
			Access: access, Dir: entry.IsDir(), Listed: true,
		})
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
		rules = append(rules, landlock.Rule{
			Path: grant.Path, Access: access, Source: grant.Name, Dir: grant.Dir, Listed: grant.Listed,
		})
	}
	return rules
}

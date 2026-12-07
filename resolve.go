// resolve.go resolves a grant list on the machine: it expands each path, matches its pattern and follows its links.

package tenter

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ResolvePathGrants resolves grants on this machine in the order of their names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches, in sorted order.
// A path that does not exist gets no grant, so a default naming a file this machine lacks grants nothing.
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

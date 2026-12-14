// resolve.go resolves a grant list on the machine: it expands each path, matches its pattern and follows its links.
// It also builds the Landlock rules of the resolved path grants.

package grants

import (
	"errors"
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
// It leaves out the excepted names, every further name of an excepted file and every link.
// It adds a grant of listing alone on the directory.
// It refuses a grant with except on an existing path that is no directory, and on a directory it cannot list.
// It refuses a grant whose path passes through a link lying in a directory a write or socket grant covers:
// a program under that grant could remove or replace the link, and the next start would follow the path elsewhere.
func ResolvePathGrants(grants map[string]Grant, places GrantPlaces) ([]PathGrant, error) {
	var resolved []PathGrant
	var linked []linkedMatch
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		grant := grants[name]
		path, err := ExpandGrantPath(grant.Path, places)
		if err != nil {
			return nil, fmt.Errorf("tenter: the grant %s %w", name, err)
		}
		matches := []string{path}
		if strings.Contains(filepath.Base(path), globMeta) {
			if matches, err = matchPattern(path); err != nil {
				return nil, fmt.Errorf("tenter: the grant %s holds no valid pattern: %w", name, err)
			}
		}
		access := GrantAccess(grant.Access)
		for _, match := range matches {
			resolution, err := resolveLinks(match)
			if err != nil {
				continue
			}
			target := resolution.target
			info, err := os.Lstat(target)
			if err != nil {
				continue
			}
			if len(resolution.links) > 0 {
				linked = append(linked, linkedMatch{grant: name, match: match, links: resolution.links})
			}
			if len(grant.Except) == 0 {
				resolved = append(resolved, PathGrant{
					Name: name, Path: target, Named: match, Access: access, Dir: info.IsDir(), Identity: fileIdentity(info),
				})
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
	// The check runs over every resolved grant, since any of them may cover a link another one passes through.
	for _, passed := range linked {
		for _, link := range passed.links {
			if covering, covered := removingGrantCovering(link.dir, resolved); covered {
				return nil, fmt.Errorf("tenter: the grant %s reaches %s through the link %s, "+
					"which lies in a directory the grant %s covers with write or socket; "+
					"the program could replace the link and point the grant elsewhere",
					passed.grant, passed.match, link.path, covering.Name)
			}
		}
	}
	return resolved, nil
}

// matchPattern answers the paths pattern, whose last element holds a `*`, matches, as filepath.Glob does.
// A directory replaced by a fifo while its names are read matches nothing, where an open of the fifo waits for a writer.
// That holds for a pattern whose directory holds no magic character of its own.
func matchPattern(pattern string) ([]string, error) {
	dir, name := filepath.Split(pattern)
	// A second separator survives the cleaning of the directory, and a path ending in one opens as a directory alone.
	// A directory with magic characters is itself expanded, which the separator would leave with no match.
	if !strings.ContainsAny(dir, `*?[\`) {
		dir += string(filepath.Separator)
	}
	return filepath.Glob(dir + name)
}

// linkedMatch is one path of a grant that passes through links.
type linkedMatch struct {
	// grant is the grant's name, and match the path as the grant names it.
	grant, match string
	links        []pathLink
}

// resolveChildGrants answers the grant name of access on the directory dir, found at named.
// It leaves out the children except names.
// It also leaves out every child that is the same file as one of them, such as a hard link to an excepted file.
// Landlock grants a rule's rights on everything beneath its path,
// so each child dir holds now gets a grant of its own, and dir takes the right to list it alone, where access holds it.
// A child that is a link gets no grant, so its target stays out of reach unless another grant covers it,
// and a child made later gets none either.
func resolveChildGrants(name, named, dir string, access uint64, except []string) ([]PathGrant, error) {
	var resolved []PathGrant
	if listing := access & landlock.AccessReadDir; listing != 0 {
		resolved = append(resolved, PathGrant{Name: name, Path: dir, Named: named, Access: listing, Dir: true})
	}
	// One handle answers the excepted files, the listing and each child, so no swap of dir between them mixes two trees.
	// A handle on a directory swapped in for dir holds other files, and their identities match nothing at dir's paths.
	// The trailing separator fails the open on anything but a directory, where an open of a fifo waits for a writer.
	root, err := os.OpenRoot(dir + string(filepath.Separator))
	if err != nil {
		return nil, fmt.Errorf("tenter: the grant %s sets except on %s, which tenter cannot list: %w", name, named, err)
	}
	defer root.Close()
	// The excepted files are read before the listing, so one renamed over a child afterwards is still told apart.
	var excepted []fs.FileInfo
	for _, child := range except {
		info, err := root.Lstat(child)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: the grant %s sets except on %s, whose child %s tenter cannot read: %w",
				name, named, child, err)
		}
		excepted = append(excepted, info)
	}
	entries, err := listRoot(root)
	if err != nil {
		return nil, fmt.Errorf("tenter: the grant %s sets except on %s, which tenter cannot list: %w", name, named, err)
	}
	for _, entry := range entries {
		if slices.Contains(except, entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		// One read gives both the child's type and its identity, so the two describe one file.
		info, err := root.Lstat(entry.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: the grant %s sets except on %s, whose child %s tenter cannot read: %w",
				name, named, entry.Name(), err)
		}
		sameAsExcepted := func(other fs.FileInfo) bool { return os.SameFile(info, other) }
		if info.Mode()&fs.ModeSymlink != 0 || slices.ContainsFunc(excepted, sameAsExcepted) {
			continue
		}
		resolved = append(resolved, PathGrant{
			Name: name, Path: path, Named: filepath.Join(named, entry.Name()),
			Access: access, Dir: info.IsDir(), Listed: true, Identity: fileIdentity(info),
		})
	}
	return resolved, nil
}

// listRoot answers the entries of the directory root holds, sorted by name.
func listRoot(root *os.Root) ([]os.DirEntry, error) {
	listing, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer listing.Close()
	entries, err := listing.ReadDir(-1)
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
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
			NoLinks: true, Identity: grant.Identity,
		})
	}
	return rules
}

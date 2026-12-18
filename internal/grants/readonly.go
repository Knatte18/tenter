// readonly.go holds a grants file's read_only section: its entries, their checks and their resolution on the machine.
// Resolving the entries yields what a start mounts and watches:
// the read-only mounts, the pins on the directories above them and the missing paths kept from appearing.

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
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/tenter/internal/landlock"
)

// The values a read-only path's missing takes.
const (
	// MissingRefuse refuses a start whose read-only path does not exist, or whose pattern matches nothing.
	MissingRefuse = "refuse"
	// MissingSkip starts without a read-only path that does not exist, or whose pattern matches nothing.
	MissingSkip = "skip"
	// MissingForbid keeps a read-only path that does not exist at the start from appearing while the start runs.
	// The start ends at its appearance, and the appeared entry is renamed aside once no confined process remains.
	MissingForbid = "forbid"
)

// missingValues lists the values missing takes, for a refusal to name.
const missingValues = "[" + MissingForbid + " " + MissingRefuse + " " + MissingSkip + "]"

// ReadOnlyTypeFile is the one value a read-only path's type takes.
// Under it the entry covers its path only where it is a regular file.
const ReadOnlyTypeFile = "file"

// readOnlyKeys lists the keys an entry of the read_only section takes, for a refusal to name.
var readOnlyKeys = []string{"missing", "path", "type"}

// maxLinks bounds the symbolic links one path's resolution follows, as the kernel's limit on a lookup does.
const maxLinks = 40

// ReadOnlyPath is an entry of a grants file's read_only section: a path that stays read-only inside a start.
// An entry grants nothing: the program reaches the path only through a grant that covers it.
type ReadOnlyPath struct {
	// Path is the path that stays read-only.
	// It is absolute, or opens with `~` or a declared placeholder `${<name>}`, and a `*` in its last element matches files.
	Path string `yaml:"path"`
	// Missing is MissingRefuse, MissingSkip or MissingForbid; empty stands for MissingRefuse.
	Missing string `yaml:"missing"`
	// Type is ReadOnlyTypeFile, or empty for a path of any type.
	// Under ReadOnlyTypeFile an existing path that is no regular file skips the entry without a line.
	Type string `yaml:"type"`
}

// ReadOnlyMount is a read-only path resolved on the machine: one existing path a start mounts read-only.
type ReadOnlyMount struct {
	// Name is the name of the read_only entry the path comes from.
	Name string
	// Path is the absolute path with every symbolic link resolved, where the mount sits.
	Path string
}

// SkippedReadOnlyPath is a path of a read_only entry that a start mounts nothing on, so nothing keeps it read-only.
type SkippedReadOnlyPath struct {
	// Name is the entry's name.
	Name string
	// Path is the entry's path with its `~` expanded, or one existing path of it with every symbolic link resolved.
	Path string
}

// ForbiddenPath is the element of one or more entries under MissingForbid whose paths do not exist at the start.
// The element is the first name on the way to such a path that does not exist, every link before it resolved.
// The path above it, its nearest existing ancestor, is pinned.
type ForbiddenPath struct {
	// Element is the absolute path of the element.
	Element string
	// Names are the names of the entries that forbid the element, sorted.
	Names []string
	// Watched reports whether the start watches the element's directory for the element appearing.
	// It holds where that directory is a directory a write or socket grant covers;
	// the mount level keeps every other directory read-only, and a file above the element keeps it from existing.
	Watched bool
}

// ReadOnlyPlan is what a start mounts and watches to keep its read-only paths in place.
type ReadOnlyPlan struct {
	// Mounts are the read-only mounts, outermost first, each path once.
	Mounts []ReadOnlyMount
	// Pins are the paths a start bind-mounts over themselves, outermost first, each once.
	// No process of the start can rename a pin, remove it or rename over it.
	// Each directory above a mount that lies in a directory a write grant covers is a pin.
	// So is the nearest existing ancestor of each forbidden element, a file included.
	// So is each directory above that ancestor that lies in a directory a write grant covers.
	Pins []string
	// Skipped are the entries under MissingSkip that matched no existing path, in the order of their names.
	// Each holds the entry's path.
	Skipped []SkippedReadOnlyPath
	// SkippedByType are the existing paths that entries of ReadOnlyTypeFile skipped as no regular file.
	// They come in the order of the entries' names.
	// Each holds the resolved path, which a start reads again before its program runs.
	SkippedByType []SkippedReadOnlyPath
	// Forbidden are the elements the entries under MissingForbid keep from appearing, sorted by element, each once.
	Forbidden []ForbiddenPath
}

// decodeReadOnlyPath decodes node, one entry of the read_only section, and checks it against declared placeholders.
// An entry or a key written as a YAML alias stands for the node its anchor marks.
// It refuses a node that is no mapping and a key other than path, missing and type.
// It refuses an entry checkReadOnlyPath refuses.
func decodeReadOnlyPath(node yaml.Node, declared map[string]Placeholder) (ReadOnlyPath, error) {
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	if node.Kind != yaml.MappingNode {
		return ReadOnlyPath{}, fmt.Errorf("is no mapping; an entry takes the keys %s", readOnlyKeys)
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if !slices.Contains(readOnlyKeys, key.Value) {
			return ReadOnlyPath{}, fmt.Errorf("holds the key %q; an entry takes the keys %s alone", key.Value, readOnlyKeys)
		}
	}
	var entry ReadOnlyPath
	if err := node.Decode(&entry); err != nil {
		return ReadOnlyPath{}, err
	}
	return entry, checkReadOnlyPath(entry, declared)
}

// checkReadOnlyPath refuses an entry without a path, or with a path checkGrantPath refuses against declared.
// It refuses a missing value it does not take, and a type other than file.
// It refuses missing: forbid on a path holding a `*`, since a pattern names no single path to keep from appearing.
func checkReadOnlyPath(entry ReadOnlyPath, declared map[string]Placeholder) error {
	if entry.Path == "" {
		return errors.New("sets no path")
	}
	if err := checkGrantPath(entry.Path, declared); err != nil {
		return err
	}
	switch entry.Missing {
	case "", MissingRefuse, MissingSkip:
	case MissingForbid:
		if strings.Contains(entry.Path, globMeta) {
			return fmt.Errorf("sets missing: forbid on the path %q, which holds a *; forbid keeps one literal path from appearing",
				entry.Path)
		}
	default:
		return fmt.Errorf("sets missing to %q; must be one of %s", entry.Missing, missingValues)
	}
	if entry.Type != "" && entry.Type != ReadOnlyTypeFile {
		return fmt.Errorf("sets type to %q; must be %s", entry.Type, ReadOnlyTypeFile)
	}
	return nil
}

// ResolveReadOnlyPaths resolves entries on this machine against resolved, the resolved grants of the same file.
// It takes entries in the order of their names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches; a name created later is not covered.
// A path that matches no existing path refuses under MissingRefuse, and is skipped under MissingSkip.
// Under MissingForbid such a path yields its element, which entries sharing it share.
// An entry of ReadOnlyTypeFile whose existing path is no regular file yields no mount, and the path in SkippedByType.
// The mount sits on the path with every symbolic link resolved.
// It refuses a path that passes through a link lying in a directory a write or socket grant covers.
// The program could replace or remove that link and leave the mount on its old target, or the element on another path.
// A path missing under MissingRefuse or MissingSkip is not checked for such a link.
// Each directory above a mount that lies in a directory a write grant covers is a pin.
// So is a forbidden element's nearest existing ancestor, and each directory above it lying in such a directory.
// A directory a write grant covers is the grant's resolved path, or lies beneath it, with its own links resolved.
// readable holds the paths a start reads beside its grants, every link resolved.
// A forbidden element in the tmpfs of a place of private, beneath no bind of it, is dropped.
// It yields no element and no pin, since a name made there never reaches the host.
// The binds are the grants, the read-only mounts and the paths of readable.
func ResolveReadOnlyPaths(
	entries map[string]ReadOnlyPath, places GrantPlaces, resolved []PathGrant, private []PrivatePlace, readable []string,
) (ReadOnlyPlan, error) {
	var plan ReadOnlyPlan
	mounted := map[string]bool{}
	pinned := map[string]bool{}
	forbidden := map[string]*ForbiddenPath{}
	pinAbove := func(path string) {
		for ancestor := filepath.Dir(path); ancestor != filepath.Dir(ancestor); ancestor = filepath.Dir(ancestor) {
			if _, covered := writeGrantCovering(filepath.Dir(ancestor), resolved); covered {
				pinned[ancestor] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		entry := entries[name]
		path, err := ExpandGrantPath(entry.Path, places)
		if err != nil {
			return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s %w", name, err)
		}
		matches := []string{path}
		if strings.Contains(filepath.Base(path), globMeta) {
			if matches, err = MatchPattern(path); err != nil {
				return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s holds no valid pattern: %w", name, err)
			}
		}
		var targets []string
		skippedByType := false
		for _, match := range matches {
			resolution, err := resolveLinks(match)
			// A path through a name that is no directory does not exist either.
			missing := errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
			if err != nil && !missing {
				return ReadOnlyPlan{}, fmt.Errorf("tenter: resolve the read-only path %s %s: %w", name, match, err)
			}
			if missing && entry.Missing != MissingForbid {
				continue
			}
			for _, link := range resolution.links {
				if grant, covered := removingGrantCovering(link.dir, resolved); covered {
					return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s reaches %s through the link %s, "+
						"which lies in a directory the grant %s covers with write or socket; "+
						"the program could replace the link and point the path elsewhere", name, match, link.path, grant.Name)
				}
			}
			if missing {
				element := resolution.missing
				found := forbidden[element]
				if found == nil {
					// Below a name that is no directory the element cannot appear while that name stays pinned.
					found = &ForbiddenPath{
						Element: element,
						Watched: !errors.Is(err, syscall.ENOTDIR) && changingGrantCovers(filepath.Dir(element), resolved),
					}
					forbidden[element] = found
				}
				found.Names = append(found.Names, name)
				continue
			}
			if entry.Type == ReadOnlyTypeFile {
				regular, err := isRegularFileFollowingNoLink(resolution.target)
				// The target held no link and lay below directories when it was resolved.
				if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
					return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s %s changed while it was resolved: %w; "+
						"start again", name, match, err)
				}
				if err != nil {
					return ReadOnlyPlan{}, fmt.Errorf("tenter: resolve the read-only path %s %s: %w", name, match, err)
				}
				if !regular {
					skippedByType = true
					plan.SkippedByType = append(plan.SkippedByType, SkippedReadOnlyPath{Name: name, Path: resolution.target})
					continue
				}
			}
			targets = append(targets, resolution.target)
		}
		if len(targets) == 0 && !skippedByType && entry.Missing != MissingForbid {
			if entry.Missing == MissingSkip {
				plan.Skipped = append(plan.Skipped, SkippedReadOnlyPath{Name: name, Path: path})
				continue
			}
			return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s names %s, which matches no existing path; "+
				"set missing: skip on the entry to start without it", name, path)
		}
		for _, target := range targets {
			if !mounted[target] {
				mounted[target] = true
				plan.Mounts = append(plan.Mounts, ReadOnlyMount{Name: name, Path: target})
			}
			pinAbove(target)
		}
	}
	// Whether a private place drops an element turns on the mounts, which are known once every entry is resolved.
	for element := range forbidden {
		if dropsForbiddenElement(element, private, resolved, plan.Mounts, readable) {
			delete(forbidden, element)
			continue
		}
		ancestor := filepath.Dir(element)
		pinned[ancestor] = true
		pinAbove(ancestor)
	}
	// A path sorts after every directory above it, so sorting puts the outermost first.
	slices.SortFunc(plan.Mounts, func(a, b ReadOnlyMount) int { return strings.Compare(a.Path, b.Path) })
	plan.Pins = slices.Sorted(maps.Keys(pinned))
	for _, element := range slices.Sorted(maps.Keys(forbidden)) {
		plan.Forbidden = append(plan.Forbidden, *forbidden[element])
	}
	return plan, nil
}

// pathLink is a symbolic link met on the way to a path's target.
type pathLink struct {
	// path is the link's own path, every link before it resolved.
	path string
	// dir is the directory the link lies in, with every link resolved.
	dir string
}

// linkResolution is a path resolved as far as it exists.
type linkResolution struct {
	// target is the path with every symbolic link on the way resolved.
	// From the first name that does not exist, or lies below a name that is no directory, the rest is joined unresolved.
	target string
	// links are the links met on the way, in order.
	links []pathLink
	// missing is that first name with every link before it resolved, or empty for a path that exists.
	missing string
}

// resolveLinks resolves path, an absolute path, following every symbolic link on the way.
// It fails as os.Lstat fails for a name on the way.
// A name that does not exist fails matching fs.ErrNotExist, and one below a name that is no directory syscall.ENOTDIR.
// Such a failure also answers the resolution up to that name, with the name as missing.
// It fails after maxLinks links.
func resolveLinks(path string) (linkResolution, error) {
	resolved := "/"
	rest := strings.Split(path, "/")
	var links []pathLink
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, name)
		info, err := os.Lstat(next)
		if err != nil {
			return linkResolution{target: filepath.Join(append([]string{next}, rest...)...), links: links, missing: next}, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			resolved = next
			continue
		}
		if len(links) == maxLinks {
			return linkResolution{}, fmt.Errorf("resolve %s: more than %d symbolic links", path, maxLinks)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return linkResolution{}, err
		}
		links = append(links, pathLink{path: next, dir: resolved})
		if filepath.IsAbs(target) {
			resolved = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return linkResolution{target: resolved, links: links}, nil
}

// writeGrantCovering answers a grant of resolved that writes and whose path is dir or lies above it.
// dir is a directory with every link resolved.
func writeGrantCovering(dir string, resolved []PathGrant) (PathGrant, bool) {
	for _, grant := range resolved {
		if grant.Writes() && liesAtOrBeneath(dir, grant.Path) {
			return grant, true
		}
	}
	return PathGrant{}, false
}

// removingGrantCovering answers a grant of resolved that removes files and whose path is dir or lies above it.
// Write and socket grants remove files.
// Under such a grant a program can remove a link lying in dir and put another entry in its place.
// dir is a directory with every link resolved.
func removingGrantCovering(dir string, resolved []PathGrant) (PathGrant, bool) {
	for _, grant := range resolved {
		if grant.Removes() && liesAtOrBeneath(dir, grant.Path) {
			return grant, true
		}
	}
	return PathGrant{}, false
}

// changingGrantCovers reports whether a grant of resolved that changes files, as write and socket do, covers dir.
// Such a grant covers dir when its path is dir or lies above it.
// dir is a directory with every link resolved.
func changingGrantCovers(dir string, resolved []PathGrant) bool {
	return slices.ContainsFunc(resolved, func(grant PathGrant) bool {
		return grant.Access&landlock.AccessModifying != 0 && liesAtOrBeneath(dir, grant.Path)
	})
}

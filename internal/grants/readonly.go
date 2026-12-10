// readonly.go holds a grants file's read_only section: its entries, their checks and their resolution on the machine.
// Resolving the entries yields what a start mounts: the read-only mounts and the pins on the directories above them.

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
)

// The values a read-only path's missing takes.
const (
	// MissingRefuse refuses a start whose read-only path does not exist, or whose pattern matches nothing.
	MissingRefuse = "refuse"
	// MissingSkip starts without a read-only path that does not exist, or whose pattern matches nothing.
	MissingSkip = "skip"
)

// missingValues lists the values missing takes, for a refusal to name.
const missingValues = "[" + MissingRefuse + " " + MissingSkip + "]"

// readOnlyKeys lists the keys an entry of the read_only section takes, for a refusal to name.
var readOnlyKeys = []string{"missing", "path"}

// maxLinks bounds the symbolic links one path's resolution follows, as the kernel's limit on a lookup does.
const maxLinks = 40

// ReadOnlyPath is an entry of a grants file's read_only section: a path that stays read-only inside a start.
// An entry grants nothing: the program reaches the path only through a grant that covers it.
type ReadOnlyPath struct {
	// Path is the path that stays read-only.
	// It is absolute, or opens with `~` or a declared placeholder `${<name>}`, and a `*` in its last element matches files.
	Path string `yaml:"path"`
	// Missing is MissingRefuse or MissingSkip; empty stands for MissingRefuse.
	Missing string `yaml:"missing"`
}

// ReadOnlyMount is a read-only path resolved on the machine: one existing path a start mounts read-only.
type ReadOnlyMount struct {
	// Name is the name of the read_only entry the path comes from.
	Name string
	// Path is the absolute path with every symbolic link resolved, where the mount sits.
	Path string
}

// SkippedReadOnlyPath is an entry under MissingSkip whose path matched no existing path, so nothing keeps it read-only.
type SkippedReadOnlyPath struct {
	// Name is the entry's name.
	Name string
	// Path is the entry's path with its `~` expanded.
	Path string
}

// ReadOnlyPlan is what a start mounts to keep its read-only paths in place.
type ReadOnlyPlan struct {
	// Mounts are the read-only mounts, outermost first, each path once.
	Mounts []ReadOnlyMount
	// Pins are the directories above a mount that lie in a directory a write grant covers, outermost first, each once.
	// A start bind-mounts each over itself, so no process of the start can rename it, remove it or rename over it.
	Pins []string
	// Skipped are the entries under MissingSkip that matched no existing path, in the order of their names.
	Skipped []SkippedReadOnlyPath
}

// decodeReadOnlyPath decodes node, one entry of the read_only section, and checks it against declared placeholders.
// It refuses a node that is no mapping and a key other than path and missing.
// It refuses an entry checkReadOnlyPath refuses.
func decodeReadOnlyPath(node yaml.Node, declared map[string]Placeholder) (ReadOnlyPath, error) {
	if node.Kind != yaml.MappingNode {
		return ReadOnlyPath{}, fmt.Errorf("is no mapping; an entry takes the keys %s", readOnlyKeys)
	}
	for i := 0; i < len(node.Content); i += 2 {
		if key := node.Content[i].Value; !slices.Contains(readOnlyKeys, key) {
			return ReadOnlyPath{}, fmt.Errorf("holds the key %q; an entry takes the keys %s alone", key, readOnlyKeys)
		}
	}
	var entry ReadOnlyPath
	if err := node.Decode(&entry); err != nil {
		return ReadOnlyPath{}, err
	}
	return entry, checkReadOnlyPath(entry, declared)
}

// checkReadOnlyPath refuses an entry without a path, a path checkGrantPath refuses against declared,
// and a missing value it does not take.
func checkReadOnlyPath(entry ReadOnlyPath, declared map[string]Placeholder) error {
	if entry.Path == "" {
		return errors.New("sets no path")
	}
	if err := checkGrantPath(entry.Path, declared); err != nil {
		return err
	}
	switch entry.Missing {
	case "", MissingRefuse, MissingSkip:
		return nil
	}
	return fmt.Errorf("sets missing to %q; must be one of %s", entry.Missing, missingValues)
}

// ResolveReadOnlyPaths resolves entries on this machine against resolved, the resolved grants of the same file.
// It takes entries in the order of their names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches; a name created later is not covered.
// A path that matches no existing path refuses under MissingRefuse, and is skipped under MissingSkip.
// The mount sits on the path with every symbolic link resolved.
// It refuses a path that passes through a link lying in a directory a write grant covers.
// The program could replace that link and leave the mount on its old target.
// Each directory above a mount that lies in a directory a write grant covers is a pin.
// A directory a write grant covers is the grant's resolved path, or lies beneath it, with its own links resolved.
func ResolveReadOnlyPaths(entries map[string]ReadOnlyPath, places GrantPlaces, resolved []PathGrant) (ReadOnlyPlan, error) {
	var plan ReadOnlyPlan
	mounted := map[string]bool{}
	pinned := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		entry := entries[name]
		path, err := ExpandGrantPath(entry.Path, places)
		if err != nil {
			return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s %w", name, err)
		}
		matches := []string{path}
		if strings.Contains(filepath.Base(path), globMeta) {
			if matches, err = filepath.Glob(path); err != nil {
				return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s holds no valid pattern: %w", name, err)
			}
		}
		var targets []string
		for _, match := range matches {
			target, links, err := resolveLinks(match)
			// A path through a name that is no directory does not exist either.
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			if err != nil {
				return ReadOnlyPlan{}, fmt.Errorf("tenter: resolve the read-only path %s %s: %w", name, match, err)
			}
			for _, link := range links {
				if grant, covered := writeGrantCovering(link.dir, resolved); covered {
					return ReadOnlyPlan{}, fmt.Errorf("tenter: the read-only path %s reaches %s through the link %s, "+
						"which lies in a directory the grant %s covers with write; "+
						"the program could replace the link and leave the mount on its old target", name, match, link.path, grant.Name)
				}
			}
			targets = append(targets, target)
		}
		if len(targets) == 0 {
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
			for ancestor := filepath.Dir(target); ancestor != filepath.Dir(ancestor); ancestor = filepath.Dir(ancestor) {
				if _, covered := writeGrantCovering(filepath.Dir(ancestor), resolved); covered {
					pinned[ancestor] = true
				}
			}
		}
	}
	// A path sorts after every directory above it, so sorting puts the outermost first.
	slices.SortFunc(plan.Mounts, func(a, b ReadOnlyMount) int { return strings.Compare(a.Path, b.Path) })
	plan.Pins = slices.Sorted(maps.Keys(pinned))
	return plan, nil
}

// pathLink is a symbolic link met on the way to a path's target.
type pathLink struct {
	// path is the link's own path, every link before it resolved.
	path string
	// dir is the directory the link lies in, with every link resolved.
	dir string
}

// resolveLinks answers the target of path, an absolute path, with every symbolic link on the way resolved.
// It also answers each link it met, in order.
// It fails as os.Lstat fails for a name on the way, so a name that does not exist fails matching fs.ErrNotExist.
// Such a failure also answers the path resolved up to that name, with the name and the rest joined to it.
// It fails after maxLinks links.
func resolveLinks(path string) (string, []pathLink, error) {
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
			return filepath.Join(append([]string{next}, rest...)...), nil, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			resolved = next
			continue
		}
		if len(links) == maxLinks {
			return "", nil, fmt.Errorf("resolve %s: more than %d symbolic links", path, maxLinks)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", nil, err
		}
		links = append(links, pathLink{path: next, dir: resolved})
		if filepath.IsAbs(target) {
			resolved = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return resolved, links, nil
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

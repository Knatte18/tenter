// gitcheck.go holds a grants file's git_check section: its entries, their check and their resolution on the machine.
// It also holds the test of whether a start can write a path, which the git check records by.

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

// gitCheckKeys lists the keys an entry of the git_check section takes, for a refusal to name.
var gitCheckKeys = []string{"path"}

// GitCheckEntry is an entry of a grants file's git_check section: a tree whose git places a start checks.
// A start records the tree's git places before the program starts.
// Once the start has ended, it renames aside what the program wrote or changed there.
type GitCheckEntry struct {
	// Path is the tree's directory.
	// It is absolute, or opens with `~` or a declared placeholder `${<name>}`, and holds no `*`.
	Path string `yaml:"path"`
}

// GitCheckTree is a git_check entry resolved on the machine: one existing directory a start checks.
type GitCheckTree struct {
	// Name is the entry's name.
	Name string
	// Path is the directory with every symbolic link resolved.
	Path string
}

// decodeGitCheckEntry decodes node, one entry of the git_check section, and checks it against declared placeholders.
// An entry or a key written as a YAML alias stands for the node its anchor marks.
// It refuses a node that is no mapping, a key other than path, and an entry without a path.
// It refuses a path checkGrantPath refuses, and one holding a `*`.
func decodeGitCheckEntry(node yaml.Node, declared map[string]Placeholder) (GitCheckEntry, error) {
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	if node.Kind != yaml.MappingNode {
		return GitCheckEntry{}, fmt.Errorf("is no mapping; an entry takes the keys %s", gitCheckKeys)
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if !slices.Contains(gitCheckKeys, key.Value) {
			return GitCheckEntry{}, fmt.Errorf("holds the key %q; an entry takes the keys %s alone", key.Value, gitCheckKeys)
		}
	}
	var entry GitCheckEntry
	if err := node.Decode(&entry); err != nil {
		return GitCheckEntry{}, err
	}
	if entry.Path == "" {
		return GitCheckEntry{}, errors.New("sets no path")
	}
	if err := checkGrantPath(entry.Path, declared); err != nil {
		return GitCheckEntry{}, err
	}
	if strings.Contains(entry.Path, globMeta) {
		return GitCheckEntry{}, fmt.Errorf("holds the path %q, which holds a *; a git_check entry names one directory",
			entry.Path)
	}
	return entry, nil
}

// ResolveGitCheckTrees resolves entries on this machine against resolved, the resolved grants of the same file.
// It answers one tree per entry in the order of their names, with places for the `~` of a path.
// A tree's path has every symbolic link on the way resolved.
// It refuses a path that does not exist, and one that is no directory.
// It refuses one that passes through a link lying in a directory a write grant covers:
// the program could replace that link and point the check at another tree.
// Each refusal names the entry.
func ResolveGitCheckTrees(entries map[string]GitCheckEntry, places GrantPlaces, resolved []PathGrant) ([]GitCheckTree, error) {
	trees := make([]GitCheckTree, 0, len(entries))
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		path, err := ExpandGrantPath(entries[name].Path, places)
		if err != nil {
			return nil, fmt.Errorf("tenter: the git_check entry %s %w", name, err)
		}
		resolution, err := resolveLinks(path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, fmt.Errorf("tenter: the git_check entry %s names %s, which does not exist; "+
				"a git_check entry names an existing directory", name, path)
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: resolve the git_check entry %s %s: %w", name, path, err)
		}
		for _, link := range resolution.links {
			if grant, covered := writeGrantCovering(link.dir, resolved); covered {
				return nil, fmt.Errorf("tenter: the git_check entry %s reaches %s through the link %s, "+
					"which lies in a directory the grant %s covers with write; "+
					"the program could replace the link and point the check at another tree", name, path, link.path, grant.Name)
			}
		}
		info, err := os.Stat(resolution.target)
		if err != nil {
			return nil, fmt.Errorf("tenter: resolve the git_check entry %s %s: %w", name, path, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("tenter: the git_check entry %s names %s, which is no directory", name, path)
		}
		trees = append(trees, GitCheckTree{Name: name, Path: resolution.target})
	}
	return trees, nil
}

// StartCanWrite reports whether a start can write path, an absolute path that need not exist.
// resolved and mounts are the start's resolved grants and read-only mounts.
// The start can write path where path, with every link above it resolved, lies at or beneath a write grant's path.
// The path must also lie at or beneath no mount.
// A link that is path's last name is not followed, so a link is judged by the directory it lies in.
// A pin marks nothing beneath it read-only, so no pin is asked.
// It fails as the resolution of a link above path fails, such as for a directory without search permission.
func StartCanWrite(path string, resolved []PathGrant, mounts []ReadOnlyMount) (bool, error) {
	parent, err := resolveExistingLinks(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	target := filepath.Join(parent, filepath.Base(path))
	_, covered := writeGrantCovering(target, resolved)
	return covered && !liesUnderMount(target, mounts), nil
}

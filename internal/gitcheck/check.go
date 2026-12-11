// check.go walks a start's git_check trees again once the start has ended and compares them with the snapshot.
// It renames aside what the program wrote or changed there.

package gitcheck

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/grants"
)

// errRootNotDirectory is the failure of a tree whose root the check finds as no directory it can walk.
var errRootNotDirectory = errors.New("the tree's root is no longer a directory")

// Finding is one path the check renamed aside, or could not settle.
type Finding struct {
	// Entry is the name of the git_check entry whose tree the path lies in or is reached from.
	Entry string
	// Path is the path the check renamed, or failed on.
	Path string
	// Aside is the path Path was renamed to, or empty where nothing was renamed.
	Aside string
	// Err is why nothing was renamed: the rename failed, or a directory or path could not be read.
	Err error
}

// candidate is a path the check renames aside once every comparison is done.
type candidate struct {
	entry string
	path  string
	// gitDirectory is set for a .git directory, whose HEAD is renamed too once the directory is renamed.
	gitDirectory bool
}

// checker holds one check's state.
type checker struct {
	record *Record
	// judged holds every path already judged, so a path found under several trees is judged once.
	judged map[string]bool
	// held maps each directory above a judged path to whether paths below it are judged.
	held       map[string]bool
	candidates []candidate
	failures   []Finding
}

// Check walks record's trees again, compares them with record, and then renames aside what changed through rename.
// rename renames a path aside in its directory and answers the new path.
// A place the start can write that is new, or whose identity changed, is renamed by its .git entry or its HEAD.
// So is every place below a recorded directory whose device and inode changed.
// A redirect path of a recorded git directory that appeared or changed is renamed alone; one that vanished is not.
// The check lists each recorded git directory's hooks again, and a new entry the start can write counts as appeared.
// A place found only now contributes no redirect path.
// Above a recorded place or a redirect path, a new symbolic link is renamed where the start can write it.
// So is a link there whose target changed.
// Nothing below such a link is judged.
// A tree whose root is now a link the start can write has the link renamed.
// A root that is otherwise no directory is a finding that renames nothing.
// A path below another path renamed aside goes with it.
// Renaming a .git directory also renames the HEAD inside it aside, with a finding of its own.
// The findings follow the order of their paths; a path that cannot be read or renamed is a finding that renames nothing.
func Check(record *Record, rename func(path string) (string, error)) []Finding {
	c := &checker{record: record, judged: map[string]bool{}, held: map[string]bool{}}
	for _, tree := range record.trees {
		c.walk(tree)
	}
	for _, path := range slices.Sorted(maps.Keys(record.places)) {
		c.holdsAbove(record.places[path].entry, path)
	}
	for _, gitDir := range record.gitDirs {
		c.judgeRedirectPaths(gitDir)
	}
	return c.renameAside(rename)
}

// walk walks tree and judges each place in it.
// A directory the snapshot recorded that now has another device and inode makes each place below it new.
func (c *checker) walk(tree grants.GitCheckTree) {
	if !c.holdsRoot(tree) {
		return
	}
	visit := func(dir string, entries []fs.DirEntry, replaced bool) (bool, error) {
		if !replaced {
			replaced = c.replaced(dir)
		}
		for _, found := range placesIn(dir, entries) {
			c.judgePlace(tree.Name, found, replaced)
		}
		return replaced, nil
	}
	fail := func(dir string, err error) error {
		c.fail(tree.Name, dir, fmt.Errorf("list %s: %w", dir, err))
		return nil
	}
	// Neither callback stops the walk, so it answers no error.
	_ = walkTree(tree.Path, visit, fail)
}

// holdsRoot reports whether tree's root is a directory to walk, and records a finding where it is not.
func (c *checker) holdsRoot(tree grants.GitCheckTree) bool {
	info, err := os.Lstat(tree.Path)
	if err == nil && info.IsDir() {
		return true
	}
	if c.judged[tree.Path] {
		return false
	}
	c.judged[tree.Path] = true
	if err != nil && !isMissing(err) {
		c.fail(tree.Name, tree.Path, err)
		return false
	}
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		writable, err := c.record.judge.canWrite(tree.Path)
		if err != nil {
			c.fail(tree.Name, tree.Path, err)
			return false
		}
		if writable {
			c.candidates = append(c.candidates, candidate{entry: tree.Name, path: tree.Path})
			return false
		}
	}
	c.fail(tree.Name, tree.Path, errRootNotDirectory)
	return false
}

// replaced reports whether dir, a directory the walk listed, is a recorded directory that another has replaced.
func (c *checker) replaced(dir string) bool {
	was, recorded := c.record.directories[dir]
	if !recorded || was.kind != kindDirectory {
		return false
	}
	info, err := os.Lstat(dir)
	return err == nil && metadataIdentity(info) != was
}

// judgePlace judges found, a place in the tree of entry, which is new when replaced holds.
func (c *checker) judgePlace(entry string, found place, replaced bool) {
	if c.judged[found.path] {
		return
	}
	c.judged[found.path] = true
	target := found.target()
	writable, err := c.record.judge.canWrite(target)
	if err != nil {
		c.fail(entry, target, err)
		return
	}
	if !writable {
		return
	}
	if was, recorded := c.record.places[found.path]; recorded && !replaced {
		now, err := c.record.judge.identityOf(found.path)
		if err != nil {
			c.fail(entry, found.path, err)
			return
		}
		if now == was.identity {
			return
		}
	}
	gitDirectory := !found.bare && found.kind.IsDir()
	c.candidates = append(c.candidates, candidate{entry: entry, path: target, gitDirectory: gitDirectory})
}

// judgeRedirectPaths judges each redirect path of gitDir the snapshot recorded, and each entry its hooks hold now.
func (c *checker) judgeRedirectPaths(gitDir gitDirectory) {
	paths := slices.Clone(gitDir.recorded)
	hooks := filepath.Join(gitDir.path, "hooks")
	if c.holdsAbove(gitDir.entry, hooks) {
		listed, err := listHooks(hooks)
		if err != nil {
			c.fail(gitDir.entry, hooks, err)
		}
		paths = append(paths, listed...)
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		if c.judged[path] {
			continue
		}
		c.judged[path] = true
		if !c.holdsAbove(gitDir.entry, path) {
			continue
		}
		now, err := c.record.judge.identityOf(path)
		if err != nil {
			c.fail(gitDir.entry, path, err)
			continue
		}
		if now.kind == kindMissing {
			continue
		}
		if was, recorded := c.record.redirects[path]; recorded {
			if now == was.identity {
				continue
			}
		} else {
			writable, err := c.record.judge.canWrite(path)
			if err != nil {
				c.fail(gitDir.entry, path, err)
				continue
			}
			if !writable {
				continue
			}
		}
		c.candidates = append(c.candidates, candidate{entry: gitDir.entry, path: path})
	}
}

// holdsAbove reports whether paths below every directory above path are to be judged, outermost first.
// Each directory is judged once, by holdsDirectory.
func (c *checker) holdsAbove(entry, path string) bool {
	return c.holdsFrom(entry, filepath.Dir(path))
}

// holdsFrom reports whether paths below path and below every directory above it are to be judged, as holdsAbove does.
func (c *checker) holdsFrom(entry, path string) bool {
	var above []string
	for dir := path; ; dir = filepath.Dir(dir) {
		above = append(above, dir)
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for i := len(above) - 1; i >= 0; i-- {
		held, judged := c.held[above[i]]
		if !judged {
			held = c.holdsDirectory(entry, above[i])
			c.held[above[i]] = held
		}
		if !held {
			return false
		}
	}
	return true
}

// holdsDirectory reports whether paths below dir, an entry above a judged path, are to be judged.
// They are below a directory, and are not below an entry that is missing, no directory or a link.
// A link the snapshot recorded stays as it was while it has its target, as one the path was named through does.
// Paths below it are judged where those below everything on the way to that target are.
// An entry the snapshot recorded as neither a directory nor a link stays as it was too.
// Any other link is a candidate where the start can write it.
func (c *checker) holdsDirectory(entry, dir string) bool {
	if was, recorded := c.record.directories[dir]; recorded && was.kind != kindDirectory {
		if was.kind != kindLink {
			return true
		}
		// A failed read is a path that is no link any more, which the lstat below judges.
		if target, err := os.Readlink(dir); err == nil && target == was.target {
			// Marked before the way to its target is judged, so a cycle of links ends.
			c.held[dir] = true
			return c.holdsFrom(entry, joinRelative(filepath.Dir(dir), target))
		}
	}
	info, err := os.Lstat(dir)
	switch {
	case isMissing(err):
		return false
	case err != nil:
		c.fail(entry, dir, err)
		return false
	case info.Mode()&fs.ModeSymlink != 0:
		writable, err := c.record.judge.canWrite(dir)
		if err != nil {
			c.fail(entry, dir, err)
			return false
		}
		if writable && !c.judged[dir] {
			c.judged[dir] = true
			c.candidates = append(c.candidates, candidate{entry: entry, path: dir})
		}
		return false
	}
	return info.IsDir()
}

// fail records err, met on path in the tree of entry, as a finding that renames nothing.
func (c *checker) fail(entry, path string, err error) {
	c.failures = append(c.failures, Finding{Entry: entry, Path: path, Err: err})
}

// renameAside renames each candidate aside through rename, in the order of their paths, and answers the findings.
// A candidate below one already renamed is passed over, since it went with that one.
// The failures follow the renames.
func (c *checker) renameAside(rename func(path string) (string, error)) []Finding {
	slices.SortFunc(c.candidates, func(a, b candidate) int { return strings.Compare(a.path, b.path) })
	var findings []Finding
	var renamed []string
	renameOne := func(entry, path string) (string, bool) {
		aside, err := rename(path)
		if err != nil {
			findings = append(findings, Finding{Entry: entry, Path: path, Err: fmt.Errorf("rename it aside: %w", err)})
			return "", false
		}
		findings = append(findings, Finding{Entry: entry, Path: path, Aside: aside})
		return aside, true
	}
	for _, found := range c.candidates {
		if slices.ContainsFunc(renamed, func(outer string) bool { return liesAtOrBeneath(found.path, outer) }) {
			continue
		}
		aside, done := renameOne(found.entry, found.path)
		if !done {
			continue
		}
		renamed = append(renamed, found.path)
		if !found.gitDirectory {
			continue
		}
		// git run inside the renamed directory takes it for a bare layout.
		head := filepath.Join(aside, "HEAD")
		if _, err := os.Lstat(head); err == nil {
			renameOne(found.entry, head)
		} else if !isMissing(err) {
			findings = append(findings, Finding{Entry: found.entry, Path: head, Err: err})
		}
	}
	return append(findings, c.failures...)
}

// liesAtOrBeneath reports whether path, a clean absolute path, is root or lies beneath it.
func liesAtOrBeneath(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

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

// Rename renames path aside in its directory and answers the new path.
// root is the path of the git_check entry's tree that path belongs to, which may not lie above path.
type Rename func(root, path string) (string, error)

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
// rename gets the path of the candidate's entry's tree beside each path it renames.
// handed holds the new names of paths renamed during the start.
// A candidate at or below one of them is passed over, except the HEAD directly inside a renamed .git directory.
// A place the start can write that is new, or whose identity changed, is renamed by its .git entry or its HEAD.
// So is every place below a recorded directory whose device and inode changed.
// A redirect path of a recorded git directory that appeared or changed is renamed alone; one that vanished is not.
// The check lists each recorded git directory's hooks and core.hooksPath directories again.
// It parses its config files again too, passing over one it can no longer parse.
// Includes that name more than 10000 files or hold more than 64 MiB are a finding that renames nothing.
// The paths found up to that bound are still judged.
// A path they now name that the snapshot lacks counts as appeared where the start can write it.
// The directories above a path named only by a config read now are not judged:
// the snapshot did not record them, so a link there may predate the start.
// A place found only now contributes no redirect path.
// The check cannot read a directory it cannot list, or one in which it cannot lstat a listed name.
// Such a directory below a tree's root is renamed where the start can write it.
// One the snapshot recorded with the same device, inode, mode and change time is not.
// A tree's root the check cannot read is a finding that renames nothing.
// A hook directory it cannot list is renamed where the start can write it, and is a finding otherwise.
// Above a recorded place or a redirect path, a new symbolic link is renamed where the start can write it.
// So is a link there whose target changed.
// Nothing below such a link is judged.
// A tree whose root is now a link the start can write has the link renamed.
// A root that is otherwise no directory is a finding that renames nothing.
// A path below another path renamed aside goes with it.
// Renaming a .git directory also renames the HEAD inside it aside, with a finding of its own.
// The findings follow the order of their paths; a path that cannot be read or renamed is a finding that renames nothing.
func Check(record *Record, handed []string, rename Rename) []Finding {
	c := newChecker(record)
	for _, tree := range record.trees {
		c.walk(tree)
	}
	for _, path := range slices.Sorted(maps.Keys(record.places)) {
		c.holdsAbove(record.places[path].entry, path)
	}
	for _, gitDir := range record.gitDirs {
		c.judgeRedirectPaths(gitDir)
	}
	return c.renameAside(handed, rename)
}

// newChecker answers a checker with no path judged yet.
func newChecker(record *Record) *checker {
	return &checker{record: record, judged: map[string]bool{}, held: map[string]bool{}}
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
		listErr := fmt.Errorf("list %s: %w", dir, err)
		if dir == tree.Path {
			c.fail(tree.Name, dir, listErr)
		} else {
			c.judgeUnreadable(tree.Name, dir, listErr)
		}
		return nil
	}
	// Neither callback stops the walk, so it answers no error.
	_ = walkTree(tree.Path, visit, fail, nil)
}

// judgeUnreadable judges dir, a directory below the root of entry's tree that the walk could not read for cause.
// It is a candidate where the start can write it, unless the snapshot recorded it in the state it is in now.
// One that is no longer a directory is a finding that renames nothing.
func (c *checker) judgeUnreadable(entry, dir string, cause error) {
	if c.judged[dir] {
		return
	}
	c.judged[dir] = true
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		c.fail(entry, dir, cause)
		return
	}
	if was, recorded := c.record.unreadable[dir]; recorded && was == unreadableStateOf(info) {
		return
	}
	writable, err := c.record.judge.canWrite(dir)
	if err != nil {
		c.fail(entry, dir, err)
		return
	}
	if writable {
		c.candidates = append(c.candidates, candidate{entry: entry, path: dir})
	}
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

// judgeRedirectPaths judges each redirect path of gitDir the snapshot recorded, each entry its hook directories hold now,
// and each path its config files name now.
func (c *checker) judgeRedirectPaths(gitDir gitDirectory) {
	// above maps each path to judge to whether the directories above it are judged first, by holdsAbove.
	above := map[string]bool{}
	for _, path := range gitDir.recorded {
		above[path] = true
	}
	named, err := follower{homes: c.record.homes}.namedPaths(gitDir.path, gitDir.bases)
	if err != nil {
		c.fail(gitDir.entry, filepath.Join(gitDir.path, "config"), err)
	}
	for _, path := range named.files {
		if _, held := above[path]; !held {
			above[path] = false
		}
	}
	hookDirectories := slices.Concat(gitDir.hookDirectories, named.hookDirectories)
	slices.Sort(hookDirectories)
	for _, hooks := range slices.Compact(hookDirectories) {
		known := slices.Contains(gitDir.hookDirectories, hooks)
		if known && !c.holdsAbove(gitDir.entry, hooks) {
			continue
		}
		if _, held := above[hooks]; !held {
			above[hooks] = known
		}
		listed, err := listHooks(hooks)
		if err != nil {
			c.judgeUnlistableHooks(gitDir.entry, hooks, err)
		}
		for _, path := range listed {
			if _, held := above[path]; !held {
				above[path] = known
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(above)) {
		if c.judged[path] {
			continue
		}
		c.judged[path] = true
		if above[path] && !c.holdsAbove(gitDir.entry, path) {
			continue
		}
		c.judgeRedirectPath(gitDir.entry, path)
	}
}

// judgeRedirectPath judges path, a redirect path in the tree of entry, which is a candidate when it appeared or changed.
// A path that is missing is none, as one whose identity is the recorded one.
// A path the snapshot did not record is a candidate where the start can write it.
func (c *checker) judgeRedirectPath(entry, path string) {
	now, err := c.record.judge.identityOf(path)
	if err != nil {
		c.fail(entry, path, err)
		return
	}
	if now.kind == kindMissing {
		return
	}
	if was, recorded := c.record.redirects[path]; recorded {
		if now == was.identity {
			return
		}
	} else {
		writable, err := c.record.judge.canWrite(path)
		if err != nil {
			c.fail(entry, path, err)
			return
		}
		if !writable {
			return
		}
	}
	c.candidates = append(c.candidates, candidate{entry: entry, path: path})
}

// judgeUnlistableHooks judges hooks, a hook directory the check could not list for cause.
// git opens a hook by its name, so one that cannot be listed still runs.
// hooks is a candidate where the start can write it, unless it is a tree's root, which is never renamed for this.
// Otherwise it is a finding that renames nothing.
func (c *checker) judgeUnlistableHooks(entry, hooks string, cause error) {
	root := slices.ContainsFunc(c.record.trees, func(tree grants.GitCheckTree) bool { return tree.Path == hooks })
	writable, err := c.record.judge.canWrite(hooks)
	switch {
	case err != nil:
		c.fail(entry, hooks, err)
	case writable && !root:
		c.judged[hooks] = true
		c.candidates = append(c.candidates, candidate{entry: entry, path: hooks})
	default:
		c.fail(entry, hooks, cause)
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
// So is a candidate at or below a name in handed, except the HEAD directly inside a renamed .git directory.
// The failures follow the renames.
func (c *checker) renameAside(handed []string, rename Rename) []Finding {
	slices.SortFunc(c.candidates, func(a, b candidate) int { return strings.Compare(a.path, b.path) })
	var findings []Finding
	var renamed []string
	renameOne := func(entry, path string) (string, bool) {
		aside, err := rename(c.treePath(entry), path)
		if err != nil {
			findings = append(findings, Finding{Entry: entry, Path: path, Err: fmt.Errorf("rename it aside: %w", err)})
			return "", false
		}
		findings = append(findings, Finding{Entry: entry, Path: path, Aside: aside})
		return aside, true
	}
	for _, found := range c.candidates {
		if slices.ContainsFunc(renamed, func(outer string) bool { return liesAtOrBeneath(found.path, outer) }) ||
			handedOver(found.path, handed) {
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

// treePath answers the path of the tree of entry.
func (c *checker) treePath(entry string) string {
	for _, tree := range c.record.trees {
		if tree.Name == entry {
			return tree.Path
		}
	}
	return ""
}

// handedOver reports whether path is at or below a name in handed.
// The HEAD directly inside a name a .git directory was renamed to is not handed over.
// Git takes that HEAD for a bare layout.
func handedOver(path string, handed []string) bool {
	for _, name := range handed {
		if !liesAtOrBeneath(path, name) {
			continue
		}
		if path == filepath.Join(name, "HEAD") && strings.HasPrefix(filepath.Base(name), dotGit+".") {
			continue
		}
		return true
	}
	return false
}

// liesAtOrBeneath reports whether path, a clean absolute path, is root or lies beneath it.
func liesAtOrBeneath(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

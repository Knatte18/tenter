// watched.go walks one directory with its watches armed, for the changes that need a directory listed again.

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
	"syscall"

	"github.com/Knatte18/tenter/internal/grants"
)

// WalkWatched walks dir as Check walks a tree, arming each directory for names before it lists it, and judges each place.
// A place is new where record lacks it at that path or its identity changed.
// It is also new where it lies below a recorded directory another replaced.
// It judges each symbolic link it lists as Check does.
// Each directory is recorded as walked under its path now, so one moved within the tree is judged under its new path.
// For each recorded git directory at or below dir it watches again the directory and its hook directories.
// It watches again the directory's recorded files and index too.
// It then judges that git directory's redirect set and index.
// A directory moved out, changed and moved back keeps its identity.
// A dir outside every tree, on the way to a redirect path or git directory, is armed alone.
// The walk goes down to the next missing name on that way, and judges the paths below dir.
// A directory gone or no longer a directory when its watch is added is passed over.
// One refused for lack of read permission, or that cannot be listed, is judged as Check judges an unreadable directory.
// It renames nothing, and answers the judgment, whose Rename renames what it found.
// Any other failure of addWatch is answered as addWatch gave it, with the judgment so far.
func WalkWatched(record *Record, dir string, addWatch AddWatch) (Judgment, error) {
	c := newChecker(record)
	var err error
	if tree, inside := record.treeHolding(dir); inside {
		err = c.walkTreeWatched(tree, dir, addWatch)
	} else {
		err = c.walkWayToRedirects(dir, addWatch)
	}
	return Judgment{checker: c}, err
}

// walkTreeWatched walks dir, a directory of tree, and judges the places and git directories it holds.
func (c *checker) walkTreeWatched(tree grants.GitCheckTree, dir string, addWatch AddWatch) error {
	arm := func(path string, kind WatchKind) (int32, error) {
		id, err := addWatch(path, kind)
		if err == nil {
			c.record.setWalkedRole(id, path, tree.Name)
		}
		return id, err
	}
	visit := func(current string, entries []fs.DirEntry, replaced bool) (bool, error) {
		if current == dir && !replaced {
			replaced = c.replacedAbove(tree.Name, filepath.Dir(dir))
		}
		if !replaced {
			replaced = c.replaced(current)
		}
		for _, found := range placesIn(current, entries) {
			c.judgePlace(tree.Name, found, replaced)
			if !found.bare && found.kind.IsRegular() {
				c.rearmRecordedFile(tree.Name, found.path, addWatch)
			}
		}
		c.judgeLinks(tree.Name, current, entries)
		return replaced, nil
	}
	fail := func(current string, err error) error {
		listErr := fmt.Errorf("list %s: %w", current, err)
		switch {
		// A link or a file has taken the directory's place, and its own event judges that.
		case errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP):
		case current == tree.Path:
			c.fail(tree.Name, current, listErr)
		default:
			c.judgeUnreadable(tree.Name, current, listErr)
		}
		return nil
	}
	if err := walkTree(dir, visit, fail, arm); err != nil {
		var failure *refusal
		if errors.As(err, &failure) {
			return failure.err
		}
		return err
	}
	for index, gitDir := range c.record.gitDirs {
		if !liesAtOrBeneath(gitDir.path, dir) {
			continue
		}
		if err := c.rearmGitDirectory(index, addWatch); err != nil {
			return err
		}
		c.judgeRedirectPaths(gitDir)
		c.judgeIndex(gitDir)
	}
	return nil
}

// rearmGitDirectory watches the git directory at index in the record's list again, with its hook directories and files.
// A directory refused for lack of read permission is judged as Check judges an unreadable one.
// A path gone or no longer a directory is passed over, and any other refusal is answered.
func (c *checker) rearmGitDirectory(index int, addWatch AddWatch) error {
	gitDir := c.record.gitDirs[index]
	if _, err := os.Lstat(gitDir.path); err != nil {
		return nil
	}
	armDirectory := func(path string, role watchRole) error {
		id, err := addWatch(path, WatchNames)
		switch {
		case err == nil:
			c.record.addRole(id, role)
		case isMissing(err):
		case errors.Is(err, syscall.EACCES):
			c.judgeUnreadable(gitDir.entry, path, fmt.Errorf("watch %s: %w", path, err))
		default:
			return err
		}
		return nil
	}
	role := watchRole{Kind: roleGitDirectory, Path: gitDir.path, Entry: gitDir.entry, GitIndex: index}
	if err := armDirectory(gitDir.path, role); err != nil {
		return err
	}
	for _, hooks := range gitDir.hookDirectories {
		if err := armDirectory(hooks, watchRole{Kind: roleHookDirectory, Path: hooks, Entry: gitDir.entry, GitIndex: -1}); err != nil {
			return err
		}
	}
	files := slices.Concat([]string{
		filepath.Join(gitDir.path, "config"), filepath.Join(gitDir.path, "config.worktree"),
		filepath.Join(gitDir.path, "commondir"),
	}, gitDir.recorded)
	if len(gitDir.workTrees) > 0 {
		files = append(files, filepath.Join(gitDir.path, indexName))
	}
	slices.Sort(files)
	for _, file := range slices.Compact(files) {
		c.armFile(gitDir.entry, file, addWatch)
	}
	return nil
}

// walkWayToRedirects arms dir, a directory outside every tree.
// It arms the existing directories below dir on the way to each recorded redirect path and git directory beneath it.
// It then judges those paths.
func (c *checker) walkWayToRedirects(dir string, addWatch AddWatch) error {
	type goal struct{ path, entry string }
	var goals []goal
	for _, path := range slices.Sorted(maps.Keys(c.record.redirects)) {
		if _, inside := c.record.treeHolding(path); !inside && liesAtOrBeneath(path, dir) {
			goals = append(goals, goal{path: path, entry: c.record.redirects[path].entry})
		}
	}
	for _, gitDir := range c.record.gitDirs {
		if _, inside := c.record.treeHolding(gitDir.path); !inside && liesAtOrBeneath(gitDir.path, dir) {
			goals = append(goals, goal{path: gitDir.path, entry: gitDir.entry})
		}
	}
	for _, found := range goals {
		if err := c.armWayTo(dir, found.path, found.entry, addWatch); err != nil {
			return err
		}
	}
	for _, found := range goals {
		if _, redirect := c.record.redirects[found.path]; redirect {
			c.judgeRedirectPath(found.entry, found.path)
			c.rearmRecordedFile(found.entry, found.path, addWatch)
		}
	}
	for index, gitDir := range c.record.gitDirs {
		if _, inside := c.record.treeHolding(gitDir.path); inside || !liesAtOrBeneath(gitDir.path, dir) {
			continue
		}
		if err := c.rearmGitDirectory(index, addWatch); err != nil {
			return err
		}
		c.judgeRedirectPaths(gitDir)
		c.judgeIndex(gitDir)
	}
	return nil
}

// armWayTo arms, for names, each existing directory from dir down to the directory holding goal.
// It stops at the first name on the way that is missing or no directory; the watch above it sees that name appear.
func (c *checker) armWayTo(dir, goal, entry string, addWatch AddWatch) error {
	for current := dir; current != goal; {
		id, err := addWatch(current, WatchNames)
		switch {
		case err == nil:
			c.record.addRole(id, watchRole{Kind: roleAncestor, Path: current, Entry: entry, GitIndex: -1})
		case isMissing(err):
			return nil
		case errors.Is(err, syscall.EACCES):
			c.judgeUnreadable(entry, current, fmt.Errorf("watch %s: %w", current, err))
			return nil
		default:
			return err
		}
		next := filepath.Join(current, strings.SplitN(strings.TrimPrefix(goal, current+"/"), "/", 2)[0])
		if next == goal {
			return nil
		}
		if info, err := os.Lstat(next); err != nil || !info.IsDir() {
			return nil
		}
		current = next
	}
	return nil
}

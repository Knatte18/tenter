// change.go judges one inotify event on a watch the snapshot armed, as Check judges the tree once the start has ended.

package gitcheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// bareNames are the names in a directory any of which can complete a bare layout.
var bareNames = []string{"HEAD", "objects", "refs", "commondir"}

// gitDirectoryNames are the redirect paths of every git directory, whether or not the snapshot recorded them.
var gitDirectoryNames = []string{"config", "config.worktree", "commondir", "hooks"}

// Change is one inotify event on a watch the snapshot armed.
type Change struct {
	// Watch is the descriptor of the watch the event came from.
	Watch int32
	// Name is the entry the event names in the watched directory, and empty for an event on a watched file itself.
	Name string
	// Directory is set where the entry is a directory.
	Directory bool
	// Appeared is set where the entry was created or moved in.
	Appeared bool
	// Vanished is set where the entry was removed or moved out.
	Vanished bool
	// Written is set where a watched file was written or its attributes changed.
	Written bool
}

// Judgment is what JudgeChange or WalkWatched found, before anything is renamed:
// the paths to rename aside and the paths that could not be settled.
// The caller can act between the judgment and its rename, as a watcher ends the start first.
type Judgment struct {
	checker *checker
}

// Found reports whether Rename would answer a finding.
// That is a path to rename that no earlier rename of the record took, or a path that could not be settled.
func (judgment Judgment) Found() bool {
	c := judgment.checker
	if len(c.failures) > 0 {
		return true
	}
	return slices.ContainsFunc(c.candidates, func(found candidate) bool { return !handedOver(found.path, c.record.handed) })
}

// Rename renames the judgment's paths aside through rename, as Check renames, and records each new name in the record.
// rename gets the path of the finding's entry's tree beside each path it renames.
// The findings are the paths it renamed, and those it could not rename or settle.
func (judgment Judgment) Rename(rename Rename) []Finding {
	return judgment.checker.renameAndHand(rename)
}

// JudgeChange judges change against record as Check judges the tree after the start, and renames nothing.
// It judges every role the change's watch holds, each under that role's own path, and changes record's table of watches.
// It answers the judgment, whose Rename renames what it found.
// The directories are those the caller is to walk with WalkWatched.
// In a walked directory it judges a place the name makes or changes, and answers a directory that appeared for walking.
// It judges a symbolic link that appeared there as Check does.
// So a new or retargeted link that leads out of the watch's sight is a finding.
// A bare layout counts once any of HEAD, objects, refs or commondir completes it.
// In a git directory it judges the names of its redirect set, and in a hook directory every name.
// In a place's own git directory it judges the index name, and a written index, as Check judges the index.
// A recorded redirect path that appeared or changed is a finding, and one that vanished is none.
// A written recorded file is judged by its identity.
// A name that puts a new file at a recorded file's path watches that file for writes again.
// A directory above a recorded path turned into a symbolic link is a finding, the link renamed.
// One replaced by another directory is answered for walking.
// A directory that vanished drops the roles of every watch at or below its path.
// A name that an earlier rename of the record made is not judged again.
func JudgeChange(record *Record, change Change, addWatch AddWatch) (Judgment, []string) {
	c := newChecker(record)
	var walks []string
	// The roles are copied, since a vanished directory removes roles from the table.
	for _, role := range slices.Clone(record.watches[change.Watch]) {
		walks = append(walks, c.judgeRole(role, change, addWatch)...)
	}
	slices.Sort(walks)
	return Judgment{checker: c}, slices.Compact(walks)
}

// renameAndHand renames the candidates and records each new name as handed.
func (c *checker) renameAndHand(rename Rename) []Finding {
	findings := c.renameAside(c.record.handed, rename)
	for _, found := range findings {
		if found.Aside != "" {
			c.record.handed = append(c.record.handed, found.Aside)
		}
	}
	return findings
}

// judgeRole judges change under role and answers the directories to walk.
func (c *checker) judgeRole(role watchRole, change Change, addWatch AddWatch) []string {
	if change.Name == "" {
		if change.Written && role.Kind == roleFile {
			c.judgeWrittenFile(role)
		}
		return nil
	}
	path := filepath.Join(role.Path, change.Name)
	if change.Vanished && change.Directory {
		c.record.dropRolesAtOrBeneath(path)
	}
	if !change.Appeared || slices.Contains(c.record.handed, path) {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		// A name already gone is judged by its own event.
		return nil
	}
	if c.isRedirectName(role, path) {
		c.judgeRedirectPath(role.Entry, path)
	}
	if gitDir, isIndex := c.record.indexOwner(path); isIndex && role.Kind == roleGitDirectory {
		c.judgeIndex(gitDir)
	}
	c.rearmRecordedFile(role.Entry, path, addWatch)
	var walks []string
	if c.isAboveRecordedPath(role, path) && c.holdsDirectory(role.Entry, path) && info.IsDir() {
		walks = append(walks, path)
	}
	if role.Kind == roleWalked {
		walks = append(walks, c.judgeWalkedName(role, path, info)...)
	}
	return walks
}

// judgeWrittenFile judges the recorded file role watches by its identity, where it is still there.
func (c *checker) judgeWrittenFile(role watchRole) {
	info, err := os.Lstat(role.Path)
	if err != nil {
		return
	}
	if gitDir, isIndex := c.record.indexOwner(role.Path); isIndex {
		c.judgeIndex(gitDir)
		return
	}
	if _, isPlace := c.record.places[role.Path]; isPlace {
		c.judgePlace(role.Entry, place{path: role.Path, kind: info.Mode().Type()}, false)
		return
	}
	if _, isRedirect := c.record.redirects[role.Path]; isRedirect {
		c.judgeRedirectPath(role.Entry, role.Path)
	}
}

// judgeWalkedName judges path, a name that appeared in the walked directory of role, and answers the directories to walk.
func (c *checker) judgeWalkedName(role watchRole, path string, info fs.FileInfo) []string {
	name := filepath.Base(path)
	if info.Mode()&fs.ModeSymlink != 0 && name != dotGit {
		c.judgeLink(role.Entry, path)
	}
	switch {
	case name == dotGit:
		c.judgePlace(role.Entry, place{path: path, kind: info.Mode().Type()}, c.replacedAbove(role.Entry, role.Path))
		return nil
	case slices.Contains(bareNames, name) && holdsBareLayout(func(held string) bool {
		_, err := os.Lstat(filepath.Join(role.Path, held))
		return err == nil
	}):
		c.judgePlace(role.Entry, place{path: role.Path, bare: true}, c.replacedAbove(role.Entry, role.Path))
	}
	if info.IsDir() {
		return []string{path}
	}
	return nil
}

// isRedirectName reports whether path, a name in the directory of role, is one of a redirect set.
func (c *checker) isRedirectName(role watchRole, path string) bool {
	if _, recorded := c.record.redirects[path]; recorded {
		return true
	}
	switch role.Kind {
	case roleHookDirectory:
		return true
	case roleGitDirectory:
		return slices.Contains(gitDirectoryNames, filepath.Base(path))
	}
	return false
}

// isAboveRecordedPath reports whether path, a name in the directory of role, lies above a path the snapshot recorded.
func (c *checker) isAboveRecordedPath(role watchRole, path string) bool {
	if _, recorded := c.record.directories[path]; recorded {
		return true
	}
	if role.Kind != roleAncestor {
		return false
	}
	// A directory missing at the snapshot is on the way to a redirect path outside the walked directories.
	prefix := path + "/"
	for redirect := range c.record.redirects {
		if strings.HasPrefix(redirect, prefix) {
			return true
		}
	}
	return slices.ContainsFunc(c.record.gitDirs, func(gitDir gitDirectory) bool { return strings.HasPrefix(gitDir.path, prefix) })
}

// rearmRecordedFile watches path for writes again where it is a regular file the snapshot recorded or a watched index.
// A rename over a recorded file leaves the new inode without the old one's watch.
func (c *checker) rearmRecordedFile(entry, path string, addWatch AddWatch) {
	_, isPlace := c.record.places[path]
	_, isRedirect := c.record.redirects[path]
	_, isIndex := c.record.indexOwner(path)
	if isPlace || isRedirect || isIndex {
		c.armFile(entry, path, addWatch)
	}
}

// armFile watches path for writes and records the file role, where path is a regular file.
// A watch refused for any reason but a path gone is a finding that renames nothing.
func (c *checker) armFile(entry, path string, addWatch AddWatch) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	id, err := addWatch(path, WatchWrites)
	switch {
	case err == nil:
		c.record.addRole(id, watchRole{Kind: roleFile, Path: path, Entry: entry, GitIndex: -1})
	case !isMissing(err):
		c.fail(entry, path, err)
	}
}

// replacedAbove reports whether dir is a recorded directory another replaced.
// It also reports it when a directory above dir, down from the tree of entry, is one.
func (c *checker) replacedAbove(entry, dir string) bool {
	root := c.treePath(entry)
	for current := dir; liesAtOrBeneath(current, root); current = filepath.Dir(current) {
		if c.replaced(current) {
			return true
		}
		if current == filepath.Dir(current) {
			break
		}
	}
	return false
}

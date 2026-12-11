// snapshot.go walks a start's git_check trees before the program starts.
// It records their git places, the git directories those places name and each one's redirect paths.

package gitcheck

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/beneath"
	"github.com/Knatte18/tenter/internal/grants"
)

// dotGit is the name of a git place's entry in a work tree.
const dotGit = ".git"

// maxCommonDirs bounds the commondir files one git directory's chain follows.
const maxCommonDirs = 40

// Record is what Snapshot recorded of a start's trees, for Check to compare with once the start has ended.
type Record struct {
	judge judge
	trees []grants.GitCheckTree
	// places maps the path of each recorded place to its record: the .git entry, or the bare layout's directory.
	places map[string]recorded
	// gitDirs are the git directories the trees' places name, each once, in the order they were found.
	gitDirs []gitDirectory
	// redirects maps each recorded redirect path to its record.
	redirects map[string]recorded
	// directories maps each directory on the way to a judged path to its identity as the snapshot found it.
	// A link among them is identified by its target.
	directories map[string]identity
}

// recorded is a recorded path's identity, with the name of the entry the path was found under or reached from.
type recorded struct {
	entry    string
	identity identity
}

// gitDirectory is a git directory a place names.
type gitDirectory struct {
	// entry is the name of the entry whose tree holds the place that first named it.
	entry string
	// path is the git directory's path.
	path string
	// recorded are its redirect paths the snapshot recorded.
	recorded []string
}

// place is a git place in a walked directory: a .git entry of any type, or a bare layout.
type place struct {
	// path is the .git entry's path, or the bare layout's directory.
	path string
	// bare is set for a bare layout.
	bare bool
	// kind holds the type bits of a .git entry.
	kind fs.FileMode
}

// target answers the path a finding on the place renames: the .git entry, or the bare layout's HEAD.
func (found place) target() string {
	if found.bare {
		return filepath.Join(found.path, "HEAD")
	}
	return found.path
}

// Snapshot walks trees, in their order, and records them for Check.
// resolved and mounts are the start's resolved grants and read-only mounts, by which it tells what the start can write.
// It records a place or redirect path only where the start can write it, judging a bare layout by its HEAD.
// It follows every place's pointers to git directories, those through a path it does not record included.
// A place or git directory found under several trees is recorded once, under the first tree that holds it.
// It fails at the first directory it cannot list and the first path it cannot read, naming the tree's entry.
func Snapshot(trees []grants.GitCheckTree, resolved []grants.PathGrant, mounts []grants.ReadOnlyMount) (*Record, error) {
	record := &Record{
		judge: judge{resolved: resolved, mounts: mounts}, trees: trees,
		places: map[string]recorded{}, redirects: map[string]recorded{}, directories: map[string]identity{},
	}
	seen := map[string]bool{}
	named := map[string]bool{}
	for _, tree := range trees {
		visit := func(dir string, entries []fs.DirEntry, _ bool) (bool, error) {
			for _, found := range placesIn(dir, entries) {
				if seen[found.path] {
					continue
				}
				seen[found.path] = true
				if err := record.recordPlace(tree.Name, found, named); err != nil {
					return false, err
				}
			}
			return false, nil
		}
		fail := func(dir string, err error) error { return fmt.Errorf("list %s: %w", dir, err) }
		if err := walkTree(tree.Path, visit, fail); err != nil {
			return nil, fmt.Errorf("tenter: the git check %s cannot record its tree: %w", tree.Name, err)
		}
	}
	return record, nil
}

// recordPlace records found, a place in the tree of entry, where the start can write it.
// It then records each git directory the place names that named lacks.
func (record *Record) recordPlace(entry string, found place, named map[string]bool) error {
	writable, err := record.judge.canWrite(found.target())
	if err != nil {
		return err
	}
	if writable {
		placeIdentity, err := record.judge.identityOf(found.path)
		if err != nil {
			return err
		}
		record.places[found.path] = recorded{entry: entry, identity: placeIdentity}
		if err := record.recordDirectoriesAbove(found.path); err != nil {
			return err
		}
	}
	gitDirs, err := gitDirectoriesOf(found)
	if err != nil {
		return err
	}
	for _, gitDir := range gitDirs {
		if named[gitDir] {
			continue
		}
		named[gitDir] = true
		if err := record.recordGitDirectory(entry, gitDir); err != nil {
			return err
		}
	}
	return nil
}

// recordGitDirectory records gitDir, named from the tree of entry, with each of its redirect paths the start can write.
func (record *Record) recordGitDirectory(entry, gitDir string) error {
	paths, err := redirectPaths(gitDir)
	if err != nil {
		return err
	}
	directory := gitDirectory{entry: entry, path: gitDir}
	// hooks may be a link to a directory that holds nothing yet, which no redirect path lies below.
	if err := record.recordDirectoriesFrom(filepath.Join(gitDir, "hooks")); err != nil {
		return err
	}
	for _, path := range paths {
		// Recorded whether or not the start can write path, so a link on the way that stays as it is passes the check.
		if err := record.recordDirectoriesAbove(path); err != nil {
			return err
		}
		writable, err := record.judge.canWrite(path)
		if err != nil {
			return err
		}
		if !writable {
			continue
		}
		pathIdentity, err := record.judge.identityOf(path)
		if err != nil {
			return err
		}
		record.redirects[path] = recorded{entry: entry, identity: pathIdentity}
		directory.recorded = append(directory.recorded, path)
	}
	record.gitDirs = append(record.gitDirs, directory)
	return nil
}

// recordDirectoriesAbove records the identity of each existing directory above path, up to `/`.
// An entry above path is recorded by its target where it is a link, and by its type where it is no directory.
// One that does not exist is not recorded.
func (record *Record) recordDirectoriesAbove(path string) error {
	return record.recordDirectoriesFrom(filepath.Dir(path))
}

// recordDirectoriesFrom records path and each directory above it, up to `/`, as recordDirectoriesAbove does.
// For each link among them it records the same of the link's target, so a chain of links is recorded whole.
func (record *Record) recordDirectoriesFrom(path string) error {
	for dir := path; ; dir = filepath.Dir(dir) {
		// Recording a directory recorded every one above it.
		if _, done := record.directories[dir]; done {
			return nil
		}
		info, err := os.Lstat(dir)
		switch {
		// A link's target may lead through the link itself, which leaves nothing there to record.
		case isMissing(err) || errors.Is(err, syscall.ELOOP):
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(dir)
			if err != nil {
				return err
			}
			record.directories[dir] = identity{kind: kindLink, target: target}
			if err := record.recordDirectoriesFrom(joinRelative(filepath.Dir(dir), target)); err != nil {
				return err
			}
		default:
			record.directories[dir] = metadataIdentity(info)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// placesIn answers the places in dir, whose entries are entries: its .git entry, and dir itself as a bare layout.
// dir is a bare layout when it holds a HEAD and either both objects and refs or a commondir, each of any type.
func placesIn(dir string, entries []fs.DirEntry) []place {
	kinds := make(map[string]fs.FileMode, len(entries))
	for _, entry := range entries {
		kinds[entry.Name()] = entry.Type()
	}
	holds := func(name string) bool {
		_, held := kinds[name]
		return held
	}
	var found []place
	if kind, held := kinds[dotGit]; held {
		found = append(found, place{path: filepath.Join(dir, dotGit), kind: kind})
	}
	if holds("HEAD") && (holds("objects") && holds("refs") || holds("commondir")) {
		found = append(found, place{path: dir, bare: true})
	}
	return found
}

// gitDirectoriesOf answers the git directories found names, the common directories its commondir chain names included.
// A .git directory or a bare layout names itself, and a .git link to anything but a regular file its target.
// A .git file, or a link to one, names the directory its gitdir: line names, resolved against the .git entry's directory.
// A .git of another type, or a file without a gitdir: line, names none.
func gitDirectoriesOf(found place) ([]string, error) {
	var first string
	var err error
	switch {
	case found.bare || found.kind.IsDir():
		first = found.path
	case found.kind&fs.ModeSymlink != 0:
		if info, statErr := os.Stat(found.path); statErr == nil && info.Mode().IsRegular() {
			first, err = gitDirectoryOfGitFile(found.path)
			break
		}
		var target string
		target, err = os.Readlink(found.path)
		first = joinRelative(filepath.Dir(found.path), target)
	case found.kind.IsRegular():
		first, err = gitDirectoryOfGitFile(found.path)
	default:
		return nil, nil
	}
	if err != nil || first == "" {
		return nil, err
	}
	dirs := []string{first}
	for current := first; len(dirs) <= maxCommonDirs; {
		content, err := readThroughLink(filepath.Join(current, "commondir"))
		if isMissing(err) || err == errNotRegular {
			break
		}
		if err != nil {
			return nil, err
		}
		next := joinRelative(current, trimLineEnds(content))
		if slices.Contains(dirs, next) || !canName(next) {
			break
		}
		dirs = append(dirs, next)
		current = next
	}
	return dirs, nil
}

// gitDirectoryOfGitFile answers the directory the gitdir: line of the file at path names, resolved against path's own.
// It follows a link at path, and answers empty where path leads to no regular file with such a line.
// So it does where the line names what the filesystem takes for no path.
func gitDirectoryOfGitFile(path string) (string, error) {
	content, err := readThroughLink(path)
	if isMissing(err) || err == errNotRegular {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	named, isGitFile := strings.CutPrefix(trimLineEnds(content), "gitdir: ")
	if !isGitFile || named == "" {
		return "", nil
	}
	gitDir := joinRelative(filepath.Dir(path), named)
	if !canName(gitDir) {
		return "", nil
	}
	return gitDir, nil
}

// canName reports whether the filesystem takes path as a name: one neither too long nor holding a NUL byte.
func canName(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, syscall.ENAMETOOLONG) && !errors.Is(err, syscall.EINVAL)
}

// redirectPaths answers gitDir's redirect paths: its config, config.worktree, commondir and hooks,
// and each entry directly in hooks where hooks is a directory or a link to one.
func redirectPaths(gitDir string) ([]string, error) {
	hooks := filepath.Join(gitDir, "hooks")
	paths := []string{
		filepath.Join(gitDir, "config"), filepath.Join(gitDir, "config.worktree"), filepath.Join(gitDir, "commondir"), hooks,
	}
	listed, err := listHooks(hooks)
	if err != nil {
		return nil, err
	}
	return append(paths, listed...), nil
}

// listHooks answers the path below hooks of each entry directly in the directory hooks is or links to.
// It answers none where hooks leads to nothing or to no directory.
func listHooks(hooks string) ([]string, error) {
	info, err := os.Stat(hooks)
	if isMissing(err) || errors.Is(err, syscall.ELOOP) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(hooks)
	if isMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, filepath.Join(hooks, entry.Name()))
	}
	return paths, nil
}

// walkTree lists root and every directory beneath it, following no symbolic link and not descending into a .git.
// It answers no error when root is no directory.
// visit takes each directory with its entries and the mark its parent's visit answered, root's being false.
// It answers the mark of the directories beneath, or an error that stops the walk.
// A directory that cannot be listed goes to fail, which answers an error to stop the walk, or nil to go on without it.
// A directory that vanished since its parent was listed is passed over.
// One that a link or a file has taken the place of, itself or above it, goes to fail.
func walkTree(
	root string, visit func(dir string, entries []fs.DirEntry, mark bool) (bool, error), fail func(dir string, err error) error,
) error {
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		if err != nil && !isMissing(err) {
			return fail(root, err)
		}
		return nil
	}
	type pending struct {
		dir  string
		mark bool
	}
	stack := []pending{{dir: root}}
	for len(stack) > 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := listDirectoryNoFollow(next.dir)
		// ENOTDIR is no passing over: the directory was listed as one.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if err := fail(next.dir, err); err != nil {
				return err
			}
			continue
		}
		mark, err := visit(next.dir, entries, next.mark)
		if err != nil {
			return err
		}
		// Pushed in reverse, the directories are walked in name order.
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() && entries[i].Name() != dotGit {
				stack = append(stack, pending{dir: filepath.Join(next.dir, entries[i].Name()), mark: mark})
			}
		}
	}
	return nil
}

// listDirectoryNoFollow answers the entries of dir, an absolute path, in name order.
// A symbolic link at dir or on the way to it fails the listing.
func listDirectoryNoFollow(dir string) ([]fs.DirEntry, error) {
	rel, err := filepath.Rel("/", dir)
	if err != nil {
		return nil, err
	}
	var file *os.File
	for {
		// Without O_NONBLOCK a fifo that took the directory's place would hold the open; listing it fails instead.
		file, err = beneath.OpenBeneath("/", rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		// A signal can interrupt the open on a network or FUSE mount.
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return nil, &fs.PathError{Op: "open", Path: dir, Err: errno}
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	entries, err := file.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

// trimLineEnds answers content without trailing newlines and carriage returns: the path git reads from such a file.
func trimLineEnds(content []byte) string {
	return strings.TrimRight(string(content), "\r\n")
}

// joinRelative answers path, resolved against dir when it is relative, cleaned.
// A `..` after a symbolic link leads to the parent of what the link resolves to, as the filesystem reads it.
// Every other link stays named in the answer.
func joinRelative(dir, path string) string {
	joined := dir
	if filepath.IsAbs(path) {
		joined = "/"
	}
	for _, name := range strings.Split(path, "/") {
		if name == ".." {
			if info, err := os.Lstat(joined); err == nil && info.Mode()&fs.ModeSymlink != 0 {
				// A link that resolves to nothing is cleaned by text: no git directory lies through it.
				if resolved, err := filepath.EvalSymlinks(joined); err == nil {
					joined = resolved
				}
			}
		}
		joined = filepath.Join(joined, name)
	}
	return joined
}

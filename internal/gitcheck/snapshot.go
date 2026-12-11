// snapshot.go walks a start's git_check trees before the program starts.
// It records their git places, the git directories those places name and each one's redirect paths.
// The walk arms a watch on each path the watch judges, each before the listing or read it covers.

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
	// homes expands the `~` of a path a config file names.
	homes homeDirectories
	// places maps the path of each recorded place to its record: the .git entry, or the bare layout's directory.
	places map[string]recorded
	// gitDirs are the git directories the trees' places name, each once, in the order they were found.
	gitDirs []gitDirectory
	// redirects maps each recorded redirect path to its record.
	redirects map[string]recorded
	// directories maps each directory on the way to a judged path to its identity as the snapshot found it.
	// A link among them is identified by its target.
	directories map[string]identity
	// unreadable maps each directory the walk could not read, and the start can write, to its state.
	unreadable map[string]unreadableState
	// watches maps each watch descriptor the snapshot armed to every role it serves, since one inode has one descriptor.
	watches map[int32][]watchRole
	// arming is the state of the snapshot's arming of watches, and nil once the snapshot is done.
	arming *arming
	// handed holds the new name of each path a Judgment's Rename renamed, which neither judging function judges again.
	handed []string
}

// Entries answers the names of the git_check entries whose trees the record holds, in the order of the trees.
func (record *Record) Entries() []string {
	names := make([]string, 0, len(record.trees))
	for _, tree := range record.trees {
		names = append(names, tree.Name)
	}
	return names
}

// unreadableState is what a directory the walk could not read is recorded and compared by.
// Its change time moves with each chmod and each entry added to, removed from or renamed in the directory.
type unreadableState struct {
	device, inode uint64
	mode          fs.FileMode
	changed       int64
}

// unreadableStateOf answers the state info gives of a directory the walk could not read.
func unreadableStateOf(info fs.FileInfo) unreadableState {
	device, inode, changed := fileNumbers(info)
	return unreadableState{device: device, inode: inode, mode: info.Mode(), changed: changed}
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
	// bases are the directories a relative core.hooksPath in its config resolves against:
	// the work tree of each place naming it, or a bare layout's directory, each git directory those places name,
	// and each work tree the core.worktree of one of those git directories names.
	bases []string
	// hookDirectories are its hooks and each directory its config's core.hooksPath names, as the snapshot found them.
	hookDirectories []string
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
// It parses each git directory's config files, whether or not the start can write them, and follows the paths they name.
// A place or git directory found under several trees is recorded once, under the first tree that holds it.
// It cannot read a directory it cannot list, or one in which it cannot lstat a listed name.
// Such a directory below a tree's root is not walked.
// Where the start can write it, it is recorded by its device, inode, mode and change time.
// It fails at a tree's root it cannot read, at the first path it cannot read and at a config file it cannot parse.
// It also fails at a config file larger than 16 MiB and at a `~<user>/` path naming an unknown user.
// So does an include chain that loops or is more than 10 includes deep.
// So do one git directory's includes that name more than 10000 files or hold more than 64 MiB.
// Each failure names the tree's entry.
// addWatch, where not nil, arms the watches that judge each change from here on.
// Each is armed before what it covers is listed or read.
// The watches cover a walked directory and a git directory with its commondir, config and config.worktree.
// They cover its hook directories, a recorded .git file and redirect file.
// They also cover the directories above a path outside the walked directories.
// A directory it refuses for lack of read permission is recorded as one the walk cannot read.
// A path it reports gone or no longer a directory is passed over.
// Any other failure of addWatch stops the snapshot and is answered as it is, without the tree's entry.
// So does a refusal for lack of read permission outside the walked directories.
func Snapshot(
	trees []grants.GitCheckTree, resolved []grants.PathGrant, mounts []grants.ReadOnlyMount, addWatch AddWatch,
) (*Record, error) {
	record := &Record{
		judge: judge{resolved: resolved, mounts: mounts}, trees: trees, homes: hostHomeDirectories(),
		places: map[string]recorded{}, redirects: map[string]recorded{}, directories: map[string]identity{},
		unreadable: map[string]unreadableState{}, watches: map[int32][]watchRole{}, arming: newArming(addWatch),
	}
	seen := map[string]bool{}
	// named maps each git directory a place names to its index in record.gitDirs.
	named := map[string]int{}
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
		fail := func(dir string, err error) error {
			listErr := fmt.Errorf("list %s: %w", dir, err)
			if dir == tree.Path {
				return listErr
			}
			return record.recordUnreadable(dir, listErr)
		}
		if err := walkTree(tree.Path, visit, fail, record.walkedWatch(tree.Name)); err != nil {
			return nil, snapshotFailure(tree.Name, err)
		}
	}
	// Every place naming a git directory is known now, so each one's config resolves against all their work trees.
	for i := range record.gitDirs {
		if err := record.recordGitDirectory(&record.gitDirs[i]); err != nil {
			return nil, snapshotFailure(record.gitDirs[i].entry, err)
		}
	}
	record.arming = nil
	return record, nil
}

// recordUnreadable records dir, a directory the walk could not list or lstat names in, where the start can write it.
// It answers cause, why the walk could not read dir, where dir is no longer a directory it can lstat.
func (record *Record) recordUnreadable(dir string, cause error) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return cause
	}
	writable, err := record.judge.canWrite(dir)
	if err != nil {
		return err
	}
	if writable {
		record.unreadable[dir] = unreadableStateOf(info)
	}
	return nil
}

// recordPlace records found, a place in the tree of entry, where the start can write it.
// It then notes each git directory the place names in record.gitDirs, the first time under entry, with the place's bases.
func (record *Record) recordPlace(entry string, found place, named map[string]int) error {
	writable, err := record.judge.canWrite(found.target())
	if err != nil {
		return err
	}
	if writable {
		if !found.bare && found.kind.IsRegular() {
			if err := record.armFile(entry, found.path); err != nil {
				return err
			}
		}
		placeIdentity, err := record.judge.identityOf(found.path)
		if err != nil {
			return err
		}
		record.places[found.path] = recorded{entry: entry, identity: placeIdentity}
		if err := record.recordDirectoriesAbove(found.path); err != nil {
			return err
		}
	}
	gitDirs, err := gitDirectoriesOf(found, func(dir string) error { return record.armGitDirectory(entry, dir) })
	if err != nil {
		return err
	}
	workTree := filepath.Dir(found.path)
	if found.bare {
		workTree = found.path
	}
	bases := append([]string{workTree}, gitDirs...)
	// A linked worktree's core.worktree lies in its own git directory, and the core.hooksPath in the common one.
	for _, gitDir := range gitDirs {
		for _, name := range []string{"config", "config.worktree"} {
			if err := record.armFile(entry, filepath.Join(gitDir, name)); err != nil {
				return err
			}
		}
		bases = append(bases, worktreesNamedIn(gitDir)...)
	}
	for _, gitDir := range gitDirs {
		index, known := named[gitDir]
		if !known {
			index = len(record.gitDirs)
			named[gitDir] = index
			record.gitDirs = append(record.gitDirs, gitDirectory{entry: entry, path: gitDir})
		}
		record.noteGitIndex(gitDir, index)
		for _, base := range bases {
			if !slices.Contains(record.gitDirs[index].bases, base) {
				record.gitDirs[index].bases = append(record.gitDirs[index].bases, base)
			}
		}
	}
	return nil
}

// recordGitDirectory records gitDir's redirect paths the start can write:
// its config, config.worktree and commondir, each file its config files include,
// and its hooks and each directory core.hooksPath names, with each entry directly in them.
func (record *Record) recordGitDirectory(gitDir *gitDirectory) error {
	named, err := follower{homes: record.homes, strict: true}.namedPaths(gitDir.path, gitDir.bases)
	if err != nil {
		return err
	}
	paths := slices.Concat([]string{
		filepath.Join(gitDir.path, "config"), filepath.Join(gitDir.path, "config.worktree"),
		filepath.Join(gitDir.path, "commondir"),
	}, named.files)
	gitDir.hookDirectories = append([]string{filepath.Join(gitDir.path, "hooks")}, named.hookDirectories...)
	for _, hooks := range gitDir.hookDirectories {
		if err := record.armHookDirectory(gitDir.entry, hooks); err != nil {
			return err
		}
		// A hooks directory may be a link to a directory that holds nothing yet, which no redirect path lies below.
		if err := record.recordDirectoriesFrom(hooks); err != nil {
			return err
		}
		listed, err := listHooks(hooks)
		if err != nil {
			return err
		}
		paths = append(append(paths, hooks), listed...)
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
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
		if err := record.armRedirectPath(gitDir.entry, path); err != nil {
			return err
		}
		pathIdentity, err := record.judge.identityOf(path)
		if err != nil {
			return err
		}
		record.redirects[path] = recorded{entry: gitDir.entry, identity: pathIdentity}
		gitDir.recorded = append(gitDir.recorded, path)
	}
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
	var found []place
	if kind, held := kinds[dotGit]; held {
		found = append(found, place{path: filepath.Join(dir, dotGit), kind: kind})
	}
	if holdsBareLayout(func(name string) bool {
		_, held := kinds[name]
		return held
	}) {
		found = append(found, place{path: dir, bare: true})
	}
	return found
}

// holdsBareLayout reports whether a directory is a bare layout, holds telling whether it has an entry of a name.
func holdsBareLayout(holds func(name string) bool) bool {
	return holds("HEAD") && (holds("objects") && holds("refs") || holds("commondir"))
}

// gitDirectoriesOf answers the git directories found names, the common directories its commondir chain names included.
// A .git directory or a bare layout names itself, and a .git link to anything but a regular file its target.
// A .git file, or a link to one, names the directory its gitdir: line names, resolved against the .git entry's directory.
// A .git of another type, or a file without a gitdir: line, names none.
// It calls armGitDirectory on each git directory it finds, before it reads that directory's commondir.
func gitDirectoriesOf(found place, armGitDirectory func(dir string) error) ([]string, error) {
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
	if err := armGitDirectory(first); err != nil {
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
		if err := armGitDirectory(next); err != nil {
			return nil, err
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
// A non-nil addWatch arms each directory for names before it is listed.
// A directory it reports gone or no longer a directory is passed over.
// One it refuses for lack of read permission goes to fail.
// Any other failure of it stops the walk as a watchFailure.
func walkTree(
	root string, visit func(dir string, entries []fs.DirEntry, mark bool) (bool, error), fail func(dir string, err error) error,
	addWatch AddWatch,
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
		if addWatch != nil {
			if _, err := addWatch(next.dir, WatchNames); err != nil {
				switch {
				case isMissing(err):
				case errors.Is(err, syscall.EACCES):
					if err := fail(next.dir, err); err != nil {
						return err
					}
				default:
					return &watchFailure{err}
				}
				continue
			}
		}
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
// So does a directory in which its first name cannot be lstat-ed, as one with read but no search permission.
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
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	if len(entries) > 0 {
		// A name removed since the listing says nothing of the directory's permissions.
		if _, err := os.Lstat(filepath.Join(dir, entries[0].Name())); err != nil && !isMissing(err) {
			return nil, err
		}
	}
	return entries, nil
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

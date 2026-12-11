// watch.go arms the watches a start's git_check trees are watched with, as the snapshot walks them.
// It also keeps the table that says what each watch descriptor stands for.

package gitcheck

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/Knatte18/tenter/internal/grants"
)

// WatchKind is what a watch asks to be told of.
type WatchKind int

const (
	// WatchNames asks for a directory's name events: names created, moved in, moved out or removed.
	WatchNames WatchKind = 0
	// WatchWrites asks for a file's writes and attribute changes.
	WatchWrites WatchKind = 1
)

// AddWatch adds one watch on path, for kind, and answers its descriptor.
// One inode has one descriptor, however many paths lead to it.
// It fails with the error the kernel gave.
// That is ENOENT or ENOTDIR for a path gone or no longer a directory.
// It is EACCES for a directory it cannot read, and ENOSPC for a limit reached.
type AddWatch func(path string, kind WatchKind) (int32, error)

// watchRoleKind is one thing a watch descriptor can stand for.
type watchRoleKind int

const (
	// roleWalked is a directory the snapshot's walk lists.
	roleWalked watchRoleKind = iota
	// roleGitDirectory is a recorded git directory.
	roleGitDirectory
	// roleHookDirectory is a recorded hooks directory or a directory core.hooksPath names.
	roleHookDirectory
	// roleAncestor is a directory above, or holding, a recorded path outside the walked directories.
	roleAncestor
	// roleFile is a recorded file watched by itself.
	roleFile
)

// watchRole is one role of a watch descriptor, with the path it stands for there and the entry whose tree it serves.
// Its fields are exported for the encoding of the record.
type watchRole struct {
	Kind  watchRoleKind
	Path  string
	Entry string
	// GitIndex is the index among the record's git directories of a roleGitDirectory, and -1 until it is known.
	GitIndex int
}

// armedKey tells a watch armed once for a path and role from one asked for again.
type armedKey struct {
	path string
	kind watchRoleKind
}

// arming is the state of the watches one snapshot arms.
type arming struct {
	add AddWatch
	// armed maps each path armed for a role to its descriptor.
	armed map[armedKey]int32
	// walked holds each directory armed as a walked directory.
	walked map[string]bool
	// gitOrHook holds each directory armed as a git directory or a hook directory.
	gitOrHook map[string]bool
	// gitDescriptors maps each git directory armed to its descriptor.
	gitDescriptors map[string]int32
}

// newArming answers the state of a snapshot that arms through add, which is nil for none.
func newArming(add AddWatch) *arming {
	return &arming{
		add: add, armed: map[armedKey]int32{}, walked: map[string]bool{}, gitOrHook: map[string]bool{},
		gitDescriptors: map[string]int32{},
	}
}

// refusal is a failure that stops the snapshot and reaches its caller as it is:
// an AddWatch failure, which the caller words, or a line of its own.
type refusal struct {
	err error
	// path is the path a line of its own refuses, and empty for an AddWatch failure.
	path string
}

func (failure *refusal) Error() string { return failure.err.Error() }

func (failure *refusal) Unwrap() error { return failure.err }

// snapshotFailure answers err, met in the tree of entry, as the snapshot's failure.
// A refusal is answered unwrapped.
func snapshotFailure(entry string, err error) error {
	var failure *refusal
	if errors.As(err, &failure) {
		return failure.err
	}
	return fmt.Errorf("tenter: the git check %s cannot record its tree: %w", entry, err)
}

// armWatch adds a watch of kind on path for role, unless the snapshot arms none or armed path for that role before.
// It answers the descriptor, and records role under it.
// It answers the failure of the AddWatch as it is.
func (record *Record) armWatch(path string, kind WatchKind, role watchRole) (int32, bool, error) {
	state := record.arming
	if state == nil || state.add == nil {
		return 0, false, nil
	}
	key := armedKey{path: path, kind: role.Kind}
	if id, done := state.armed[key]; done {
		return id, true, nil
	}
	id, err := state.add(path, kind)
	if err != nil {
		return 0, false, err
	}
	state.armed[key] = id
	roles := record.watches[id]
	record.watches[id] = append(roles, role)
	switch role.Kind {
	case roleWalked:
		state.walked[path] = true
	case roleGitDirectory, roleHookDirectory:
		state.gitOrHook[path] = true
	}
	return id, true, nil
}

// addRole records role under the watch descriptor id, replacing a role of the same kind and path.
func (record *Record) addRole(id int32, role watchRole) {
	roles := record.watches[id]
	for i := range roles {
		if roles[i].Kind == role.Kind && roles[i].Path == role.Path {
			roles[i] = role
			return
		}
	}
	record.watches[id] = append(roles, role)
}

// setWalkedRole records path as the walked directory the descriptor id stands for, replacing an earlier walked role.
// A directory moved within a tree is thereby judged under its new path.
func (record *Record) setWalkedRole(id int32, path, entry string) {
	roles := slices.DeleteFunc(record.watches[id], func(role watchRole) bool { return role.Kind == roleWalked })
	record.watches[id] = append(roles, watchRole{Kind: roleWalked, Path: path, Entry: entry, GitIndex: -1})
}

// dropRolesAtOrBeneath removes each role whose path is path or lies beneath it, and each descriptor left with none.
func (record *Record) dropRolesAtOrBeneath(path string) {
	for id, roles := range record.watches {
		kept := slices.DeleteFunc(roles, func(role watchRole) bool { return liesAtOrBeneath(role.Path, path) })
		if len(kept) == 0 {
			delete(record.watches, id)
		} else {
			record.watches[id] = kept
		}
	}
}

// treeHolding answers the tree whose directory is path or lies above it.
func (record *Record) treeHolding(path string) (grants.GitCheckTree, bool) {
	for _, tree := range record.trees {
		if liesAtOrBeneath(path, tree.Path) {
			return tree, true
		}
	}
	return grants.GitCheckTree{}, false
}

// armOrRefuse arms path as armWatch does, and passes over a path gone or no longer a directory.
// A failure for lack of read permission, or any other, stops the snapshot as a refusal.
// The answer says whether the path is armed for the role.
func (record *Record) armOrRefuse(path string, kind WatchKind, role watchRole) (int32, bool, error) {
	id, armed, err := record.armWatch(path, kind, role)
	switch {
	case err == nil:
		return id, armed, nil
	case isMissing(err):
		return 0, false, nil
	case errors.Is(err, syscall.EACCES):
		return 0, false, &refusal{err: fmt.Errorf(
			"tenter: the git check %s cannot watch %s for lack of read permission", role.Entry, path)}
	}
	return 0, false, &refusal{err: err}
}

// walkedWatch answers the AddWatch the walk of entry's tree arms its directories with, or nil where nothing is armed.
func (record *Record) walkedWatch(entry string) AddWatch {
	if record.arming.add == nil {
		return nil
	}
	return func(path string, kind WatchKind) (int32, error) {
		id, _, err := record.armWatch(path, kind, watchRole{Kind: roleWalked, Path: path, Entry: entry})
		return id, err
	}
}

// armGitDirectory arms dir, a git directory of entry's tree, for names, and its commondir where it is a regular file.
// A git directory outside every walked directory also gets the directories above it armed.
func (record *Record) armGitDirectory(entry, dir string) error {
	role := watchRole{Kind: roleGitDirectory, Path: dir, Entry: entry, GitIndex: -1}
	id, armed, err := record.armOrRefuse(dir, WatchNames, role)
	if err != nil {
		return err
	}
	if armed {
		record.arming.gitDescriptors[dir] = id
	}
	if err := record.armFile(entry, filepath.Join(dir, "commondir")); err != nil {
		return err
	}
	if record.arming.add == nil || record.arming.walked[filepath.Dir(dir)] {
		return nil
	}
	return record.armAbove(entry, dir)
}

// noteGitIndex records index, the place of gitDir among the record's git directories, in the role gitDir was armed in.
func (record *Record) noteGitIndex(gitDir string, index int) {
	id, armed := record.arming.gitDescriptors[gitDir]
	if !armed {
		return
	}
	roles := record.watches[id]
	for i := range roles {
		if roles[i].Kind == roleGitDirectory && roles[i].Path == gitDir {
			roles[i].GitIndex = index
		}
	}
}

// armHookDirectory arms hooks, a hook directory of entry's tree, for names.
func (record *Record) armHookDirectory(entry, hooks string) error {
	_, _, err := record.armOrRefuse(hooks, WatchNames, watchRole{Kind: roleHookDirectory, Path: hooks, Entry: entry})
	return err
}

// armFile arms path, where it is a regular file, for writes and attribute changes.
func (record *Record) armFile(entry, path string) error {
	if record.arming.add == nil {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	_, _, err = record.armOrRefuse(path, WatchWrites, watchRole{Kind: roleFile, Path: path, Entry: entry})
	return err
}

// armRedirectPath arms path, a redirect path of entry's tree the start can write, as far as it is watched alone:
// a regular file by itself, and the directory it lies in where no walked, git or hook directory is that one.
func (record *Record) armRedirectPath(entry, path string) error {
	if record.arming.add == nil {
		return nil
	}
	if err := record.armFile(entry, path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if record.arming.walked[dir] || record.arming.gitOrHook[dir] {
		return nil
	}
	// A directory that is missing is watched through its nearest existing ancestor.
	for _, err := os.Lstat(dir); isMissing(err) && dir != filepath.Dir(dir); _, err = os.Lstat(dir) {
		dir = filepath.Dir(dir)
	}
	if _, _, err := record.armOrRefuse(dir, WatchNames, watchRole{Kind: roleAncestor, Path: dir, Entry: entry}); err != nil {
		return err
	}
	return record.armAbove(entry, dir)
}

// armAbove arms each existing directory above dir, for names, as an ancestor of a path outside the walked directories.
// It stops after the first walked directory, and before the first directory the start cannot write.
func (record *Record) armAbove(entry, dir string) error {
	for child := dir; child != filepath.Dir(child); {
		parent := filepath.Dir(child)
		writable, err := record.judge.canWrite(parent)
		if err != nil {
			return err
		}
		if !writable {
			return nil
		}
		role := watchRole{Kind: roleAncestor, Path: parent, Entry: entry}
		if _, _, err := record.armOrRefuse(parent, WatchNames, role); err != nil {
			return err
		}
		if record.arming.walked[parent] {
			return nil
		}
		child = parent
	}
	return nil
}

//go:build linux

// watch_linux.go watches, from the parent, the directories that hold a start's read-only paths and pins.
// A host process that replaces, removes or renames one of them detaches its mount, so the watch ends the start.
// It also watches the directories where a forbidden element would appear, and ends the start when one does.
// It adds each watch on a directory it has opened without following a link, and records which file that was.
// Once the start has ended, it renames aside each forbidden element that exists, following no link to it.
// It also renames aside each path the git check finds, relative to its directory opened without following a link.
// That rename restores the owner's permissions on each directory it owns from the git_check entry's path down.
// It words the git check's lines.
// It also holds the git check's watcher loop, which judges the trees' changes as they happen.
// On a finding the loop ends the start, and only then renames what it found.

package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

// replaceEvents are the inotify events of an entry made, removed or moved in a watched directory.
// An element appearing by create, mkdir, mknod, link, symlink or rename is among them.
const replaceEvents = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO

// appearEvents are the events of replaceEvents that make a name appear.
const appearEvents = unix.IN_CREATE | unix.IN_MOVED_TO

// watchBufferSize is the room of one read of the watch's events.
const watchBufferSize = 64 * (unix.SizeofInotifyEvent + unix.NAME_MAX + 1)

// forbiddenSuffix opens the suffix of the name a forbidden element is renamed aside to, before its random hex.
const forbiddenSuffix = ".tenter-forbidden-"

// replaceWatch is the parent's inotify watch on the directories holding a start's read-only paths and pins.
// It also watches the directories where a forbidden element would appear.
type replaceWatch struct {
	// file reads the watch's events.
	file *os.File
	// watched maps each watch descriptor to the watched names in its directory, each with its path.
	watched map[int32]map[string]string
	// forbidden maps each watch descriptor to the forbidden elements in its directory, by name.
	forbidden map[int32]map[string]tenter.ForbiddenPath
	// paths lists every read-only path, pin and watched forbidden element, sorted, for the line of a lost event.
	paths []string
	// directories are the watched directories, each with the file it was when its watch was added.
	directories []watchedDirectory
	// replaced carries the error that ends the start, at the first replace, appearance or lost event.
	replaced chan error
	// done closes once the reading of events has stopped.
	done chan struct{}
}

// watchReadOnlyPaths watches the directory of each read-only mount and pin of plan, and answers the watch.
// It also watches the directory of each forbidden element of plan marked watched.
// It answers nil for a plan with none of them.
// It follows no link to a directory, so it refuses one a link now leads to.
// It refuses a watch the kernel refuses, naming the path when the refused watch is a directory's.
// A refusal at an inotify limit also names the settings that bound inotify.
func watchReadOnlyPaths(plan tenter.ReadOnlyPlan) (*replaceWatch, error) {
	replaced := slices.Clone(plan.Pins)
	for _, mount := range plan.Mounts {
		replaced = append(replaced, mount.Path)
	}
	var appearing []tenter.ForbiddenPath
	for _, element := range plan.Forbidden {
		if element.Watched {
			appearing = append(appearing, element)
		}
	}
	if len(replaced) == 0 && len(appearing) == 0 {
		return nil, nil
	}
	paths := slices.Clone(replaced)
	for _, element := range appearing {
		paths = append(paths, element.Element)
	}
	slices.Sort(paths)
	descriptor, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, watchRefusal("start the watch on the read-only paths and pins", err)
	}
	watch := &replaceWatch{
		file:      os.NewFile(uintptr(descriptor), "read-only path watch"),
		watched:   map[int32]map[string]string{},
		forbidden: map[int32]map[string]tenter.ForbiddenPath{},
		paths:     paths,
		replaced:  make(chan error, 1),
		done:      make(chan struct{}),
	}
	addWatch := func(path, what string) (int32, error) {
		dir := filepath.Dir(path)
		watchDescriptor, identity, err := addDirectoryWatch(descriptor, dir)
		if err != nil {
			watch.file.Close()
			return 0, watchRefusal(fmt.Sprintf("watch the directory %s for the %s %s", dir, what, path), err)
		}
		if held := (watchedDirectory{dir, identity}); !slices.Contains(watch.directories, held) {
			watch.directories = append(watch.directories, held)
		}
		return watchDescriptor, nil
	}
	for _, path := range replaced {
		watchDescriptor, err := addWatch(path, "read-only path or pin")
		if err != nil {
			return nil, err
		}
		if watch.watched[watchDescriptor] == nil {
			watch.watched[watchDescriptor] = map[string]string{}
		}
		watch.watched[watchDescriptor][filepath.Base(path)] = path
	}
	for _, element := range appearing {
		watchDescriptor, err := addWatch(element.Element, "forbidden path")
		if err != nil {
			return nil, err
		}
		if watch.forbidden[watchDescriptor] == nil {
			watch.forbidden[watchDescriptor] = map[string]tenter.ForbiddenPath{}
		}
		watch.forbidden[watchDescriptor][filepath.Base(element.Element)] = element
	}
	go watch.readEvents()
	return watch, nil
}

// addDirectoryWatch adds a watch of replaceEvents on the directory dir to instance, an inotify descriptor.
// It follows no link to dir.
// It answers the watch descriptor and the identity of the directory the watch holds.
func addDirectoryWatch(instance int, dir string) (int32, tenter.FileIdentity, error) {
	directory, err := openFollowingNoLink(dir, unix.O_DIRECTORY)
	if err != nil {
		return 0, tenter.FileIdentity{}, err
	}
	defer unix.Close(directory)
	found, err := entryOf(directory)
	if err != nil {
		return 0, tenter.FileIdentity{}, err
	}
	// The descriptor's /proc/self/fd entry names the opened directory, whatever stands at its path now.
	watchDescriptor, err := unix.InotifyAddWatch(instance, fmt.Sprintf("/proc/self/fd/%d", directory),
		replaceEvents|unix.IN_ONLYDIR)
	return int32(watchDescriptor), found.Identity, err
}

// watchedDirectories answers the directories the watch holds, and none without a watch.
func (watch *replaceWatch) watchedDirectories() []watchedDirectory {
	if watch == nil {
		return nil
	}
	return watch.directories
}

// watchRefusal answers the failure err of step, a step of the watch.
// A failure at an inotify limit also names the settings that bound inotify.
func watchRefusal(step string, err error) error {
	refusal := fmt.Errorf("tenter: %s: %w", step, err)
	advice := "way forward: raise `fs.inotify.max_user_watches` or `fs.inotify.max_user_instances`"
	// The kernel answers ENOSPC at the limit on watches.
	// It answers EMFILE at the limit on instances, and at the process's limit on open files.
	switch {
	case errors.Is(err, unix.EMFILE):
		advice += ", or the process's limit on open files"
	case !errors.Is(err, unix.ENOSPC):
		return refusal
	}
	return fmt.Errorf("%w; %s", refusal, advice)
}

// readEvents reads the watch's events until a read of its file fails.
// It sends the error of the first replace, appearance or lost event on replaced, and then stops reading.
// It closes done as it stops.
func (watch *replaceWatch) readEvents() {
	defer close(watch.done)
	buffer := make([]byte, watchBufferSize)
	for {
		count, err := watch.file.Read(buffer)
		// The file fails its read once it is closed or its read deadline has passed.
		if err != nil {
			return
		}
		if replaced := watch.replacedIn(buffer[:count]); replaced != nil {
			watch.replaced <- replaced
			return
		}
	}
}

// replacedIn answers the error that ends the start for events, the bytes of one read of the watch.
// It answers nil when no event names a watched entry, none makes a forbidden element appear and none reports lost events.
func (watch *replaceWatch) replacedIn(events []byte) error {
	for len(events) >= unix.SizeofInotifyEvent {
		var watchDescriptor int32
		var mask uint32
		var name string
		watchDescriptor, mask, name, events = nextInotifyEvent(events)
		if mask&unix.IN_Q_OVERFLOW != 0 {
			return fmt.Errorf("tenter: the watch on the read-only paths and pins lost events, "+
				"so a process outside the start may have replaced one; the start is ended; check each of %s",
				strings.Join(watch.paths, ", "))
		}
		if element, forbidden := watch.forbidden[watchDescriptor][name]; forbidden && mask&appearEvents != 0 {
			return fmt.Errorf("tenter: %s appeared inside the start, where missing: forbid on %s keeps it from appearing; "+
				"the start is ended", element.Element, strings.Join(element.Names, ", "))
		}
		if path, watched := watch.watched[watchDescriptor][name]; watched {
			return fmt.Errorf("tenter: a process outside the start replaced, removed or renamed %s, "+
				"a read-only path or pin, so its mount no longer holds; the start is ended; "+
				"check the entry at %s, which the program may have written", path, path)
		}
	}
	return nil
}

// nextInotifyEvent splits the first event off events, at least one event long.
// It answers the event's watch descriptor, mask and name, and the bytes after it.
func nextInotifyEvent(events []byte) (watchDescriptor int32, mask uint32, name string, rest []byte) {
	watchDescriptor = int32(binary.NativeEndian.Uint32(events[0:4]))
	mask = binary.NativeEndian.Uint32(events[4:8])
	end := unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(events[12:16]))
	name = string(bytes.TrimRight(events[unix.SizeofInotifyEvent:end], "\x00"))
	return watchDescriptor, mask, name, events[end:]
}

// replacements answers the channel that carries the error ending the start.
// Without a watch it answers nil, which carries nothing.
func (watch *replaceWatch) replacements() <-chan error {
	if watch == nil {
		return nil
	}
	return watch.replaced
}

// lastReplacement stops the reading of events and answers the error of a replace, appearance or lost event.
// It covers an event the kernel queued before the call that nothing has read yet.
// It answers nil without such an event, and without a watch.
// It must not follow a receive from the channel of replacements, which takes the error with it.
func (watch *replaceWatch) lastReplacement() error {
	if watch == nil {
		return nil
	}
	// A deadline in the past fails the reader's blocked read, so the reader stops.
	_ = watch.file.SetReadDeadline(time.Unix(1, 0))
	<-watch.done
	select {
	case replaced := <-watch.replaced:
		return replaced
	default:
	}
	connection, err := watch.file.SyscallConn()
	if err != nil {
		return fmt.Errorf("tenter: read the watch on the read-only paths and pins: %w", err)
	}
	var replaced error
	// Control runs whatever the read deadline, and a read of the nonblocking descriptor fails once no event is left.
	err = connection.Control(func(descriptor uintptr) {
		buffer := make([]byte, watchBufferSize)
		for replaced == nil {
			count, err := unix.Read(int(descriptor), buffer)
			if err != nil {
				return
			}
			replaced = watch.replacedIn(buffer[:count])
		}
	})
	if err != nil {
		return fmt.Errorf("tenter: read the watch on the read-only paths and pins: %w", err)
	}
	return replaced
}

// close ends the watch, which has nothing to end without one.
func (watch *replaceWatch) close() {
	if watch != nil {
		watch.file.Close()
	}
}

// changesBeforeTheWatch answers a line for each change to plan's paths that no event of the watch reports.
// Such a change is made between the paths' resolution and the watch.
// It runs once the watch is armed and before any process of the start runs.
// Each forbidden element that exists is renamed aside.
// A mount or pin that is a link is a change, since a resolved path holds none.
func changesBeforeTheWatch(plan tenter.ReadOnlyPlan) []error {
	lines := renameForbiddenAside(plan.Forbidden)
	paths := slices.Clone(plan.Pins)
	for _, mount := range plan.Mounts {
		paths = append(paths, mount.Path)
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		// A path that is gone fails its mount.
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			lines = append(lines, fmt.Errorf("tenter: a process outside the start put a link at %s, "+
				"a read-only path or pin, while the start was being prepared, so the program is not started; "+
				"check where the link leads", path))
		}
	}
	return lines
}

// renameForbiddenAside renames aside each element of forbidden that exists, and answers a line for each.
// It runs once no confined process remains, so nothing of the start can occupy the new name first.
// The new name is the element's name followed by forbiddenSuffix and random hex, in the same directory.
// The rename replaces nothing: a new name that exists draws another.
// The line of a renamed element names the entries that forbid it and both names.
// The line of a rename that fails names the element and says to run no git where it leads.
// So does the line of an element whose existence cannot be told, as below a directory without search permission.
// So does the line of an element with a link now in the place of a directory above it, whose target is left as it is.
func renameForbiddenAside(forbidden []tenter.ForbiddenPath) []error {
	var lines []error
	for _, element := range forbidden {
		if line := renameForbiddenElementAside(element); line != nil {
			lines = append(lines, line)
		}
	}
	return lines
}

// printForbiddenRenames renames aside each element of forbidden that exists, and prints the line of each at at.
// It ends a start refused before its child starts.
func printForbiddenRenames(forbidden []tenter.ForbiddenPath, at mountPoint) {
	for _, line := range renameForbiddenAside(forbidden) {
		at.printLine(line)
	}
}

// renameForbiddenElementAside renames element aside where it exists and answers its line, or nil where it does not.
// It reaches the element's directory without following a link, so a link put on the way renames nothing it leads to.
func renameForbiddenElementAside(element tenter.ForbiddenPath) error {
	entries := strings.Join(element.Names, ", ")
	parent, name := filepath.Dir(element.Element), filepath.Base(element.Element)
	directory, err := openFollowingNoLink(parent, unix.O_DIRECTORY)
	if err == nil {
		defer unix.Close(directory)
		var info unix.Stat_t
		err = unix.Fstatat(directory, name, &info, unix.AT_SYMLINK_NOFOLLOW)
	}
	switch {
	// ENOTDIR is the answer for an element below a file.
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
		return nil
	case errors.Is(err, unix.ELOOP):
		return fmt.Errorf("tenter: a link took the place of a directory above %s, where missing: forbid on %s "+
			"keeps it from appearing; run no git where it leads until you have checked it", element.Element, entries)
	case err != nil:
		return fmt.Errorf("tenter: check %s, where missing: forbid on %s keeps it from appearing: "+
			"%w; run no git where it leads until you have checked it", element.Element, entries, err)
	}
	aside, err := renameAsideInDirectory(directory, name)
	if err != nil {
		return fmt.Errorf("tenter: %s appeared during the start, where missing: forbid on %s "+
			"keeps it from appearing, and renaming it aside failed: %w; run no git where it leads until you remove it",
			element.Element, entries, err)
	}
	return fmt.Errorf("tenter: %s appeared during the start, where missing: forbid on %s "+
		"keeps it from appearing; it is renamed to %s; check what it holds before you run git where it leads",
		element.Element, entries, filepath.Join(parent, aside))
}

// renameAttempts is the most times renameAsideBeneath tries a rename the kernel refuses for permission.
const renameAttempts = 3

// Owner permission bits of a directory.
const (
	ownerSearch         = 0o100
	ownerWriteAndSearch = 0o300
)

// renameAsideBeneath renames path to its name followed by forbiddenSuffix and 16 random hex digits, in its directory.
// It opens that directory one name at a time from `/`, following no symbolic link, and renames relative to it.
// So a link on the way fails the rename instead of leading it into another tree.
// Root is the path of the git_check entry's tree.
// From root down, it restores the owner's search permission on each directory the process's uid owns.
// It also restores the owner's write permission on the directory it renames in.
// A directory above root, or owned by another uid, is never changed.
// An open or a rename refused for permission is tried again, restoring again, up to renameAttempts times in all.
// It renames with RENAME_NOREPLACE, draws new digits while the new name exists, and answers the new path.
func renameAsideBeneath(root, path string) (string, error) {
	parent, name := filepath.Dir(path), filepath.Base(path)
	var err error
	for range renameAttempts {
		var dir int
		dir, err = openDirectoryFollowingNoLink(root, parent)
		if err != nil {
			if !refusedForPermission(err) {
				return "", err
			}
			continue
		}
		if liesAtOrBeneathPath(parent, root) {
			restoreOwnerBits(dir, ownerWriteAndSearch)
		}
		var aside string
		aside, err = renameAsideInDirectory(dir, name)
		unix.Close(dir)
		if err == nil {
			return filepath.Join(parent, aside), nil
		}
		if !refusedForPermission(err) {
			break
		}
	}
	return "", err
}

// refusedForPermission reports whether err is the kernel refusing an open or a rename for permission.
func refusedForPermission(err error) bool {
	return errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)
}

// renameAsideInDirectory renames name in the directory dir, an open descriptor, to a name drawn by asideName.
// It draws again while the new name exists, and answers the new name.
func renameAsideInDirectory(dir int, name string) (string, error) {
	for {
		aside := asideName(name)
		err := unix.Renameat2(dir, name, dir, aside, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", err
		}
		return aside, nil
	}
}

// openDirectoryFollowingNoLink opens dir, a clean absolute path, as an O_PATH descriptor, one name at a time from `/`.
// A name on the way that is a symbolic link or no directory fails the open.
// Before it opens the next name in a directory at or below root, it restores that directory's owner search permission.
func openDirectoryFollowingNoLink(root, dir string) (int, error) {
	descriptor, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open /: %w", err)
	}
	current := "/"
	for _, name := range strings.Split(dir, "/") {
		if name == "" {
			continue
		}
		if liesAtOrBeneathPath(current, root) {
			restoreOwnerBits(descriptor, ownerSearch)
		}
		next, err := unix.Openat(descriptor, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(descriptor)
		if err != nil {
			return -1, fmt.Errorf("open %s without following a link: %w", dir, err)
		}
		descriptor = next
		current = filepath.Join(current, name)
	}
	return descriptor, nil
}

// restoreOwnerBits adds bits to the mode of the directory descriptor names, when the process's uid owns it.
// It changes the mode through the descriptor's /proc/self/fd entry, which an O_PATH descriptor allows.
// Fchmod and an open for reading need permission the process may lack.
// A failure changes nothing, and the open or rename that needed the permission fails on its own.
func restoreOwnerBits(descriptor int, bits uint32) {
	var info unix.Stat_t
	if unix.Fstat(descriptor, &info) != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&bits == bits {
		return
	}
	_ = unix.Chmod(fmt.Sprintf("/proc/self/fd/%d", descriptor), info.Mode&0o7777|bits)
}

// liesAtOrBeneathPath reports whether path, a clean absolute path, is root or lies beneath it.
func liesAtOrBeneathPath(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

// asideName answers name followed by forbiddenSuffix and 16 random hex digits.
func asideName(name string) string {
	random := make([]byte, 8)
	// crypto/rand's Read never fails.
	_, _ = rand.Read(random)
	return name + forbiddenSuffix + hex.EncodeToString(random)
}

// gitCheckLines answers a line for each of findings, the git check's.
// The line of a path renamed aside names the entry and both names.
// The line of a path the check could not settle names the entry, the path and the failure, and says to run no git there.
// The line of an index renamed for gitlink entries names each entry's path with its place, and the index's new name.
// It says to remove the places or drop the entries from the renamed index before moving the index back.
// The line of an index renamed because it cannot be read names why.
// Both warn that git reads a missing index as empty.
func gitCheckLines(findings []tenter.GitFinding) []error {
	const missingIndex = "since git reads a missing index as empty and a commit from it drops every path not added again"
	lines := make([]error, 0, len(findings))
	for _, found := range findings {
		switch {
		case found.Err != nil:
			lines = append(lines, fmt.Errorf("tenter: the git check %s could not settle %s: %w; "+
				"run no git where it leads until you have checked it", found.Entry, found.Path, found.Err))
		case len(found.Gitlinks) > 0:
			leads := make([]string, len(found.Gitlinks))
			for i, gitlink := range found.Gitlinks {
				leads[i] = fmt.Sprintf("the gitlink %s leading to the git place %s", gitlink, found.Places[i])
			}
			lines = append(lines, fmt.Errorf("tenter: the git check %s found %s, new in the index %s since the start; "+
				"the places cannot be renamed, so the index is renamed to %s; "+
				"before you run git there, remove the places or drop the gitlinks from the renamed index, "+
				"such as with `GIT_INDEX_FILE=%s git update-index --force-remove %s`, and then move the index back, %s",
				found.Entry, strings.Join(leads, ", "), found.Path, found.Aside, found.Aside,
				strings.Join(found.Gitlinks, " "), missingIndex))
		case found.Cause != nil:
			lines = append(lines, fmt.Errorf("tenter: the git check %s cannot read the index %s, which %w; "+
				"it is renamed to %s; check it before you move it back, %s",
				found.Entry, found.Path, found.Cause, found.Aside, missingIndex))
		default:
			lines = append(lines, fmt.Errorf("tenter: the git check %s found %s new or changed since the start; "+
				"it is renamed to %s; check what it holds before you run git where it leads",
				found.Entry, found.Path, found.Aside))
		}
	}
	return lines
}

// gitWatchReport is what the git watcher reported: the findings of a judgment or a line, or a step of the hold service.
type gitWatchReport struct {
	findings []tenter.GitFinding
	line     error
	// held reports a hold accepted, and released a hold refused or released.
	held, released bool
	// record is the encoded record the watcher hands tenter at the last release of a hold, or nil.
	record []byte
	// passedOver are the paths the watcher's re-record passed over.
	passedOver []string
	// stopAnswer is the watcher's answer to a last stop: stopAnswerEnding or stopAnswerHeld.
	stopAnswer string
}

// gitEventBatch is the bytes of one read of the watch's inotify descriptor, stamped with the drains answered before it.
type gitEventBatch struct {
	events []byte
	// drains counts the drains of the descriptor the reader had answered when it read the bytes.
	drains uint64
}

// gitWatch is the loop that judges, as they happen, the changes to a start's git_check trees, and renames what it finds.
type gitWatch struct {
	// record is the watcher's own copy of the snapshot, which the loop changes as it renames and walks.
	record *tenter.GitRecord
	// entries are the names of the git_check entries, for the lines.
	entries []string
	// appearing are the forbidden elements of the read-only plan marked watched; nil watches none.
	appearing []tenter.ForbiddenPath
	addWatch  tenter.GitAddWatch
	rename    tenter.GitRename
	// end ends the start, and returns once no process of the program is left or its wait for that has run out.
	// The loop renames a finding only after it, so no process of the program can undo the rename.
	end func()
	// report takes each judgment's findings or line, in the order they were found.
	report func(gitWatchReport)
	// holds is the hold service's state, or nil for a watch no hold ever reaches.
	holds *holdState
}

// arm watches the directory of each of appearing for names, and answers the first refusal.
func (watch gitWatch) arm() error {
	for _, element := range watch.appearing {
		if _, err := watch.addWatch(filepath.Dir(element.Element), tenter.GitWatchNames); err != nil {
			return err
		}
	}
	return nil
}

// run reads events until the channel closes, judging each and renaming what it finds.
// A lost event ends the start with a line.
// A watched forbidden element appearing ends the start and renames nothing, since its own rename follows the start.
// Any other event goes to the change judgment, and each directory that answers goes to the watched walk.
// Any finding ends the start before it is renamed, one that renames nothing included.
// A walk's refused watch ends the start too, with a line.
// end is called once, at the first cause; a later finding is renamed once judged.
// It judges each batch while holding the hold lock.
// It drops a batch while the hold service is busy, and one read before a drain the hold service asked for.
// The caller's changes are the hold service's to take.
// A batch read while a freeze check runs on a start a timed-out hold thawed waits for the check's end instead.
// A hold that arrives meanwhile waits until that batch is judged; later batches read under that hold are dropped.
func (watch gitWatch) run(events <-chan gitEventBatch) {
	// The kernel answers a directory already armed with its descriptor, which says where a forbidden element would appear.
	forbidden := map[int32]map[string]bool{}
	for _, element := range watch.appearing {
		descriptor, err := watch.addWatch(filepath.Dir(element.Element), tenter.GitWatchNames)
		if err != nil {
			continue
		}
		if forbidden[descriptor] == nil {
			forbidden[descriptor] = map[string]bool{}
		}
		forbidden[descriptor][filepath.Base(element.Element)] = true
	}
	ended := false
	end := func() {
		if !ended {
			ended = true
			watch.end()
		}
	}
	settle := func(judgment tenter.GitJudgment) {
		if judgment.Found() {
			end()
			watch.report(gitWatchReport{findings: judgment.Rename(watch.rename)})
		}
	}
	judgeBatch := func(batch []byte) {
		for len(batch) >= unix.SizeofInotifyEvent {
			var descriptor int32
			var mask uint32
			var name string
			descriptor, mask, name, batch = nextInotifyEvent(batch)
			if mask&unix.IN_Q_OVERFLOW != 0 {
				watch.report(gitWatchReport{line: gitWatchLostLine(watch.entries)})
				end()
				continue
			}
			if forbidden[descriptor][name] && mask&appearEvents != 0 {
				end()
				continue
			}
			change := tenter.GitChange{
				Watch: descriptor, Name: name, Directory: mask&unix.IN_ISDIR != 0, Appeared: mask&appearEvents != 0,
				Vanished: mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0, Written: mask&(unix.IN_MODIFY|unix.IN_ATTRIB) != 0,
			}
			judgment, walks := tenter.JudgeGitChange(watch.record, change, watch.addWatch)
			settle(judgment)
			for _, dir := range walks {
				judgment, err := tenter.WalkWatchedGitDirectory(watch.record, dir, watch.addWatch)
				settle(judgment)
				if err != nil {
					watch.report(gitWatchReport{line: err})
					end()
				}
			}
		}
	}
	for batch := range events {
		watch.judgeUnlessHeld(batch, judgeBatch)
	}
}

// judgeUnlessHeld has judge judge batch's bytes under the hold lock.
// A freeze check that no live hold waits for runs on a start a timed-out hold thawed.
// A batch read then holds the program's events, and waits for the check's end.
// A new hold waits until that batch is judged or dropped.
// Events that overflow the inotify queue meanwhile end the start as lost events.
// It is not judged when the hold service is busy or the batch is stale.
// A watch without a hold state judges every batch.
func (watch gitWatch) judgeUnlessHeld(batch gitEventBatch, judge func([]byte)) {
	if watch.holds == nil {
		judge(batch.events)
		return
	}
	holds := watch.holds
	holds.mutex.Lock()
	defer holds.mutex.Unlock()
	if holds.checking && holds.live == 0 {
		// The check's end also wakes a waiting hold, which would otherwise make the state busy before this batch is judged.
		holds.thawedBatch = true
		defer func() {
			holds.thawedBatch = false
			holds.cond.Broadcast()
		}()
	}
	for holds.checking && holds.live == 0 {
		holds.cond.Wait()
	}
	if holds.busy() || batch.drains < holds.drainsAsked {
		return
	}
	judge(batch.events)
}

// gitAddWatch answers the AddWatch of the inotify descriptor, which adds each watch through add.
// A names watch is for names created, moved in, moved out or removed.
// It is never for attribute changes of a directory, which would report each child's chmod.
// A path gone, no directory or without read permission fails as the kernel failed it.
// Any other failure is a refusal that names the inotify settings and a narrower git_check path as ways forward.
func gitAddWatch(descriptor int, add func(fd int, path string, mask uint32) (int, error)) tenter.GitAddWatch {
	return func(path string, kind tenter.GitWatchKind) (int32, error) {
		mask, what := uint32(unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_ONLYDIR|unix.IN_DONT_FOLLOW), "directory"
		if kind == tenter.GitWatchWrites {
			mask, what = unix.IN_MODIFY|unix.IN_ATTRIB|unix.IN_DONT_FOLLOW, "file"
		}
		watchDescriptor, err := add(descriptor, path, mask)
		switch {
		case err == nil:
			return int32(watchDescriptor), nil
		case errors.Is(err, unix.EACCES), errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
			return 0, err
		}
		refusal := watchRefusal(fmt.Sprintf("watch the %s %s of a git check tree", what, path), err)
		if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EMFILE) {
			refusal = fmt.Errorf("%w, or name a narrower git_check path", refusal)
		}
		return 0, refusal
	}
}

// readGitEvents sends the bytes of each read of file, an inotify descriptor, until stop closes.
// Each batch is stamped with the count of drains the goroutine has answered.
// It then reads every event still queued, sends them, and closes the channel.
// It owns every read of file.
// Each request received on drains has it fail its blocked read with a past deadline, as stop does.
// It then reads and drops every event still queued, clears the deadline and answers the request by closing it.
// With stop closed after that, it goes on as after a failed read, since the clear may have erased the deadline stop set.
// It answers every request it has taken before it ends, and takes none once it has ended.
func readGitEvents(file *os.File, stop <-chan struct{}, drains <-chan chan struct{}) <-chan gitEventBatch {
	events := make(chan gitEventBatch)
	go func() {
		defer close(events)
		type read struct {
			bytes []byte
			err   error
		}
		reads := make(chan read)
		startRead := func() {
			go func() {
				buffer := make([]byte, watchBufferSize)
				count, err := file.Read(buffer)
				reads <- read{bytes: buffer[:count], err: err}
			}()
		}
		// A deadline in the past fails the blocked read.
		failRead := func() { _ = file.SetReadDeadline(time.Unix(1, 0)) }
		var answered uint64
		startRead()
	reading:
		for {
			select {
			case result := <-reads:
				if result.err != nil {
					break reading
				}
				events <- gitEventBatch{events: result.bytes, drains: answered}
				startRead()
			case request := <-drains:
				failRead()
				// What the blocked read returned came before the drain, so it is dropped with the queued events.
				<-reads
				readQueuedEvents(file)
				_ = file.SetReadDeadline(time.Time{})
				answered++
				close(request)
				select {
				case <-stop:
					break reading
				default:
				}
				startRead()
			case <-stop:
				failRead()
				if result := <-reads; result.err == nil {
					events <- gitEventBatch{events: result.bytes, drains: answered}
				}
				break reading
			}
		}
		for _, batch := range readQueuedEvents(file) {
			events <- gitEventBatch{events: batch, drains: answered}
		}
	}()
	return events
}

// readQueuedEvents reads every event still queued on file, an inotify descriptor, and answers the bytes of each read.
func readQueuedEvents(file *os.File) [][]byte {
	connection, err := file.SyscallConn()
	if err != nil {
		return nil
	}
	var queued [][]byte
	// Control runs whatever the read deadline, and a read of the nonblocking descriptor fails once no event is left.
	_ = connection.Control(func(descriptor uintptr) {
		for {
			buffer := make([]byte, watchBufferSize)
			count, err := unix.Read(int(descriptor), buffer)
			if err != nil {
				return
			}
			queued = append(queued, buffer[:count])
		}
	})
	return queued
}

// gitWatchStoppedLine answers the line of a git watch that stopped during the start, which names the git_check entries.
func gitWatchStoppedLine(entries []string) error {
	return fmt.Errorf("tenter: the watch of the git check %s stopped during the start, so the start is ended; "+
		"look for %s names under them", strings.Join(entries, ", "), forbiddenSuffix)
}

// gitWatchLostLine answers the line of a lost event of the git watch, which names the git_check entries.
func gitWatchLostLine(entries []string) error {
	return fmt.Errorf("tenter: the watch of the git check %s lost events, so the start is ended and the check after it judged the tree",
		strings.Join(entries, ", "))
}

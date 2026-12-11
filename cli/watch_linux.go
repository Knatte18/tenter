//go:build linux

// watch_linux.go watches, from the parent, the directories that hold a start's read-only paths and pins.
// A host process that replaces, removes or renames one of them detaches its mount, so the watch ends the start.
// It also watches the directories where a forbidden element would appear, and ends the start when one does.
// Once the start has ended, it renames aside each forbidden element that exists.
// It also renames aside each path the git check finds, relative to its directory opened without following a link.
// It words the git check's lines.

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
	// replaced carries the error that ends the start, at the first replace, appearance or lost event.
	replaced chan error
	// done closes once the reading of events has stopped.
	done chan struct{}
}

// watchReadOnlyPaths watches the directory of each read-only mount and pin of plan, and answers the watch.
// It also watches the directory of each forbidden element of plan marked watched.
// It answers nil for a plan with none of them.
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
		watchDescriptor, err := unix.InotifyAddWatch(descriptor, dir, replaceEvents|unix.IN_ONLYDIR)
		if err != nil {
			watch.file.Close()
			return 0, watchRefusal(fmt.Sprintf("watch the directory %s for the %s %s", dir, what, path), err)
		}
		return int32(watchDescriptor), nil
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
		watchDescriptor := int32(binary.NativeEndian.Uint32(events[0:4]))
		mask := binary.NativeEndian.Uint32(events[4:8])
		end := unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(events[12:16]))
		name := string(bytes.TrimRight(events[unix.SizeofInotifyEvent:end], "\x00"))
		events = events[end:]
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

// renameForbiddenAside renames aside each element of forbidden that exists, and answers a line for each.
// It runs once no confined process remains, so nothing of the start can occupy the new name first.
// The new name is the element's name followed by forbiddenSuffix and random hex, in the same directory.
// The rename replaces nothing: a new name that exists draws another.
// The line of a renamed element names the entries that forbid it and both names.
// The line of a rename that fails names the element and says to run no git where it leads.
// So does the line of an element whose existence cannot be told, as below a directory without search permission.
func renameForbiddenAside(forbidden []tenter.ForbiddenPath) []error {
	var lines []error
	for _, element := range forbidden {
		entries := strings.Join(element.Names, ", ")
		_, err := os.Lstat(element.Element)
		// ENOTDIR is the answer for an element below a file.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTDIR) {
			continue
		}
		if err != nil {
			lines = append(lines, fmt.Errorf("tenter: check %s, where missing: forbid on %s keeps it from appearing: "+
				"%w; run no git where it leads until you have checked it", element.Element, entries, err))
			continue
		}
		aside, err := renameWithRandomSuffix(element.Element)
		if err != nil {
			lines = append(lines, fmt.Errorf("tenter: %s appeared during the start, where missing: forbid on %s "+
				"keeps it from appearing, and renaming it aside failed: %w; run no git where it leads until you remove it",
				element.Element, entries, err))
			continue
		}
		lines = append(lines, fmt.Errorf("tenter: %s appeared during the start, where missing: forbid on %s "+
			"keeps it from appearing; it is renamed to %s; check what it holds before you run git where it leads",
			element.Element, entries, aside))
	}
	return lines
}

// renameWithRandomSuffix renames path to its name followed by forbiddenSuffix and 16 random hex digits.
// It renames with RENAME_NOREPLACE, draws new digits while the new name exists, and answers the new path.
func renameWithRandomSuffix(path string) (string, error) {
	for {
		aside := asideName(path)
		err := unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, aside, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", err
		}
		return aside, nil
	}
}

// renameAsideBeneath renames path to its name followed by forbiddenSuffix and 16 random hex digits, in its directory.
// It opens that directory one name at a time from `/`, following no symbolic link, and renames relative to it.
// So a link on the way fails the rename instead of leading it into another tree.
// It renames with RENAME_NOREPLACE, draws new digits while the new name exists, and answers the new path.
func renameAsideBeneath(path string) (string, error) {
	dir, err := openDirectoryFollowingNoLink(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer unix.Close(dir)
	name := filepath.Base(path)
	for {
		aside := asideName(name)
		err := unix.Renameat2(dir, name, dir, aside, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", err
		}
		return filepath.Join(filepath.Dir(path), aside), nil
	}
}

// openDirectoryFollowingNoLink opens dir, a clean absolute path, as an O_PATH descriptor, one name at a time from `/`.
// A name on the way that is a symbolic link or no directory fails the open.
func openDirectoryFollowingNoLink(dir string) (int, error) {
	descriptor, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open /: %w", err)
	}
	for _, name := range strings.Split(dir, "/") {
		if name == "" {
			continue
		}
		next, err := unix.Openat(descriptor, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(descriptor)
		if err != nil {
			return -1, fmt.Errorf("open %s without following a link: %w", dir, err)
		}
		descriptor = next
	}
	return descriptor, nil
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
func gitCheckLines(findings []tenter.GitFinding) []error {
	lines := make([]error, 0, len(findings))
	for _, found := range findings {
		if found.Err != nil {
			lines = append(lines, fmt.Errorf("tenter: the git check %s could not settle %s: %w; "+
				"run no git where it leads until you have checked it", found.Entry, found.Path, found.Err))
			continue
		}
		lines = append(lines, fmt.Errorf("tenter: the git check %s found %s new or changed since the start; "+
			"it is renamed to %s; check what it holds before you run git where it leads",
			found.Entry, found.Path, found.Aside))
	}
	return lines
}

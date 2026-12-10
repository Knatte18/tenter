//go:build linux

// watch_linux.go watches, from the parent, the directories that hold a start's read-only paths and pins.
// A host process that replaces, removes or renames one of them detaches its mount, so the watch ends the start.

package cli

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

// replaceEvents are the inotify events of an entry made, removed or moved in a watched directory.
const replaceEvents = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO

// watchBufferSize is the room of one read of the watch's events.
const watchBufferSize = 64 * (unix.SizeofInotifyEvent + unix.NAME_MAX + 1)

// replaceWatch is the parent's inotify watch on the directories holding a start's read-only paths and pins.
type replaceWatch struct {
	// file reads the watch's events.
	file *os.File
	// watched maps each watch descriptor to the watched names in its directory, each with its path.
	watched map[int32]map[string]string
	// paths lists every read-only path and pin, sorted, for the line of a lost event.
	paths []string
	// replaced carries the error that ends the start, at the first replace or lost event.
	replaced chan error
	// done closes once the reading of events has stopped.
	done chan struct{}
}

// watchReadOnlyPaths watches the directory of each read-only mount and pin of plan, and answers the watch.
// It answers nil for a plan with neither.
// It refuses a watch the kernel refuses, naming the path when the refused watch is a directory's.
// A refusal at an inotify limit also names the settings that bound inotify.
func watchReadOnlyPaths(plan tenter.ReadOnlyPlan) (*replaceWatch, error) {
	paths := slices.Clone(plan.Pins)
	for _, mount := range plan.Mounts {
		paths = append(paths, mount.Path)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	slices.Sort(paths)
	descriptor, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, watchRefusal("start the watch on the read-only paths and pins", err)
	}
	watch := &replaceWatch{
		file:     os.NewFile(uintptr(descriptor), "read-only path watch"),
		watched:  map[int32]map[string]string{},
		paths:    paths,
		replaced: make(chan error, 1),
		done:     make(chan struct{}),
	}
	for _, path := range paths {
		dir := filepath.Dir(path)
		watchDescriptor, err := unix.InotifyAddWatch(descriptor, dir, replaceEvents|unix.IN_ONLYDIR)
		if err != nil {
			watch.file.Close()
			return nil, watchRefusal(fmt.Sprintf("watch the directory %s for the read-only path or pin %s", dir, path), err)
		}
		names := watch.watched[int32(watchDescriptor)]
		if names == nil {
			names = map[string]string{}
			watch.watched[int32(watchDescriptor)] = names
		}
		names[filepath.Base(path)] = path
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
// It sends the error of the first replace or lost event on replaced, and then stops reading.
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
// It answers nil when no event names a watched entry and none reports lost events.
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

// lastReplacement stops the reading of events and answers the error of a replace or lost event.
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

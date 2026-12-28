// notes.go writes down each command that may write in a git folder, for as long as it runs.
// What a guard that was killed left behind can then be cleared up.

package door

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/repo"
)

const (
	// notesFolder is the name of the folder in the camp's that holds the notes.
	notesFolder = "commands"
	// unfinished is what the name of a note ends with while it is written.
	unfinished = ".new"
	// The version of a note says who makes the room of its command: the Go code or the Rust program.
	noteOfGoRoom   = 1
	noteOfRustRoom = 2
	// longestEnding is how long a process that was killed has to be gone.
	longestEnding = 5 * time.Second
)

// notes is where a guard notes its commands.
type notes struct {
	folder string
	// longest is the most time that a command has from its note until it is killed.
	longest time.Duration
	// report tells the user what could not be cleared up.
	report func(text string)
}

// note is what is known about one command. The paths are bytes, since a path need not be valid text.
type note struct {
	Version      int    `json:"version"`
	GitFolder    []byte `json:"git_folder"`
	CommonFolder []byte `json:"common_folder"`
	// Began and Latest bound when the command can have made a file, in nanoseconds since 1970.
	Began  int64 `json:"began"`
	Latest int64 `json:"latest"`
	// FirstProcess is the number outside of the first process of the room, and 0 until git is about to be started.
	// Only the note of a room of the Go code holds it.
	FirstProcess      int    `json:"first_process,omitempty"`
	FirstProcessStart uint64 `json:"first_process_start,omitempty"`
	// RoomFolder is the folder of a room of the Rust program, where that program writes the first process itself.
	RoomFolder []byte `json:"room_folder,omitempty"`
}

// ownNote is the note of a command that this process runs.
type ownNote struct {
	note
	path   string
	report func(text string)
}

// begin notes a command that is about to start in checkout.
// roomFolder is the folder of its room, and empty when the Go code makes that.
func (all notes) begin(checkout repo.Checkout, roomFolder string) (*ownNote, error) {
	if err := os.Mkdir(all.folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	// Files get their times from this clock, which can be behind the others.
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_REALTIME_COARSE, &now); err != nil {
		return nil, err
	}
	own := &ownNote{path: filepath.Join(all.folder, rand.Text()), report: all.report, note: note{
		Version: noteOfGoRoom, GitFolder: []byte(checkout.GitFolder), CommonFolder: []byte(checkout.CommonFolder),
		Began: now.Nano(), Latest: now.Nano() + all.longest.Nanoseconds(),
	}}
	if roomFolder != "" {
		own.Version, own.RoomFolder = noteOfRustRoom, []byte(roomFolder)
	}
	return own, own.write()
}

// addFirstProcess notes the first process of the command's room, which must be running.
func (own *ownNote) addFirstProcess(number int) error {
	started, err := camp.StartTime(number)
	if err != nil {
		return err
	}
	own.FirstProcess, own.FirstProcessStart = number, started
	return own.write()
}

// write puts the note in its file, so that a reader finds the old one or the new.
func (own *ownNote) write() error {
	content, err := json.Marshal(own.note)
	if err != nil {
		return err
	}
	if err := os.WriteFile(own.path+unfinished, content, 0o600); err != nil {
		return err
	}
	return os.Rename(own.path+unfinished, own.path)
}

// end removes the note and the room's folder when the command is over, and reports what could not be cleared up.
// When git was cut off, it first ends what is left of the room, and removes the locks that git left.
// While that cannot be ended, the locks, the note and the folder stay.
func (own *ownNote) end(isCutOff bool) {
	if err := own.clearUp(isCutOff); err != nil {
		own.report("the git guard could not clear up after a command: " + err.Error())
	}
}

// clearUp does the work of end.
func (own *ownNote) clearUp(isCutOff bool) error {
	var locksErr error
	if isCutOff {
		// The note stays with the locks, so that they are tried again later.
		if err := own.endFirstProcess(); err != nil {
			return err
		}
		own.Latest = time.Now().UnixNano()
		locksErr = own.removeLocks()
	}
	err := os.Remove(own.path)
	// The note is gone already when the camp's folder is.
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return errors.Join(locksErr, err, os.RemoveAll(string(own.RoomFolder)))
}

// endFirstProcess kills the first process of the room when it still lives, and returns when it is gone.
// The program that makes the room must have been killed, or have ended.
func (one note) endFirstProcess() error {
	if one.Version == noteOfGoRoom {
		return camp.KillStarted(one.FirstProcess, one.FirstProcessStart, longestEnding)
	}
	folder := string(one.RoomFolder)
	// Until the program that makes the room is gone, it can still start git.
	isFree, err := camp.WaitForFolder(folder, longestEnding)
	if err != nil {
		return err
	}
	if !isFree {
		return fmt.Errorf("the program that made a git room was killed, and has not ended after %s", longestEnding)
	}
	return camp.KillFirstProcess(folder, longestEnding)
}

// ClearKilled ends the commands that a killed camp daemon left running.
// It removes their locks and notes, and the folder of every room.
// campFolder is the camp's folder. The camp must have no other daemon meanwhile.
// It clears up all it can, and the error says what is left for the user to look at.
// While one of the commands cannot be ended, it removes no lock and no note.
func ClearKilled(campFolder string) error {
	folder := filepath.Join(campFolder, notesFolder)
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var errs []error
	var left []note
	mayLive := false
	for _, entry := range entries {
		// Git is started only after a note is finished.
		if strings.HasSuffix(entry.Name(), unfinished) {
			continue
		}
		one, err := readNote(filepath.Join(folder, entry.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		left = append(left, one)
		if err := one.endFirstProcess(); err != nil {
			errs = append(errs, err)
			mayLive = true
		}
	}
	// Two commands can share a folder, so no lock is removed while any of them may live.
	if mayLive {
		return errors.Join(errs...)
	}
	for _, one := range left {
		errs = append(errs, one.removeLocks())
	}
	// A room for questions has a folder but no note, since git cannot write there.
	return errors.Join(append(errs, os.RemoveAll(folder), os.RemoveAll(filepath.Join(campFolder, roomsFolder)))...)
}

// readNote returns the note at path.
func readNote(path string) (note, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return note{}, err
	}
	var read note
	if err := json.Unmarshal(content, &read); err != nil {
		return note{}, fmt.Errorf("the note of a git command cannot be read: %w", err)
	}
	if read.Version != noteOfGoRoom && read.Version != noteOfRustRoom {
		return note{}, errors.New("another version of tenter noted a git command: look for lock files that it left in your repositories")
	}
	return read, nil
}

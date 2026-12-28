// maker.go has the Rust program make the rooms.
// Each room is a process of its own, and has a folder through which the guard and that process tell each other about it.

package door

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	// roomsFolder is the name of the folder in the camp's that holds the folder of each room.
	roomsFolder = "rooms"
	// makeWord is the argument that has the Rust program make a tent. The path of the list follows it.
	makeWord = "make"
	// exitKilled is the exit code of a program that KILL ended.
	exitKilled = 128 + int(syscall.SIGKILL)
)

// maker is the Rust program that makes the rooms of a command.
type maker struct {
	// path is the looked-up path of the program.
	path string
	// folder is where the folders of the rooms lie.
	folder string
}

// makerFor returns what makes the rooms for a command from tent.
// It refuses a program that an agent could replace, by what the list of that tent opens.
func (guard *Guard) makerFor(tent program.Tent) (maker, error) {
	path := cmp.Or(tent.Maker, guard.settings.RoomMaker)
	if len(tent.List.Widest) == 0 {
		return maker{}, fmt.Errorf("another version of tenter started this tent, and did not note whether an agent can replace %s, "+
			"which makes the git rooms: start the tent again", path)
	}
	found, err := safepath.LookUp(path)
	if err != nil {
		return maker{}, err
	}
	ways := []string{found.Path}
	for _, link := range found.Links {
		ways = append(ways, link.Path)
	}
	for _, way := range ways {
		if opened, isOpen := tent.List.OpenForWriting(way); isOpen {
			return maker{}, fmt.Errorf("%s:%d: the line opens %s for writing, and an agent could then replace %s, "+
				"which makes the git rooms: someone outside the tent must run tenter up from a tenter that no agent can write beside",
				opened.Decider.File, opened.Decider.Line, opened.Path, path)
		}
	}
	return maker{path: found.Path, folder: filepath.Join(guard.given.CampFolder, roomsFolder)}, nil
}

// newFolder makes the folder for one room.
func (maker maker) newFolder() (string, error) {
	if err := os.Mkdir(maker.folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	folder := filepath.Join(maker.folder, rand.Text())
	return folder, os.Mkdir(folder, 0o700)
}

// command returns the command that makes the room of folder. It is ended when ctx is done.
func (maker maker) command(ctx context.Context, folder string) *exec.Cmd {
	command := exec.CommandContext(ctx, maker.path, makeWord, camp.HandedFilesIn(folder).List)
	command.Env = []string{}
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	command.WaitDelay = graceAfterAsking
	return command
}

// startMaking starts command, which makes the room of list, and which then holds the lock of folder until it ends.
// The caller must be locked to its thread until then, since the kernel kills the command with the thread that started it.
func startMaking(command *exec.Cmd, folder string, list handover.List) error {
	files := camp.HandedFilesIn(folder)
	list.OutcomeFile, list.FirstProcessFile = files.Outcome, files.FirstProcess
	content, err := list.Encode()
	if err != nil {
		return err
	}
	if err := files.WriteList(content); err != nil {
		return err
	}
	lock, err := camp.LockFolder(folder)
	if err != nil {
		return err
	}
	defer lock.Release()
	command.ExtraFiles = append([]*os.File{lock.File()}, command.ExtraFiles...)
	return command.Start()
}

// howItWent returns how the room of folder went, once the command that made it has ended.
// The error says why git was never started there.
// said is what the command wrote as errors, and ended is what the wait for it gave.
func howItWent(folder string, said []byte, ended error) (handover.Outcome, error) {
	files := camp.HandedFilesIn(folder)
	went, err := handover.ReadOutcome(files.Outcome)
	if err == nil {
		if went.Refusal != nil {
			return handover.Outcome{}, couldNotRun(went.Refusal)
		}
		return went, nil
	}
	// This file is written before git is started, so git may have done something when it is there.
	if _, err := os.Lstat(files.FirstProcess); !errors.Is(err, fs.ErrNotExist) {
		return handover.Outcome{Code: exitKilled}, nil
	}
	if text := strings.TrimPrefix(strings.TrimSpace(string(said)), "tenter: error: "); text != "" {
		err = errors.New(text)
	} else if ended != nil {
		err = ended
	}
	if wasReplaced() {
		err = fmt.Errorf("%w; tenter was replaced since the camp was started: someone outside the tent must run tenter up", err)
	}
	return handover.Outcome{}, couldNotRun(err)
}

// wasReplaced reports whether the file that this process runs from is no longer the one at its name.
func wasReplaced() bool {
	const own = "/proc/self/exe"
	name, nameErr := os.Readlink(own)
	running, runningErr := os.Stat(own)
	if nameErr != nil || runningErr != nil {
		return false
	}
	named, err := os.Stat(name)
	return err != nil || !os.SameFile(running, named)
}

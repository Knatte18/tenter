// rust_room.go has the Rust program make the rooms in the place of the Go code.
// Each room is a process of its own, and has a folder through which the guard and that process tell each other about it.

package door

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/tent"
	"github.com/Knatte18/tenter/internal/terminal"
)

const (
	// roomsFolder is the name of the folder in the camp's that holds the folder of each room.
	roomsFolder = "rooms"
	// makeWord is the argument that has the Rust program make a tent. The path of the list follows it.
	makeWord = "make"
	// ordersNumber is the number that the Rust program has the socket for orders under, after that of the lock.
	ordersNumber = 4
	// exitKilled is the exit code of a program that KILL ended.
	exitKilled = 128 + int(syscall.SIGKILL)
	// mostSaid is the most bytes that are kept of what the Rust program says about itself.
	mostSaid = 64 << 10
)

// maker is the Rust program that makes the rooms of a command. The zero value stands for the Go code.
type maker struct {
	// path is the looked-up path of the program.
	path string
	// folder is where the folders of the rooms lie.
	folder string
}

// isSet reports whether the Rust program makes the rooms.
func (maker maker) isSet() bool {
	return maker.path != ""
}

// makerFor returns what makes the rooms for a command from tent.
// It refuses a program that an agent could replace, by what the list of that tent opens.
func (guard *Guard) makerFor(tent program.Tent) (maker, error) {
	if guard.settings.RoomMaker == "" {
		return maker{}, nil
	}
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

// startWithMaker runs git in a room that the Rust program makes in folder, and returns when that program has ended.
// It asks git to end when ctx is done.
func (room *room) startWithMaker(ctx context.Context, folder string, one run) (outcome, error) {
	list, err := handover.ListOf(room.inputFor(one))
	if err != nil {
		return outcome{}, couldNotRun(err)
	}
	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
	command := room.maker.command(ctx, folder)
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	command.Stdin, command.Stdout, command.Stderr = bytes.NewReader(one.input), output, errorsOutput
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := startMaking(command, folder, list); err != nil {
		return outcome{}, couldNotRun(err)
	}
	ended := command.Wait()
	went, err := howItWent(folder, errorsOutput.kept, ended)
	if err != nil {
		return outcome{}, err
	}
	did := outcomeOf(went.Code, output, errorsOutput)
	did.isCut = did.isCut || went.LostOutput != nil
	return did, nil
}

// rustQuestions is a room for questions that the Rust program makes.
type rustQuestions struct {
	folder string
	// orders leads to the room, where each question is an order.
	orders *os.File
	said   *cappedOutput
	kill   func()
	// wait returns how the program ended, once it has.
	wait func() error
}

// openQuestionsWithMaker does the work of openQuestions with the Rust program.
// It does not wait until the room is made: the first question does.
func (room *room) openQuestionsWithMaker(asked context.Context, ignored []byte) (end func(), err error) {
	input := room.inputForQuestions(ignored)
	// Each order names a folder of its own.
	input.List.StartFolder = "/"
	list, err := handover.ListOf(input)
	if err != nil {
		return nil, couldNotRun(err)
	}
	list.Orders = &handover.Orders{Socket: ordersNumber, Filter: filter.BytesWithoutProcesses()}
	folder, err := room.maker.newFolder()
	if err != nil {
		return nil, err
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(folder))
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "orders"), os.NewFile(uintptr(pair[1]), "orders of the room")
	killed, kill := context.WithCancel(context.Background())
	said := &cappedOutput{most: mostSaid}
	command := room.maker.command(killed, folder)
	command.Stdout, command.Stderr = said, said
	command.ExtraFiles = []*os.File{theirs}
	runtime.LockOSThread()
	err = startMaking(command, folder, list)
	// The end of the room is seen only when this process does not hold its end too.
	theirs.Close()
	if err != nil {
		runtime.UnlockOSThread()
		kill()
		ours.Close()
		return nil, errors.Join(couldNotRun(err), os.RemoveAll(folder))
	}
	questions := &rustQuestions{folder: folder, orders: ours, said: said, kill: kill, wait: sync.OnceValue(command.Wait)}
	stopWatching := context.AfterFunc(asked, kill)
	room.questions = questionRoom{run: questions.run, kill: kill}
	return func() {
		stopWatching()
		kill()
		// How the room ended was told to whoever asked last.
		_ = questions.wait()
		ours.Close()
		runtime.UnlockOSThread()
		err := camp.KillFirstProcess(folder, longestEnding)
		if err == nil {
			err = os.RemoveAll(folder)
		}
		if err != nil {
			room.notes.report("the git guard could not clear up after a command: " + err.Error())
		}
	}, nil
}

// run runs the program of step in the room, and returns its exit code when all it wrote is passed on.
func (questions *rustQuestions) run(step tent.Step) (int, error) {
	code, err := questions.order(step)
	if notStarted := (*tent.NotStartedError)(nil); err == nil || errors.As(err, &notStarted) {
		return code, noAnswer(err)
	}
	// A room that was not made tells why when its program has ended, and any other ends with its socket.
	questions.orders.Close()
	late := time.AfterFunc(longestEnding, questions.kill)
	defer late.Stop()
	ended := questions.wait()
	if _, notMade := howItWent(questions.folder, questions.said.kept, ended); notMade != nil {
		return 0, notMade
	}
	return 0, noAnswer(err)
}

// order gives the room the order for step, and waits for the answer.
// After an error that is no tent.NotStartedError, the room is of no more use.
func (questions *rustQuestions) order(step tent.Step) (code int, err error) {
	streams, err := terminal.Open(terminal.Outer{})
	if err != nil {
		return 0, err
	}
	defer streams.Close()
	order := handover.Order{Path: step.Path, Arguments: append([]string{step.Name}, step.Arguments...),
		Environment: step.Environment, Folder: step.Folder}
	err = order.Send(questions.orders, handover.OrderFiles{streams.TheirInput, streams.TheirOutput, streams.TheirErrors})
	streams.CloseTheirs()
	if err != nil {
		return 0, fmt.Errorf("the room ended before %s was started: %w", step.Name, err)
	}
	waitForOutput := streams.Carry(step.Input, step.Output, step.Errors)
	answer, err := handover.ReadAnswer(questions.orders)
	if err != nil {
		return 0, fmt.Errorf("the room ended while %s ran in it: %w", step.Name, err)
	}
	waitForOutput()
	if answer.NotStarted != nil {
		return 0, &tent.NotStartedError{Name: step.Name, Err: answer.NotStarted}
	}
	return answer.Code, nil
}

// Package program is the camp daemon, which each camp has in the background for as long as the camp is started.
// It is tenter's own file, started in a hidden mode, and depends on nothing of the terminal or folder it is started from.
// It has two helper processes, the git guard and the proxy.
// They serve the live tents through sockets in each tent's folder.
// The helpers hold the daemon's lock too, and the daemon ends when one of them does.
// The package starts the daemon, runs as it, and asks it to serve a new tent.
// It also has the login files of live tents renewed by the Rust program.
// Each is renewed in a process of its own that can outlive the daemon.
// For a helper in Go, it holds the messages, and what the helper shares with the daemon.
package program

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/login"
)

// argument is the first argument that makes tenter's own file run as a camp daemon.
const argument = "camp-daemon"

// The numbers of the open files that the daemon is started with.
const (
	// answerNumber is where the daemon says whether it serves.
	answerNumber = 3
	// environmentNumber is where the daemon reads the variables for the git guard.
	environmentNumber = 4
)

// endedByPanic begins the line in the file of faults about a panic.
const endedByPanic = "the camp daemon ended, since tenter has a fault: "

// lookPause is the time between two looks at whether the camp's folder is still there.
const lookPause = time.Second

// The exit codes of the daemon.
const (
	exitAsked  = 0
	exitFailed = 1
)

// Place says which camp a daemon belongs to.
type Place struct {
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// Records is the full path of the .tenter folder of the camp's project.
	Records string
}

// answer is what the daemon says once to the one who started it, and to each request to serve a tent.
type answer struct {
	Serves bool `json:"serves"`
	// Reason says why the daemon does not serve.
	Reason string `json:"reason"`
}

// Start starts the camp daemon at place, and returns when it serves the camp's live tents.
// environment holds variables for the git guard, each as NAME=value. The daemon itself has none.
// The daemon lives on when this process ends. After an error there is none.
// The camp must have no other daemon.
func Start(place Place, environment []string) error {
	own, err := os.Executable()
	if err != nil {
		return err
	}
	answers, theirAnswers, err := os.Pipe()
	if err != nil {
		return err
	}
	defer answers.Close()
	theirVariables, variables, err := os.Pipe()
	if err != nil {
		theirAnswers.Close()
		return err
	}
	defer variables.Close()
	command := exec.Command(own, argument, place.CampFolder, place.Records)
	command.Dir = "/"
	// Variables such as SSL_CERT_FILE and GODEBUG would change what the daemon trusts and does.
	command.Env = []string{}
	command.ExtraFiles = []*os.File{theirAnswers, theirVariables}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = command.Start()
	theirAnswers.Close()
	theirVariables.Close()
	if err != nil {
		return err
	}
	// When this fails, the daemon has ended, and what it said or how it ended tells more.
	_ = gob.NewEncoder(variables).Encode(environment)
	var said answer
	if err := json.NewDecoder(answers).Decode(&said); err != nil {
		_ = command.Wait()
		return fmt.Errorf("it ended without a reason: %v", command.ProcessState)
	}
	if !said.Serves {
		_ = command.Wait()
		return errors.New(said.Reason)
	}
	return command.Process.Release()
}

// Settings says what a camp daemon works with.
type Settings struct {
	// Renewer is the full path of the Rust program, which renews the login files.
	Renewer string
	// Guard and Proxy each begin the command line of a helper: the full path of its program, and its first arguments.
	// The path of the camp's folder and that of .tenter follow them.
	Guard, Proxy []string
	// Waits says how long each helper is waited for.
	Waits Waits
}

// RunWhenAsked runs as a camp daemon when arguments ask for that. It never returns then.
// arguments are all those of this process, with its own file first.
func RunWhenAsked(arguments []string, settings Settings) {
	const all = 4
	if len(arguments) == all && arguments[1] == argument {
		os.Exit(run(Place{CampFolder: arguments[2], Records: arguments[3]}, settings))
	}
}

// run runs as the camp daemon at place and returns its exit code.
// It returns when it is asked to end, the camp is gone or a helper fails.
func run(place Place, settings Settings) (code int) {
	// The kernel ends a helper with the thread that started it.
	runtime.LockOSThread()
	syscall.CloseOnExec(answerNumber)
	syscall.CloseOnExec(environmentNumber)
	answers := os.NewFile(answerNumber, "answers")
	faults := faultFile{records: RecordsFolder{Path: place.Records}}
	defer func() {
		if caught := recover(); caught != nil {
			faults.write(endedByPanic + DescribePanic(caught))
			code = exitFailed
		}
	}()
	asked, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	refuse := func(err error) int {
		faults.write("the camp daemon ended, since it could not start: " + err.Error())
		_ = json.NewEncoder(answers).Encode(answer{Reason: err.Error()})
		return exitFailed
	}

	environment, err := readEnvironment()
	if err != nil {
		return refuse(err)
	}
	held, err := hold(place.CampFolder)
	if err != nil {
		return refuse(err)
	}
	defer held.release()
	tents, err := beginServing(asked, place, settings, environment, held, faults)
	if err != nil {
		return refuse(err)
	}
	defer tents.end()
	err = json.NewEncoder(answers).Encode(answer{Serves: true})
	answers.Close()
	if err != nil {
		faults.write("the camp daemon ended, since the tenter up that started it was gone")
		return exitFailed
	}
	if reason := held.waitUntilGone(asked.Done(), tents.failed, faults); reason != "" {
		faults.write("the camp daemon ended, since " + reason)
		return exitFailed
	}
	return exitAsked
}

// readEnvironment returns the variables that the one who started this daemon gave it as data.
func readEnvironment() ([]string, error) {
	file := os.NewFile(environmentNumber, "variables")
	defer file.Close()
	var environment []string
	if err := gob.NewDecoder(file).Decode(&environment); err != nil {
		return nil, fmt.Errorf("read the variables for the daemon: %w", err)
	}
	return environment, nil
}

// heldCamp is a camp that has this process as its daemon.
type heldCamp struct {
	// folder stays open, so that no new folder can get its number on the disk.
	folder *os.File
	lock   *camp.Lock
}

// hold makes this process the daemon of the camp whose folder is at path.
// It keeps the memory of the process off the disk, and lets it have as many open files as the machine allows.
func hold(path string) (*heldCamp, error) {
	if err := login.TurnOffCoreDumps(); err != nil {
		return nil, fmt.Errorf("turn off core dumps: %w", err)
	}
	if err := raiseOpenFiles(); err != nil {
		return nil, fmt.Errorf("raise the limit on open files: %w", err)
	}
	folder, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	lock, err := camp.LockProgram(path)
	if err != nil {
		folder.Close()
		return nil, err
	}
	return &heldCamp{folder: folder, lock: lock}, nil
}

// release lets go of the camp, which then has no daemon.
func (held *heldCamp) release() {
	held.lock.Release()
	held.folder.Close()
}

// waitUntilGone waits until the daemon has a reason to end by itself, and returns that reason.
// The reason is that the camp's folder is gone, or one that failed gives.
// It returns nothing when asked is done first.
func (held *heldCamp) waitUntilGone(asked <-chan struct{}, failed <-chan string, faults faultFile) string {
	looks := time.NewTicker(lookPause)
	defer looks.Stop()
	lastFault := ""
	for {
		select {
		case <-asked:
			return ""
		case reason := <-failed:
			return reason
		case <-looks.C:
		}
		reason, err := held.whyGone()
		if reason != "" {
			return reason
		}
		// The same fault would otherwise fill the file with a line for each look.
		if err != nil && err.Error() != lastFault {
			lastFault = err.Error()
			faults.write("the folder of the camp cannot be looked at: " + lastFault)
		}
	}
}

// whyGone says what happened to the camp's folder, and nothing when it is still at its path.
func (held *heldCamp) whyGone() (string, error) {
	path := held.folder.Name()
	opened, err := held.folder.Stat()
	if err != nil {
		return "", err
	}
	named, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "its folder " + path + " is gone", nil
	} else if err != nil {
		return "", err
	}
	if !os.SameFile(opened, named) {
		return "another folder has taken the place of " + path, nil
	}
	return "", nil
}

// raiseOpenFiles raises the soft limit on open files of this process to the hard one.
func raiseOpenFiles() error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	limit.Cur = limit.Max
	return syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)
}

// DescribePanic returns where a panic with the value caught came from. It must be called while the panic is handled.
// It leaves out a value that is not the runtime's own, since that could hold a secret.
func DescribePanic(caught any) string {
	about := fmt.Sprintf("a value of type %T", caught)
	if err, isRuntime := caught.(runtime.Error); isRuntime {
		about = err.Error()
	}
	return fmt.Sprintf("%s\n%s", about, debug.Stack())
}

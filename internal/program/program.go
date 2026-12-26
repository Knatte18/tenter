// Package program is the program that each camp has in the background, for as long as the camp is started.
// It is tenter's own file, started in a hidden mode, and depends on nothing of the terminal or folder it is started from.
// It is made of parts, which each serve the live tents through sockets in each tent's folder.
// The package starts the program, runs as it, and asks it to serve a new tent.
package program

import (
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
)

// argument is the first argument that makes tenter's own file run as the program of a camp.
const argument = "program-of-the-camp"

// The numbers of the open files that the program is started with.
const (
	// answerNumber is where the program says whether it serves.
	answerNumber = 3
	// environmentNumber is where the program reads the variables for its parts.
	environmentNumber = 4
)

// endedByPanic begins the line in the file of faults about a panic.
const endedByPanic = "the program of the camp ended, since tenter has a fault: "

// lookPause is the time between two looks at whether the camp's folder is still there.
const lookPause = time.Second

// The exit codes of the program.
const (
	exitAsked  = 0
	exitFailed = 1
)

// Place says which camp a program belongs to.
type Place struct {
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// Records is the full path of the .tenter folder of the camp's project.
	Records string
}

// answer is what the program says once to the one who started it, and to each request to serve a tent.
type answer struct {
	Serves bool `json:"serves"`
	// Reason says why the program does not serve.
	Reason string `json:"reason"`
}

// Start starts the program of the camp at place, and returns when it serves the camp's live tents.
// environment holds variables for the parts of the program, each as NAME=value. The program itself has none.
// The program lives on when this process ends. After an error there is none.
// The camp must have no other program.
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
	// Variables such as SSL_CERT_FILE and GODEBUG would change what the program trusts and does.
	command.Env = []string{}
	command.ExtraFiles = []*os.File{theirAnswers, theirVariables}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = command.Start()
	theirAnswers.Close()
	theirVariables.Close()
	if err != nil {
		return err
	}
	// When this fails, the program has ended, and what it said or how it ended tells more.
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

// RunWhenAsked runs as the program of a camp when arguments ask for that, and never returns then.
// arguments are all those of this process, with its own file first. The program is made of parts.
func RunWhenAsked(arguments []string, parts ...Part) {
	const all = 4
	if len(arguments) == all && arguments[1] == argument {
		os.Exit(run(Place{CampFolder: arguments[2], Records: arguments[3]}, parts))
	}
}

// run runs as the program of the camp at place until it is asked to end or the camp is gone, and returns its exit code.
func run(place Place, parts []Part) (code int) {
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
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGTERM)
	refuse := func(err error) int {
		faults.write("the program of the camp ended, since it could not start: " + err.Error())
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
	tents, err := beginServing(place, parts, environment, faults)
	if err != nil {
		return refuse(err)
	}
	defer tents.end()
	err = json.NewEncoder(answers).Encode(answer{Serves: true})
	answers.Close()
	if err != nil {
		faults.write("the program of the camp ended, since the tenter up that started it was gone")
		return exitFailed
	}
	if reason := held.waitUntilGone(asked, faults); reason != "" {
		faults.write("the program of the camp ended, since " + reason)
		return exitFailed
	}
	return exitAsked
}

// readEnvironment returns the variables that the one who started this program gave it as data.
func readEnvironment() ([]string, error) {
	file := os.NewFile(environmentNumber, "variables")
	defer file.Close()
	var environment []string
	if err := gob.NewDecoder(file).Decode(&environment); err != nil {
		return nil, fmt.Errorf("read the variables for the program: %w", err)
	}
	return environment, nil
}

// heldCamp is a camp that has this process as its program.
type heldCamp struct {
	// folder stays open, so that no new folder can get its number on the disk.
	folder *os.File
	lock   *camp.Lock
}

// hold makes this process the program of the camp whose folder is at path.
// It keeps the memory of the process off the disk, and lets it have as many open files as the machine allows.
func hold(path string) (*heldCamp, error) {
	if err := turnOffCoreDumps(); err != nil {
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

// release lets go of the camp, which then has no program.
func (held *heldCamp) release() {
	held.lock.Release()
	held.folder.Close()
}

// waitUntilGone waits until the camp's folder is gone, and returns what happened to it.
// It returns nothing when asked gives a value first.
func (held *heldCamp) waitUntilGone(asked <-chan os.Signal, faults faultFile) string {
	looks := time.NewTicker(lookPause)
	defer looks.Stop()
	lastFault := ""
	for {
		select {
		case <-asked:
			return ""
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

// turnOffCoreDumps keeps the kernel from writing the memory of this process anywhere when it crashes.
func turnOffCoreDumps() error {
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return err
	}
	// The limit does not hold where the kernel gives core dumps to a program, such as systemd-coredump.
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return errno
	}
	return nil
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

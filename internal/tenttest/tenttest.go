// Package tenttest holds what tests share: a throwaway project with a home and a runtime folder of its own.
// It runs tenter's commands on the project, each as a process.
// It also runs the real git, without the settings of the user or the machine.
// It also holds the attacking program, which tries one thing that a tent must stop.
// A test gets a network whose names lead to its own servers, or asks for the real network,
// and a terminal that it types in and reads.
package tenttest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/cli"
	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
	"github.com/Knatte18/tenter/internal/shim"
	_ "github.com/Knatte18/tenter/internal/static"
)

// tenterWord is the first argument that makes a test binary run a command of tenter.
const tenterWord = "run-as-tenter"

// sessionPathVariable is the environment variable that holds the PATH of the session.
const sessionPathVariable = "TENTTEST_SESSION_PATH"

// Main runs the tests, unless the name or the first argument makes the test binary something else.
// It is then tenter itself, what tenter starts itself as in a tent or for a camp, or git in a tent.
// It can also be a false git or the attacking program.
// Once the test run is over, also when it is killed, no tent or camp daemon of a Project is left.
// A package that runs tenter on a Project must call it from its TestMain.
func Main(m *testing.M) {
	actAsFalseGit()
	if len(os.Args) == 2 && os.Args[1] == enderWord {
		endLeftovers(os.Stdin)
		os.Exit(0)
	}
	shim.RunWhenAsked(os.Args)
	inside.RunWhenAsked(os.Args)
	program.RunWhenAsked(os.Args, renewLimits(os.Args), proxy.New(outside(os.Args)), door.New(gitLimits(os.Args)))
	if len(os.Args) > 2 && os.Args[1] == attackWord {
		os.Exit(attack(os.Args[2], os.Args[3:]))
	}
	if len(os.Args) > 4 && os.Args[1] == tenterWord {
		userNumber, err := strconv.Atoi(os.Args[2])
		if err != nil {
			panic(err)
		}
		os.Exit(cli.Run(settings(userNumber, os.Args[3], os.Args[4]), os.Args[5:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(runTests(m))
}

// settings returns the settings of a tenter whose machine lies in the folder machine.
// It runs the shell script whenOpened, with the PATH of the session, between opening what a tent mounts and mounting it.
func settings(userNumber int, machine, whenOpened string) cli.Settings {
	return cli.Settings{
		AskedWait:     3 * time.Second,
		KilledWait:    3 * time.Second,
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join(machine, "run", "tenter"),
		TentMark:      filepath.Join(machine, "tent-mark"),
		LingerFolder:  filepath.Join(machine, "linger"),
		Opened: func() {
			script := exec.Command("sh", "-ec", whenOpened)
			script.Env = append(os.Environ(), "PATH="+os.Getenv(sessionPathVariable))
			if output, err := script.CombinedOutput(); err != nil {
				panic(fmt.Sprintf("%s: %v: %s", whenOpened, err, output))
			}
		},
	}
}

// Project is a throwaway project, with a machine of its own around it.
type Project struct {
	// Folder is the project's folder, and is empty at first.
	Folder string
	// Home is the home folder that tenter sees.
	Home string
	// Machine holds the folders of the system that tenter uses: run, linger, and tent-mark, which exists only in a tent.
	Machine string
	// UserNumber is the number of the user that tenter sees.
	UserNumber int
	// Variables are added to the environment of tenter, each as NAME=value.
	Variables []string
	// WhenOpened is a shell script that runs between opening what a tent mounts and mounting it.
	// It starts in the folder that the command of tenter does.
	WhenOpened string
}

// NewProject returns an empty project that is gone when the test ends, with the daemons of its camps.
func NewProject(t *testing.T) *Project {
	t.Helper()
	// The folder that the test framework makes has the test's name in its path, and the path of a socket must be short.
	made, err := os.MkdirTemp("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(made); err != nil {
			t.Error(err)
		}
	})
	base, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	project := &Project{
		Folder:     filepath.Join(base, "project"),
		Home:       filepath.Join(base, "home"),
		Machine:    filepath.Join(base, "machine"),
		UserNumber: os.Getuid(),
	}
	for _, folder := range []string{project.Folder, project.Home, filepath.Join(project.Machine, "run")} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fmt.Fprintln(machines, project.Machine); err != nil {
		t.Fatal(err)
	}
	// A daemon that finds its camp gone writes in the project, which could then not be removed.
	t.Cleanup(func() { project.endPrograms(t) })
	return project
}

// Write puts content in the file name in the project, and makes the folders it lies in.
func (project *Project) Write(t *testing.T, name, content string) {
	t.Helper()
	file := filepath.Join(project.Folder, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// SearchPath returns the PATH of the session as a tent shall get it.
// It leaves out the folders below rm-guard, where Claude Code puts a stand-in for rm that finds no real one in a tent.
func SearchPath() string {
	folders := slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(folder string) bool {
		return slices.Contains(strings.Split(folder, "/"), "rm-guard")
	})
	return strings.Join(folders, ":")
}

// Command returns a command of tenter that starts in the project's folder.
func (project *Project) Command(arguments ...string) *exec.Cmd {
	command := exec.Command(os.Args[0], append([]string{tenterWord, strconv.Itoa(project.UserNumber), project.Machine,
		project.WhenOpened}, arguments...)...)
	command.Dir = project.Folder
	command.Env = append([]string{"HOME=" + project.Home, "PATH=" + SearchPath(),
		sessionPathVariable + "=" + os.Getenv("PATH")}, project.Variables...)
	return command
}

// Tenter runs a command of tenter in the project's folder, and returns what it wrote and its exit code.
func (project *Project) Tenter(t *testing.T, arguments ...string) (output string, exitCode int) {
	t.Helper()
	command := project.Command(arguments...)
	written, err := command.CombinedOutput()
	var ended *exec.ExitError
	if err != nil && !errors.As(err, &ended) {
		t.Fatal(err)
	}
	return string(written), command.ProcessState.ExitCode()
}

// Package tenttest holds what tests share: a throwaway project with a home and a runtime folder of its own.
// It runs tenter's commands on the project, each as a process.
// It also runs the real git, without the settings of the user or the machine.
// It also holds the attacking program, which tries one thing that a tent must stop.
// It can change files between the moment a tent's files are opened and the moment they are mounted.
// A test gets a network whose names lead to its own servers, or asks for the real network,
// and a terminal that it types in and reads.
// A test can run once with each program that makes tents and git rooms, and the one in Rust is built for it.
package tenttest

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
	refuseTentOfGo(os.Args)
	inside.RunWhenAsked(os.Args)
	program.RunWhenAsked(os.Args, renewLimits(os.Args), proxy.New(outside(os.Args)), door.New(guardSettings(os.Args)))
	if len(os.Args) > 2 && os.Args[1] == attackWord {
		os.Exit(attack(os.Args[2], os.Args[3:]))
	}
	if len(os.Args) > 3 && os.Args[1] == tenterWord {
		userNumber, err := strconv.Atoi(os.Args[2])
		if err != nil {
			panic(err)
		}
		os.Exit(cli.Run(settings(userNumber, os.Args[3]), os.Args[4:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(runTests(m))
}

// settings returns the settings of a tenter whose machine lies in the folder machine.
func settings(userNumber int, machine string) cli.Settings {
	return cli.Settings{
		AskedWait:     3 * time.Second,
		KilledWait:    3 * time.Second,
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join(machine, "run", "tenter"),
		TentMark:      filepath.Join(machine, "tent-mark"),
		LingerFolder:  filepath.Join(machine, "linger"),
		TentMaker:     makerIn(strconv.Itoa(userNumber), machine),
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
}

// NewProject returns an empty project that is gone when the test ends, with the daemons of its camps.
// The Go code makes its tents.
func NewProject(t *testing.T) *Project {
	t.Helper()
	return Maker{}.NewProject(t)
}

// newProject returns an empty project that is gone when the test ends, with the daemons of its camps.
// prefix begins the name of the folder around it.
func newProject(t *testing.T, prefix string) *Project {
	t.Helper()
	// The folder that the test framework makes has the test's name in its path, and the path of a socket must be short.
	made, err := os.MkdirTemp("", prefix)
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

// WriteHome puts content in the file name in the home folder of the project's user.
func (project *Project) WriteHome(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Home, name), []byte(content), 0o644); err != nil {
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
	command := exec.Command(os.Args[0],
		append([]string{tenterWord, strconv.Itoa(project.UserNumber), project.Machine}, arguments...)...)
	command.Dir = project.Folder
	command.Env = append([]string{"HOME=" + project.Home, "PATH=" + SearchPath()}, project.Variables...)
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

// InTent runs a shell script in a tent that starts in folder, seen from the project. The options are those of tenter run.
func (project *Project) InTent(t *testing.T, folder, script string, options ...string) Finished {
	t.Helper()
	command := project.Command(append(append([]string{"run"}, options...), "sh", "-c", script)...)
	command.Dir = filepath.Join(project.Folder, folder)
	return Run(t, command)
}

// NewCamp returns a project whose camp is started with the policy given, the lines under read and the attacking program.
// The logins in it are settled. The policy must not have a read list of its own.
// The Go code makes its tents.
func NewCamp(t *testing.T, policy string, read ...string) *Project {
	t.Helper()
	return Maker{}.NewCamp(t, policy, read...)
}

// NewCamp returns a project whose camp is started with the policy given, the lines under read and the attacking program.
// The logins in it are settled. The policy must not have a read list of its own.
func (maker Maker) NewCamp(t *testing.T, policy string, read ...string) *Project {
	t.Helper()
	project := maker.NewProject(t)
	quoted := []string{strconv.Quote(Attacker(t))}
	for _, line := range read {
		quoted = append(quoted, strconv.Quote(line))
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\n"+policy+"\nread: ["+strings.Join(quoted, ", ")+"]\n")
	project.MustRun(t, "up", "--yes")
	return project
}

// MustRun runs a command of tenter that must succeed and say no error, and returns what it said.
func (project *Project) MustRun(t *testing.T, arguments ...string) string {
	t.Helper()
	output, code := project.Tenter(t, arguments...)
	if code != 0 {
		t.Fatalf("tenter %v ended with %d: %s", arguments, code, output)
	}
	for line := range strings.Lines(output) {
		if !strings.HasPrefix(line, "tenter: ") || strings.HasPrefix(line, "tenter: error: ") {
			t.Errorf("tenter %v said %q; want only messages, and no error", arguments, line)
		}
	}
	return output
}

// StateOf returns the content, rights and number on the disk of the file at path, or "gone" when there is none.
func StateOf(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "gone"
	} else if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%q %v %d", content, info.Mode(), info.Sys().(*syscall.Stat_t).Ino)
}

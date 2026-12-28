// maker.go runs a test once with each program that can make the tents: the Go code, and the program in Rust.

package tenttest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/tenter/internal/cli"
	"github.com/Knatte18/tenter/internal/inside"
)

// makerFile is the file in the folder Machine that holds the path of the program that makes the tents.
// There is none when the Go code makes them.
const makerFile = "tent-maker"

// rustPrefix begins the name of the folder around each project whose tents the Rust program makes.
// It is short, since the path of a socket can hold only about 100 characters.
const rustPrefix = "rust-"

// Maker is what makes the tents of a project. The zero value stands for the Go code.
type Maker struct {
	// rustProgram is the full path of the Rust program, and empty for the Go code.
	rustProgram string
}

// EachMaker runs test once with the Go code and once with the Rust program.
// The project of the test must come from the maker that it gets.
func EachMaker(t *testing.T, test func(t *testing.T, maker Maker)) {
	t.Helper()
	t.Run("Go", func(t *testing.T) { test(t, Maker{}) })
	t.Run("Rust", func(t *testing.T) { test(t, RustMaker(t)) })
}

// RustMaker returns the Rust program as it is in this repository.
func RustMaker(t *testing.T) Maker {
	t.Helper()
	path, err := builtRustProgram()
	if err != nil {
		t.Fatal(err)
	}
	return Maker{rustProgram: path}
}

// NewProject returns an empty project that is gone when the test ends, with the daemons of its camps.
// When the maker is the Rust program, a tent or a git room that the Go code makes ends before its program starts.
func (maker Maker) NewProject(t *testing.T) *Project {
	t.Helper()
	if maker.rustProgram == "" {
		return newProject(t, "")
	}
	project := newProject(t, rustPrefix)
	project.MakeTentsWith(t, maker.rustProgram)
	return project
}

// MakeTentsWith has the program at path, which must be a full path, make the tents of the project from now on.
func (project *Project) MakeTentsWith(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Machine, makerFile), []byte(path), 0o600); err != nil {
		t.Fatal(err)
	}
}

// CopyTo copies the maker's program, which must be the Rust one, to a new file at path.
// It makes the folders that the file lies in, and returns path.
func (maker Maker) CopyTo(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(maker.rustProgram)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// CheckProcess fails the test when the process that waits for a live tent runs another file than the maker's.
func (maker Maker) CheckProcess(t *testing.T, process int) {
	t.Helper()
	want := maker.rustProgram
	if want == "" {
		own, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		want = own
	}
	if got, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", process)); err != nil || got != want {
		t.Errorf("the process %d runs %s, %v; want %s", process, got, err, want)
	}
}

// makerIn returns what makes the tents of the project that has the folder machine, for the user with the number given.
func makerIn(userNumber, machine string) cli.TentMaker {
	path := makerPathIn(machine)
	if path == "" {
		return cli.TentMaker{}
	}
	own, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return cli.TentMaker{Path: path, Tenter: []string{own, tenterWord, userNumber, machine}}
}

// makerPathIn returns the path of the program that makes the tents of the project that has the folder machine.
// It returns nothing when the Go code makes them.
func makerPathIn(machine string) string {
	path, err := os.ReadFile(filepath.Join(machine, makerFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		panic(err)
	}
	return string(path)
}

// refuseTentOfGo ends this process when it is the first in a tent or a git room of the Go code,
// and the project is one whose tents the Rust program makes.
// arguments are all those of this process.
func refuseTentOfGo(arguments []string) {
	if len(arguments) != 2 || arguments[1] != inside.Argument {
		return
	}
	// The first names the policy and the second the home folder, and both lie in the folder around the project.
	// A git room has only the second.
	for _, file := range []string{"/etc/tenter", "/etc/passwd"} {
		content, err := os.ReadFile(file)
		if err == nil && strings.Contains(string(content), "/"+rustPrefix) {
			panic("the Go code made this tent, and the test wants the Rust program to make it")
		}
	}
}

// builtRustProgram builds the Rust program as a release does, once in each process, and returns its full path.
var builtRustProgram = sync.OnceValues(func() (string, error) {
	root, err := repositoryFolder()
	if err != nil {
		return "", err
	}
	if err := lookAtRustFiles(root); err != nil {
		return "", err
	}
	build := exec.Command("cargo", "build", "--release", "--locked", "--message-format=json")
	build.Dir = root
	var said bytes.Buffer
	build.Stderr = &said
	told, err := build.Output()
	if err != nil {
		return "", fmt.Errorf("build the program in Rust: %w\n%s", err, said.String())
	}
	for line := range bytes.Lines(told) {
		var message struct {
			Executable string `json:"executable"`
		}
		if err := json.Unmarshal(line, &message); err != nil {
			return "", fmt.Errorf("cargo wrote %q: %w", line, err)
		}
		if message.Executable != "" {
			return filepath.EvalSymlinks(message.Executable)
		}
	}
	return "", errors.New("cargo named no program that it built")
})

// repositoryFolder returns the folder of the repository that the test runs in.
func repositoryFolder() (string, error) {
	folder, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(folder, "go.mod")); err == nil {
			return folder, nil
		}
		around := filepath.Dir(folder)
		if around == folder {
			return "", errors.New("the test runs in no folder of the repository")
		}
		folder = around
	}
}

// lookAtRustFiles looks at each file that the Rust program is built from.
// Go keeps the result of a test run until a file changes that the run has looked at, and does not see what Cargo reads.
func lookAtRustFiles(root string) error {
	for _, name := range []string{"rust", ".cargo", "Cargo.toml", "Cargo.lock"} {
		err := filepath.WalkDir(filepath.Join(root, name), func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			_, err = os.Stat(path)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

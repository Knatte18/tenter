// maker.go builds the Rust program that makes the tents and git rooms, and says which such program a project has.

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
	"sync"
	"testing"

	"github.com/Knatte18/tenter/internal/cli"
)

// makerFile is the file in the folder Machine that holds the path of the program that makes the tents.
const makerFile = "tent-maker"

// tentMaker returns the full path of the program that makes the tents, as it is in this repository.
func tentMaker(t *testing.T) string {
	t.Helper()
	path, err := builtRustProgram()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// MakeTentsWith has the program at path, which must be a full path, make the tents of the project from now on.
func (project *Project) MakeTentsWith(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Machine, makerFile), []byte(path), 0o600); err != nil {
		t.Fatal(err)
	}
}

// CopyTentMaker copies the program that makes the tents to a new file at path.
// It makes the folders that the file lies in, and returns path.
func CopyTentMaker(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(tentMaker(t))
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

// CheckTentMaker fails the test when the process with the number given does not run the program that makes the tents.
func CheckTentMaker(t *testing.T, process int) {
	t.Helper()
	want := tentMaker(t)
	if got, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", process)); err != nil || got != want {
		t.Errorf("the process %d runs %s, %v; want %s", process, got, err, want)
	}
}

// makerIn returns what makes the tents of the project that has the folder machine, for the user with the number given.
func makerIn(userNumber, machine string) cli.TentMaker {
	own, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return cli.TentMaker{Path: makerPathIn(machine), Tenter: []string{own, tenterWord, userNumber, machine}}
}

// makerPathIn returns the path of the program that makes the tents of the project that has the folder machine.
// It returns nothing when machine is the folder of no project.
func makerPathIn(machine string) string {
	path, err := os.ReadFile(filepath.Join(machine, makerFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		panic(err)
	}
	return string(path)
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
	for _, name := range []string{"rust", ".cargo", "Cargo.toml", "Cargo.lock", "internal/packs"} {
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

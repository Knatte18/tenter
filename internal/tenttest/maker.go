// maker.go builds the Rust programs, and says which programs a project has.
// The released one makes the tents and git rooms.
// The other takes its times and its machine from a test, and does all else that tenter does.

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
	"syscall"
	"testing"
)

// The files in the folder Machine that each hold the path of a program.
const (
	// makerFile is for the program that makes the tents.
	makerFile = "tent-maker"
	// proxyFile is for the program that carries the network traffic of the tents.
	proxyFile = "proxy"
)

// machineWord is the argument that has the program in rust/tester work for the machine of a test.
// The number of the user and the folder of the machine follow it.
const machineWord = "on-machine"

const (
	// builtCommit is the commit that the programs in Rust name as their own in a test.
	// It is the same after each commit, which would otherwise have Cargo build them anew.
	builtCommit = "0000000000000000000000000000000000000000"
	// buildFolder is where they are built, seen from the repository.
	// A build there and one that names the real commit do not undo each other.
	buildFolder = "target/go-tests"
)

// rustPrograms holds the full paths of the programs in Rust, as they are in this repository.
type rustPrograms struct {
	// maker is the released program, and tester the one that is only for tests.
	maker, tester string
}

// rustProgramsOf returns the programs in Rust, which are built when they are not yet.
func rustProgramsOf(t *testing.T) rustPrograms {
	t.Helper()
	built, err := builtRustPrograms()
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// tentMaker returns the full path of the program that makes the tents, as it is in this repository.
func tentMaker(t *testing.T) string {
	t.Helper()
	return rustProgramsOf(t).maker
}

// Tester returns the full path of the program that does the commands of every Project, as it is in this repository.
// It takes the times and the machine from the test, and is in no release.
func Tester(t *testing.T) string {
	t.Helper()
	return rustProgramsOf(t).tester
}

// MakeTentsWith has the program at path, which must be a full path, make the tents of the project from now on.
func (project *Project) MakeTentsWith(t *testing.T, path string) {
	t.Helper()
	project.writeProgramPath(t, makerFile, path)
}

// CarryTrafficWith has the program at path, which must be a full path, be the proxy of the project.
// It holds for the camps that are started from now on.
func (project *Project) CarryTrafficWith(t *testing.T, path string) {
	t.Helper()
	project.writeProgramPath(t, proxyFile, path)
}

// writeProgramPath puts the path of a program in the file name of the folder Machine.
func (project *Project) writeProgramPath(t *testing.T, name, path string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Machine, name), []byte(path), 0o600); err != nil {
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
	// A process that another test starts would keep the file open for writing, and the kernel then refuses to run it.
	syscall.ForkLock.RLock()
	err = os.WriteFile(path, content, 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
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

// builtRustPrograms builds the programs in Rust as a release does, once in each process.
var builtRustPrograms = sync.OnceValues(func() (rustPrograms, error) {
	root, err := repositoryFolder()
	if err != nil {
		return rustPrograms{}, err
	}
	if err := lookAtRustFiles(root); err != nil {
		return rustPrograms{}, err
	}
	build := exec.Command("cargo", "build", "--release", "--locked", "--workspace", "--message-format=json", "--target-dir", buildFolder)
	build.Dir = root
	build.Env = append(os.Environ(), "TENTER_GIVEN_COMMIT="+builtCommit)
	var said bytes.Buffer
	build.Stderr = &said
	told, err := build.Output()
	if err != nil {
		return rustPrograms{}, fmt.Errorf("build the programs in Rust: %w\n%s", err, said.String())
	}
	paths := map[string]string{}
	for line := range bytes.Lines(told) {
		var message struct {
			Executable string `json:"executable"`
			Target     struct {
				Name string `json:"name"`
			} `json:"target"`
		}
		if err := json.Unmarshal(line, &message); err != nil {
			return rustPrograms{}, fmt.Errorf("cargo wrote %q: %w", line, err)
		}
		if message.Executable == "" {
			continue
		}
		if paths[message.Target.Name], err = filepath.EvalSymlinks(message.Executable); err != nil {
			return rustPrograms{}, err
		}
	}
	built := rustPrograms{maker: paths["tenter"], tester: paths["tenter-tester"]}
	if built.maker == "" || built.tester == "" {
		return rustPrograms{}, fmt.Errorf("cargo named only the programs %v", paths)
	}
	return built, nil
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

// lookAtRustFiles looks at each file that the Rust programs are built from.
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

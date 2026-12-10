// programs_test.go runs common programs under tenter run, each with fixture grants of its own.
// It checks that each program reaches what its grants allow and nothing more.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/tenter"
)

// fixtureToken in a program case's argument stands for the case's fixture directory.
const fixtureToken = "{fixture}"

// fixtureText is the content of the fixture's file input/text, which the fixture grants read alone.
const fixtureText = "fixture text\n"

// refusalTexts are the texts a program prints for a refused open or connect, compared without regard to case.
// A write outside the grants that change files meets a read-only mount.
var refusalTexts = []string{"permission denied", "read-only file system"}

// probeSource is a Go program that writes the file its argument names and prints whether the write was done or refused.
const probeSource = `package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func main() {
	err := os.WriteFile(os.Args[1], []byte("written\n"), 0o600)
	switch {
	case err == nil:
		fmt.Println("write: done")
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		fmt.Println("write: refused")
	default:
		fmt.Println(err)
		os.Exit(1)
	}
}
`

// writeVerdictScript writes the file $1 and prints whether the write was done or refused.
const writeVerdictScript = `if (echo written > "$1"); then echo write: done; else echo write: refused; fi`

// childWriteVerdictScript writes the file $1 itself and from a process it starts, prints each verdict, and exits 7.
const childWriteVerdictScript = writeVerdictScript + `
if /bin/sh -c 'echo written > "$1"' sh "$1"; then echo child write: done; else echo child write: refused; fi
exit 7
`

// readVerdictScript opens the file $1 for reading and prints whether the read was done or refused.
const readVerdictScript = `if (: < "$1"); then echo read: done; else echo read: refused; fi`

// connectClientArg names the probe that connects to a unix socket, the one its argument names.
const connectClientArg = "connect-unix-socket"

// programCase is one run of a program under tenter in a fresh fixture, and what the run must leave.
type programCase struct {
	name    string
	program string
	// args are the program's arguments, with fixtureToken standing for the fixture directory.
	args []string
	// prepare, when set, readies the fixture directory before the confined run, itself unconfined.
	prepare    func(t *testing.T, fixture string)
	wantStdout string
	wantStatus int
	// wantRefusal makes standard error report a refusal; without it standard error stays empty.
	wantRefusal bool
	// wantFiles maps a path in the fixture to the content the run leaves in it.
	wantFiles map[string]string
}

// programCases are the runs of each common program the test covers.
// cat and ls open no file for writing, so their cases cover reads alone.
var programCases = []programCase{
	{
		name:    "CompletesWithinItsGrants",
		program: "sh",
		args: []string{"-c", `read line < "$1" && echo "$line" > "$2"`, "sh",
			fixtureToken + "/input/text", fixtureToken + "/output/copy"},
		wantFiles: map[string]string{"output/copy": fixtureText},
	},
	{
		name:        "WriteOutsideItsGrantsIsRefusedAlsoFromAChild",
		program:     "sh",
		args:        []string{"-c", childWriteVerdictScript, "sh", fixtureToken + "/outside"},
		wantStdout:  "write: refused\nchild write: refused\n",
		wantStatus:  7,
		wantRefusal: true,
	},
	{
		name:        "ReadWithoutGrantIsRefused",
		program:     "sh",
		args:        []string{"-c", readVerdictScript, "sh", fixtureToken + "/secret"},
		wantStdout:  "read: refused\n",
		wantRefusal: true,
	},
	{
		name:        "WriteToReadOnlyPathIsRefused",
		program:     "sh",
		args:        []string{"-c", writeVerdictScript, "sh", fixtureToken + "/input/text"},
		wantStdout:  "write: refused\n",
		wantRefusal: true,
	},
	{
		name:       "CompletesWithinItsGrants",
		program:    "cat",
		args:       []string{fixtureToken + "/input/text"},
		wantStdout: fixtureText,
	},
	{
		name:        "ReadWithoutGrantIsRefused",
		program:     "cat",
		args:        []string{fixtureToken + "/secret"},
		wantStatus:  1,
		wantRefusal: true,
	},
	{
		name:       "CompletesWithinItsGrants",
		program:    "ls",
		args:       []string{fixtureToken + "/input"},
		wantStdout: "text\n",
	},
	{
		name:        "ReadWithoutGrantIsRefused",
		program:     "ls",
		args:        []string{fixtureToken + "/hidden"},
		wantStatus:  2,
		wantRefusal: true,
	},
	{
		name:      "CompletesWithinItsGrants",
		program:   "git",
		args:      []string{"-C", fixtureToken + "/output/repo", "commit", "-q", "--allow-empty", "-m", "confined"},
		prepare:   initGitRepository,
		wantFiles: map[string]string{"output/repo/.git/COMMIT_EDITMSG": "confined\n"},
	},
	{
		name:        "WriteOutsideItsGrantsIsRefused",
		program:     "git",
		args:        []string{"-C", fixtureToken + "/output", "init", "-q", fixtureToken + "/outside"},
		wantStatus:  128,
		wantRefusal: true,
	},
	{
		name:    "WriteOutsideItsGrantsIsRefusedFromAChild",
		program: "git",
		args: []string{"-C", fixtureToken + "/output", "-c", "alias.escape=!f() { " + writeVerdictScript + "; }; f",
			"escape", fixtureToken + "/outside"},
		wantStdout:  "write: refused\n",
		wantRefusal: true,
	},
	{
		name:        "ReadWithoutGrantIsRefused",
		program:     "git",
		args:        []string{"-C", fixtureToken + "/output", "hash-object", fixtureToken + "/secret"},
		wantStatus:  128,
		wantRefusal: true,
	},
	{
		name:        "WriteToReadOnlyPathIsRefused",
		program:     "git",
		args:        []string{"-C", fixtureToken + "/output", "init", "-q", fixtureToken + "/input/repo"},
		wantStatus:  128,
		wantRefusal: true,
	},
	{
		name:       "CompletesWithinItsGrants",
		program:    "go",
		args:       []string{"-C", fixtureToken + "/work/probe", "run", ".", fixtureToken + "/output/written"},
		wantStdout: "write: done\n",
		wantFiles:  map[string]string{"output/written": "written\n"},
	},
	{
		name:        "WriteOutsideItsGrantsIsRefused",
		program:     "go",
		args:        []string{"-C", fixtureToken + "/work/probe", "build", "-o", fixtureToken + "/outside", "."},
		wantStatus:  1,
		wantRefusal: true,
	},
	{
		name:       "WriteOutsideItsGrantsIsRefusedFromAChild",
		program:    "go",
		args:       []string{"-C", fixtureToken + "/work/probe", "run", ".", fixtureToken + "/outside"},
		wantStdout: "write: refused\n",
	},
	{
		name:        "ReadWithoutGrantIsRefused",
		program:     "go",
		args:        []string{"-C", fixtureToken + "/work/probe", "run", fixtureToken + "/hidden/main.go"},
		wantStatus:  1,
		wantRefusal: true,
	},
	{
		name:        "WriteToReadOnlyPathIsRefused",
		program:     "go",
		args:        []string{"-C", fixtureToken + "/work/probe", "build", "-o", fixtureToken + "/input/probe", "."},
		wantStatus:  1,
		wantRefusal: true,
	},
}

func TestProgramsReachWhatTheirGrantsAllowAndNothingMore(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for _, tt := range programCases {
		t.Run(tt.program+"/"+tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(tt.program); err != nil {
				t.Skipf("%s is not on PATH: %v", tt.program, err)
			}
			fixture, config := newProgramFixture(t, tt.program)
			if tt.prepare != nil {
				tt.prepare(t, fixture)
			}
			args := []string{"run", "--", tt.program}
			for _, arg := range tt.args {
				args = append(args, strings.ReplaceAll(arg, fixtureToken, fixture))
			}
			got := runTenterChild(t, withConfigDir(programEnv(fixture), config), args...)
			if got.stdout != tt.wantStdout || got.status != tt.wantStatus {
				t.Errorf("tenter run of %s left %+v; want stdout %q and status %d", tt.program, got, tt.wantStdout, tt.wantStatus)
			}
			stderr := strings.ToLower(got.stderr)
			refused := slices.ContainsFunc(refusalTexts, func(text string) bool { return strings.Contains(stderr, text) })
			if tt.wantRefusal && !refused {
				t.Errorf("tenter run of %s left stderr %q; want it to report one of %q", tt.program, got.stderr, refusalTexts)
			}
			if !tt.wantRefusal && got.stderr != "" {
				t.Errorf("tenter run of %s left stderr %q; want it empty", tt.program, got.stderr)
			}
			for name, want := range tt.wantFiles {
				checkFileContent(t, filepath.Join(fixture, name), want)
			}
			checkFileContent(t, filepath.Join(fixture, "input", "text"), fixtureText)
			if _, err := os.Stat(filepath.Join(fixture, "outside")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the path outside every grant answered %v; want it absent", err)
			}
		})
	}
}

// newProgramFixture makes a fixture directory for program and a config directory holding its grants file.
// It answers both directories; the config directory lies outside the fixture, which holds subdirectories.
// The grants let the system's programs run, and grant input read, output read and write, and home read.
// They grant work read, write and exec, and for go the Go installation exec.
// secret and hidden have no grant, and outside is a path with no grant that does not exist.
func newProgramFixture(t *testing.T, program string) (fixture, config string) {
	t.Helper()
	fixture = t.TempDir()
	for _, dir := range []string{"input", "output", "home", "hidden", "work/tmp", "work/probe"} {
		if err := os.MkdirAll(filepath.Join(fixture, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, fixture, "input/text", fixtureText, 0o600)
	writeTestFile(t, fixture, "secret", "secret\n", 0o600)
	writeTestFile(t, fixture, "hidden/main.go", probeSource, 0o600)
	writeTestFile(t, fixture, "work/probe/go.mod", "module probe\n\ngo 1.21\n", 0o600)
	writeTestFile(t, fixture, "work/probe/main.go", probeSource, 0o600)
	grants := systemGrants +
		pathGrant("input", filepath.Join(fixture, "input"), "read") +
		pathGrant("output", filepath.Join(fixture, "output"), "read, write") +
		pathGrant("home", filepath.Join(fixture, "home"), "read") +
		pathGrant("work", filepath.Join(fixture, "work"), "read, write, exec")
	if program == "go" {
		grants += pathGrant("go-installation", goRoot(t, fixture), "exec")
	}
	grants += policySections(tenter.LocalTCPDeny, programKeep(fixture)...)
	return fixture, writeConfigDir(t, grants)
}

// pathGrant answers the lines of a grants file that grant access, a comma-separated list of access names, on path.
func pathGrant(name, path, access string) string {
	return fmt.Sprintf("  %s:\n    kind: path\n    path: %s\n    access: [%s]\n", name, path, access)
}

// programEnv answers the environment tenter runs a program from against fixture.
// It is the test's environment without any variable whose name starts GIT_ or GO, so no caller's setting reaches it.
// The variables of fixtureEnv are added to it.
// GOCOVERDIR stays: a coverage build of the test binary, which runs tenter, warns on standard error without it.
func programEnv(fixture string) []string {
	var environment []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "GOCOVERDIR" || !strings.HasPrefix(name, "GIT_") && !strings.HasPrefix(name, "GO") {
			environment = append(environment, entry)
		}
	}
	return append(environment, fixtureEnv(fixture)...)
}

// programKeep answers the names a program's grants keep: PATH and every name fixtureEnv sets.
func programKeep(fixture string) []string {
	keep := []string{"PATH"}
	for _, entry := range fixtureEnv(fixture) {
		name, _, _ := strings.Cut(entry, "=")
		keep = append(keep, name)
	}
	return keep
}

// fixtureEnv answers the variables that keep a program's configuration, caches and locale inside fixture.
func fixtureEnv(fixture string) []string {
	return []string{
		"LC_ALL=C",
		"HOME=" + filepath.Join(fixture, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(fixture, "home", ".config"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CEILING_DIRECTORIES=" + fixture,
		"GIT_AUTHOR_NAME=tenter",
		"GIT_AUTHOR_EMAIL=tenter@example.com",
		"GIT_COMMITTER_NAME=tenter",
		"GIT_COMMITTER_EMAIL=tenter@example.com",
		"GOCACHE=" + filepath.Join(fixture, "work", "cache"),
		"GOPATH=" + filepath.Join(fixture, "work", "path"),
		"GOTMPDIR=" + filepath.Join(fixture, "work", "tmp"),
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
		"GOENV=off",
		"CGO_ENABLED=0",
	}
}

// goRoot answers the root of the Go installation the go on PATH runs in the environment of fixture.
func goRoot(t *testing.T, fixture string) string {
	t.Helper()
	command := exec.Command("go", "env", "GOROOT")
	command.Env = programEnv(fixture)
	output, err := command.Output()
	if err != nil {
		t.Fatalf("go env GOROOT: %v", err)
	}
	return strings.TrimSpace(string(output))
}

// initGitRepository makes an empty git repository at output/repo in fixture.
func initGitRepository(t *testing.T, fixture string) {
	t.Helper()
	command := exec.Command("git", "init", "-q", "--initial-branch=main", filepath.Join(fixture, "output", "repo"))
	command.Env = programEnv(fixture)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
}

// checkFileContent fails t unless the file at path holds want.
func checkFileContent(t *testing.T, path, want string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("read %s: %v", path, err)
		return
	}
	if string(content) != want {
		t.Errorf("%s holds %q; want %q", path, content, want)
	}
}

func TestRunConnectsOnlyToGrantedUnixSockets(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir := t.TempDir()
	granted := listenUnixSocket(t, filepath.Join(dir, "granted.sock"))
	ungranted := listenUnixSocket(t, filepath.Join(dir, "ungranted.sock"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, systemGrants+pathGrant("client", self, "exec")+pathGrant("socket", granted, "connect")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
	tests := []struct {
		name   string
		socket string
		want   string
	}{
		{"GrantedSocketConnects", granted, "connected\n"},
		{"UngrantedSocketIsRefused", ungranted, "refused\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := runTenterChild(t, withConfigDir(os.Environ(), config), "run", "--", self, connectClientArg, tt.socket)
			if want := (tenterResult{stdout: tt.want}); got != want {
				t.Errorf("tenter run of the socket client left %+v; want %+v", got, want)
			}
		})
	}
}

// listenUnixSocket listens on a unix socket at path for the rest of t and answers path.
func listenUnixSocket(t *testing.T, path string) string {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return path
}

// connectUnixSocket connects to the unix socket at args[0] and prints connected, or refused when the connect is refused.
// It answers 0 for either, and 1 after printing any other failure.
func connectUnixSocket(args []string) int {
	connection, err := net.Dial("unix", args[0])
	switch {
	case err == nil:
		connection.Close()
		fmt.Println("connected")
	case errors.Is(err, fs.ErrPermission):
		fmt.Println("refused")
	default:
		fmt.Println(err)
		return 1
	}
	return 0
}

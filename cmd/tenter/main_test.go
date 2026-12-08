// main_test.go runs tenter in a child copy of the test binary and checks its exit status, its output and its confinement.

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Knatte18/tenter"
	"github.com/Knatte18/tenter/internal/landlocktest"
)

// childEnv names the variable that, set to 1, turns the test binary into tenter run with the binary's arguments.
const childEnv = "TENTER_COMMAND_CHILD"

// settingPathEnv names the variable that, when set, names the file the child reads `dev.tty.legacy_tiocsti` from.
const settingPathEnv = "TENTER_COMMAND_SETTING"

// usageLine is the line tenter prints after a usage error's text.
const usageLine = "; usage: tenter run --grants <file> -- <program> [<args>]\n"

// systemGrants is the body of a grants file that lets /bin/sh and the programs it starts load and run.
// It also lets them write to /dev/null.
const systemGrants = "grants:\n" +
	"  usr:\n    kind: path\n    path: /usr\n    access: [exec]\n" +
	"  bin:\n    kind: path\n    path: /bin\n    access: [exec]\n" +
	"  lib:\n    kind: path\n    path: /lib\n    access: [exec]\n" +
	"  lib64:\n    kind: path\n    path: /lib64\n    access: [exec]\n" +
	"  etc:\n    kind: path\n    path: /etc\n    access: [read]\n" +
	"  dev-null:\n    kind: path\n    path: /dev/null\n    access: [read, write]\n"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "1" {
		settingPath := legacyTIOCSTIPath
		if path := os.Getenv(settingPathEnv); path != "" {
			settingPath = path
		}
		os.Exit(runTenter(os.Args[1:], settingPath))
	}
	os.Exit(m.Run())
}

// tenterResult is what a run of tenter left: its standard output and error, and its exit status.
type tenterResult struct {
	stdout string
	stderr string
	status int
}

// runTenterChild runs tenter with args in a child copy of the test binary and answers what the run left.
// The child's environment is the test's with extraEnv, a list of NAME=value entries, added to it.
func runTenterChild(t *testing.T, extraEnv []string, args ...string) tenterResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Env = append(append(os.Environ(), childEnv+"=1"), extraEnv...)
	var stdout, stderr bytes.Buffer
	child.Stdout = &stdout
	child.Stderr = &stderr
	var exitErr *exec.ExitError
	if err := child.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run tenter %q: %v", args, err)
	}
	return tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
}

// requireRestriction skips or fails t unless the kernel and its terminal input setting let tenter restrict a program.
func requireRestriction(t *testing.T) {
	t.Helper()
	landlocktest.Require(t, tenter.CheckLegacyTIOCSTI(readLegacyTIOCSTI(legacyTIOCSTIPath)))
}

// writeTestFile writes content to the file name in dir with mode and answers its path.
func writeTestFile(t *testing.T, dir, name, content string, mode fs.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUsageErrorExits125WithOneLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{"NoVerb", nil, "tenter: no verb given" + usageLine},
		{"UnknownVerb", []string{"start", "--", "/bin/true"}, `tenter: unknown verb "start"` + usageLine},
		{"NoProgram", []string{"run"}, "tenter: no program given" + usageLine},
		{"NoProgramAfterSeparator", []string{"run", "--"}, "tenter: no program given" + usageLine},
		{"NoGrants", []string{"run", "--", "/bin/true"}, "tenter: no grants file given" + usageLine},
		{"GrantsWithoutFile", []string{"run", "--grants"}, "tenter: flag needs an argument: -grants" + usageLine},
		{"GrantsWithEmptyFile", []string{"run", "--grants=", "--", "/bin/true"}, "tenter: --grants names no file" + usageLine},
		{"UnknownFlag", []string{"run", "--all", "--", "/bin/true"}, "tenter: flag provided but not defined: -all" + usageLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := tenterResult{stderr: tt.wantStderr, status: exitRefused}
			if got := runTenterChild(t, nil, tt.args...); got != want {
				t.Errorf("tenter %q left %+v; want %+v", tt.args, got, want)
			}
		})
	}
}

func TestRunFailureExitsWithItsStatusAndOneLine(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir := t.TempDir()
	grantsFile := writeTestFile(t, dir, "grants.yaml", systemGrants, 0o600)
	badAccess := writeTestFile(t, dir, "bad-access.yaml",
		"grants:\n  scratch:\n    kind: path\n    path: /srv/scratch\n    access: [fly]\n", 0o600)
	unknownKey := writeTestFile(t, dir, "unknown-key.yaml",
		"grants:\n  scratch:\n    kind: path\n    path: /srv/scratch\n    acces: [read]\n", 0o600)
	ungranted := writeTestFile(t, dir, "ungranted", "#!/bin/sh\nexit 0\n", 0o700)
	settingAt1 := writeTestFile(t, dir, "legacy_tiocsti", "1\n", 0o600)
	tests := []struct {
		name string
		env  []string
		args []string
		want tenterResult
	}{
		{
			"TerminalSettingOtherThan0Exits125",
			[]string{settingPathEnv + "=" + settingAt1},
			[]string{"run", "--grants", grantsFile, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: dev.tty.legacy_tiocsti reads \"1\", so a restricted process could type into the caller's terminal; " +
					"way forward: set `dev.tty.legacy_tiocsti` to `0` as root\n",
				status: exitRefused,
			},
		},
		{
			"GrantWithUnknownAccessExits125NamingTheGrant",
			nil,
			[]string{"run", "--grants", badAccess, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant scratch in " + badAccess +
					` names the access "fly"; must be one of [connect exec ioctl read write]` + "\n",
				status: exitRefused,
			},
		},
		{
			"GrantsFileWithUnknownKeyExits125OnOneLine",
			nil,
			[]string{"run", "--grants", unknownKey, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grants file " + unknownKey +
					" is not valid: yaml: unmarshal errors: line 5: field acces not found in type tenter.Grant\n",
				status: exitRefused,
			},
		},
		{
			"BareNameNotOnPathExits127",
			nil,
			[]string{"run", "--grants", grantsFile, "--", "tenter-test-missing-program"},
			tenterResult{
				stderr: `tenter: exec: "tenter-test-missing-program": executable file not found in $PATH` + "\n",
				status: exitNotFound,
			},
		},
		{
			"MissingPathExits127",
			nil,
			[]string{"run", "--grants", grantsFile, "--", filepath.Join(dir, "missing")},
			tenterResult{
				stderr: `tenter: exec: "` + filepath.Join(dir, "missing") + `": stat ` + filepath.Join(dir, "missing") +
					": no such file or directory\n",
				status: exitNotFound,
			},
		},
		{
			"DirectoryExits126",
			nil,
			[]string{"run", "--grants", grantsFile, "--", dir},
			tenterResult{stderr: `tenter: exec: "` + dir + `": is a directory` + "\n", status: exitCannotRun},
		},
		{
			"ProgramOutsideEveryExecGrantExits126",
			nil,
			[]string{"run", "--grants", grantsFile, "--", ungranted},
			tenterResult{stderr: "tenter: exec " + ungranted + ": permission denied\n", status: exitCannotRun},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runTenterChild(t, tt.env, tt.args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", tt.args, got, tt.want)
			}
		})
	}
}

// confinedScript reads the file $1, then writes the file $2 itself and from a process it starts, and exits 7.
// It prints the file's content and whether each write was done or refused.
const confinedScript = `cat "$1"
if (echo written > "$2") 2>/dev/null; then echo write: done; else echo write: refused; fi
if /bin/sh -c 'echo written > "$1"' sh "$2" 2>/dev/null; then echo child write: done; else echo child write: refused; fi
exit 7
`

func TestRunConfinesTheProgramAndEveryProcessItStarts(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir := t.TempDir()
	granted := writeTestFile(t, dir, "granted", "granted content\n", 0o600)
	grantsFile := writeTestFile(t, dir, "grants.yaml",
		systemGrants+"  granted:\n    kind: path\n    path: "+granted+"\n    access: [read]\n", 0o600)
	refused := filepath.Join(dir, "refused")
	got := runTenterChild(t, nil, "run", "--grants", grantsFile, "--", "/bin/sh", "-c", confinedScript, "sh", granted, refused)
	want := tenterResult{stdout: "granted content\nwrite: refused\nchild write: refused\n", status: 7}
	if got != want {
		t.Errorf("tenter run of the confined script left %+v; want %+v", got, want)
	}
	if _, err := os.Stat(refused); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the file the confined script was refused to write answered %v; want it absent", err)
	}
}

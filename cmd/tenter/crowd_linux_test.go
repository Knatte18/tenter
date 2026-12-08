//go:build linux

// crowd_linux_test.go starts many restricted programs through tenter run at once.
// It checks that each stays within its own grants, reaches no other's files and holds no leaked descriptor.

package main

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Knatte18/tenter/tenter"
)

// crowdSize is the number of restricted programs the crowd test runs at once.
const crowdSize = 64

// crowdScript writes $1/mine, prints ready and waits until the file $2/go exists.
// It then tries to read $3/mine and to write $3/theirs, and prints each verdict.
// It lists the descriptors ls holds: those the shell passed on, and ls's own one on the listed directory.
const crowdScript = `echo mine > "$1/mine" || exit 1
echo ready
while [ ! -e "$2/go" ]; do sleep 0.05; done
if (: < "$3/mine") 2>/dev/null; then echo read other: done; else echo read other: refused; fi
if (echo theirs > "$3/theirs") 2>/dev/null; then echo write other: done; else echo write other: refused; fi
echo descriptors $(ls /proc/self/fd)
`

func TestManyProgramsAtOnceEachStayWithinTheirOwnGrants(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	base := t.TempDir()
	gate := filepath.Join(base, "gate")
	if err := os.Mkdir(gate, 0o700); err != nil {
		t.Fatal(err)
	}
	own := func(index int) string { return filepath.Join(base, "program-"+strconv.Itoa(index%crowdSize)) }
	type running struct {
		child  *exec.Cmd
		output *bufio.Reader
	}
	crowd := make([]running, crowdSize)
	for index := range crowd {
		if err := os.Mkdir(own(index), 0o700); err != nil {
			t.Fatal(err)
		}
		grantsFile := writeTestFile(t, base, "grants-"+strconv.Itoa(index)+".yaml",
			systemGrants+pathGrant("own", own(index), "read, write")+pathGrant("gate", gate, "read")+
				pathGrant("proc", "/proc", "read")+
				policySections(tenter.LocalTCPDeny, "PATH"), 0o600)
		child, output := startTenterChild(t, "run", "--grants", grantsFile, "--",
			"sh", "-c", crowdScript, "sh", own(index), gate, own(index+1))
		crowd[index] = running{child, output}
	}
	// Every program runs at once before any tries another's files.
	for _, program := range crowd {
		readReady(t, program.output)
	}
	writeTestFile(t, gate, "go", "", 0o600)

	const want = "read other: refused\nwrite other: refused\ndescriptors 0 1 2 3\n"
	for index, program := range crowd {
		rest, err := io.ReadAll(program.output)
		if err != nil {
			t.Errorf("read program %d's output: %v", index, err)
		}
		var exitErr *exec.ExitError
		if err := program.child.Wait(); err != nil && !errors.As(err, &exitErr) {
			t.Errorf("wait for program %d: %v", index, err)
		}
		if status := program.child.ProcessState.ExitCode(); string(rest) != want || status != 0 {
			t.Errorf("program %d printed %q and tenter exited %d; want %q and 0", index, rest, status, want)
		}
		checkFileContent(t, filepath.Join(own(index), "mine"), "mine\n")
		if _, err := os.Stat(filepath.Join(own(index), "theirs")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of program %d's theirs answered %v; want it absent", index, err)
		}
	}
}

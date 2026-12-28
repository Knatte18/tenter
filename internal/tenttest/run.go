// run.go runs a command of any kind, and gathers what it writes and how it ends.

package tenttest

import (
	"bufio"
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// Finished is what a command wrote, and how it ended.
type Finished struct {
	Output, Errors string
	Code           int
}

// Run runs command to its end.
func Run(t *testing.T, command *exec.Cmd) Finished {
	t.Helper()
	var output, written bytes.Buffer
	command.Stdout, command.Stderr = &output, &written
	var ended *exec.ExitError
	if err := command.Run(); err != nil && !errors.As(err, &ended) {
		t.Fatal(err)
	}
	return Finished{Output: output.String(), Errors: written.String(), Code: command.ProcessState.ExitCode()}
}

// StartReady starts command, and returns the first line it writes and a function that ends its input.
// The process is stopped when the test ends.
func StartReady(t *testing.T, command *exec.Cmd) (line string, endInput func() error) {
	t.Helper()
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var written bytes.Buffer
	command.Stderr = &written
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	line, err = bufio.NewReader(output).ReadString('\n')
	if err != nil {
		_ = command.Wait()
		t.Fatalf("%v wrote no line: %v: %s", command.Args, err, written.String())
	}
	return strings.TrimSpace(line), input.Close
}

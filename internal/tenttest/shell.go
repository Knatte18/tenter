// shell.go runs many scripts in one tent, for tests with more rows than are worth a tent each.

package tenttest

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// shellFolder is the folder in the project where a Shell keeps its scripts and what they write.
const shellFolder = "shell"

// Shell is a tent that runs one script after another.
// The project can be changed from outside between two scripts.
type Shell struct {
	project *Project
	command *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Reader
	// said holds what the command writes to standard error. It is safe to read once the command has been waited for.
	said bytes.Buffer
	// count is how many scripts were run.
	count int
}

// OpenShell starts a tent that runs scripts. The policy must open the whole project for writing.
// The tent is gone when the test ends.
func (project *Project) OpenShell(t *testing.T) *Shell {
	t.Helper()
	if err := os.Mkdir(filepath.Join(project.Folder, shellFolder), 0o755); err != nil {
		t.Fatal(err)
	}
	const loop = `while read -r script; do sh "$script" < /dev/null > "$script.output" 2> "$script.errors"; echo $?; done`
	command := project.Command("run", "sh", "-c", loop)
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	shell := &Shell{project: project, command: command, input: input, output: bufio.NewReader(output)}
	command.Stderr = &shell.said
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	return shell
}

// Run runs a script in a shell of its own that starts in folder, seen from the project.
func (shell *Shell) Run(t *testing.T, folder, script string) Finished {
	t.Helper()
	shell.count++
	name := filepath.Join(shellFolder, strconv.Itoa(shell.count))
	shell.project.Write(t, name, "cd '"+filepath.Join(shell.project.Folder, folder)+"' || exit\n"+script+"\n")
	if _, err := io.WriteString(shell.input, name+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := shell.output.ReadString('\n')
	if err != nil {
		_ = shell.input.Close()
		ended := shell.command.Wait()
		t.Fatalf("the tent ended at %s: %v, %v: %s", script, err, ended, shell.said.String())
	}
	code, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	read := func(ending string) string {
		content, err := os.ReadFile(filepath.Join(shell.project.Folder, name+ending))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	return Finished{Output: read(".output"), Errors: read(".errors"), Code: code}
}

// End ends the tent, and returns when it is gone.
// The errors it returns are what was written for the tent as a whole, which no result of a script holds.
func (shell *Shell) End(t *testing.T) Finished {
	t.Helper()
	if err := shell.input.Close(); err != nil {
		t.Fatal(err)
	}
	err := shell.command.Wait()
	said := shell.said.String()
	if err != nil {
		t.Errorf("%v: %s", err, said)
	}
	return Finished{Errors: said}
}

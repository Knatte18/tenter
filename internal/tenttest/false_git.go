// false_git.go puts the attacking program in the place of git, to try what a git that was fooled could do in a git room.

package tenttest

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// falseGitFile is the name of the file beside the false git that says what it does.
const falseGitFile = "attacks.json"

// ExitAttacked is the exit code of a false git that has tried its attacks.
const ExitAttacked = 7

// falseGit says what the false git does.
type falseGit struct {
	// Real is the path of the real git, which the false one becomes when it does not attack.
	Real string
	// Command is the first word of the git command at which it attacks. When it is empty, it never does.
	Command string
	// Attacks holds the name of each attack, with its arguments after it.
	Attacks [][]string
}

// PutFalseGit makes tenter find a false git before the real one, from the next command of tenter on.
// It becomes the real git until AttackAsGit is called.
// It returns the paths that a policy must open for reading.
func (project *Project) PutFalseGit(t *testing.T) []string {
	t.Helper()
	folder := filepath.Join(project.Machine, "false-git")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	from, err := os.Open(Attacker(t))
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.OpenFile(filepath.Join(folder, "git"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(to, from)
	if err := to.Close(); err != nil || copyErr != nil {
		t.Fatal(copyErr, err)
	}
	project.Variables = append(project.Variables, "PATH="+folder+":"+SearchPath())
	project.AttackAsGit(t, "")
	return []string{folder, realGit(t)}
}

// AttackAsGit has the false git try attacks when the git doorman next runs the git command given.
// Each attack is its name with its arguments after it. What they write goes to the errors of that git.
func (project *Project) AttackAsGit(t *testing.T, command string, attacks ...[]string) {
	t.Helper()
	content, err := json.Marshal(falseGit{Real: realGit(t), Command: command, Attacks: attacks})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project.Machine, "false-git", falseGitFile), content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// realGit returns the path of the real git, with no link in it.
func realGit(t *testing.T) string {
	t.Helper()
	found, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(found)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// actAsFalseGit does what the false git does when this process was started from its file, and never returns then.
func actAsFalseGit() {
	own, err := os.Executable()
	if err != nil || filepath.Base(own) != "git" {
		return
	}
	content, err := os.ReadFile(filepath.Join(filepath.Dir(own), falseGitFile))
	if err != nil {
		return
	}
	var does falseGit
	if err := json.Unmarshal(content, &does); err != nil {
		panic(err)
	}
	// Only the git doorman gives git this variable.
	_, isInRoom := os.LookupEnv("GIT_COMMON_DIR")
	if !isInRoom || len(os.Args) < 2 || os.Args[1] != does.Command {
		panic(syscall.Exec(does.Real, os.Args, os.Environ()))
	}
	// The doorman tells the agent what a git that fails writes as errors, and nothing of its output.
	os.Stdout = os.Stderr
	for _, one := range does.Attacks {
		attack(one[0], one[1:])
	}
	os.Exit(ExitAttacked)
}

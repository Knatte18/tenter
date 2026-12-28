// git.go runs the real git for tests that need repositories.

package tenttest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Git runs git in folder, without the settings of the user or the machine.
func Git(t *testing.T, folder string, arguments ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-c", "protocol.file.allow=always"}, arguments...)...)
	command.Dir = folder
	command.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=me", "GIT_AUTHOR_EMAIL=me@example.com",
		"GIT_COMMITTER_NAME=me", "GIT_COMMITTER_EMAIL=me@example.com",
	}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %q: %v\n%s", arguments, err, output)
	}
}

// MakeRepository makes a repository in the folder name of the project, with one commit of the file kept.
// It returns the full path of that folder.
func (project *Project) MakeRepository(t *testing.T, name string) string {
	t.Helper()
	project.Write(t, name+"/kept", "before\n")
	folder := filepath.Join(project.Folder, name)
	Git(t, folder, "init", "--quiet", "--initial-branch", "main")
	Git(t, folder, "add", "kept")
	Git(t, folder, "commit", "--quiet", "--message", "before")
	return folder
}

// GitOutside returns what git writes outside the tents when it is started in folder, without the user's settings.
func GitOutside(t *testing.T, folder string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = folder
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	got := Run(t, command)
	if got.Code != 0 {
		t.Fatalf("git %q in %s ended with %d: %s", arguments, folder, got.Code, got.Errors)
	}
	return got.Output
}

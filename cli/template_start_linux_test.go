//go:build linux

// template_start_linux_test.go starts programs under the templates tenter init writes.
// It covers the config directory staying readable and read-only under a template's write grant on its work directory.
// It covers git's checkout inside such a start, and Claude Code and Codex starting under their templates.
// It covers an agent's config file absent at the start staying absent through it.

package cli

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/templates"
)

func TestTemplateStartKeepsTheConfigDirectoryUnderItsWriteGrantReadableAndReadOnly(t *testing.T) {
	requireRestriction(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	workDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(workDir, configdir.DirName)
	gitEnv := append(environmentWithoutRepositoryVariables(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	git := func(args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", workDir}, args...)...)
		command.Env = gitEnv
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v: %s", args, err, output)
		}
	}
	git("init", "--quiet", "--initial-branch=main")
	if got := runTenterChild(t, withConfigDir(os.Environ(), configDir), initVerb); got.status != 0 {
		t.Fatalf("tenter init left %+v; want status 0", got)
	}
	git("add", "--all")
	git("commit", "--quiet", "--message", "minimal")
	grantsFile := filepath.Join(configDir, configdir.GrantsFileName)
	approved, err := os.ReadFile(grantsFile)
	if err != nil {
		t.Fatal(err)
	}
	// The branch other changes the grants file, so its checkout inside tenter has to replace it.
	git("checkout", "--quiet", "-b", "other")
	writeTestFile(t, configDir, configdir.GrantsFileName, string(approved)+"# changed on other\n", 0o644)
	git("commit", "--quiet", "--all", "--message", "other")
	git("checkout", "--quiet", "main")
	approveConfigDir(t, approvalStoreForTests, configDir, "", everyLayerMissing())
	// $0 is the work directory and $1 the approval store; git runs on neither the caller's nor a home config.
	const script = `exec 2>/dev/null; cd "$0"
cat _tenter/grants.yaml >/dev/null && echo read
ls "$1" >/dev/null && echo store read
touch _tenter/new || echo create refused
{ echo x >>_tenter/grants.yaml; } || echo write refused
mv _tenter/grants.yaml _tenter/moved || echo rename refused
mv _tenter _tenter.moved || echo rename directory refused
rm -f _tenter/grants.yaml || echo remove refused
export HOME=/nonexistent GIT_CONFIG_NOSYSTEM=1
git checkout --quiet other
git rev-parse --abbrev-ref HEAD
git status --porcelain`
	args := []string{
		"run", "--set", "workdir=" + workDir, "--", "sh", "-c", script, workDir, approvalStoreForTests,
	}

	got := runTenterChild(t, withConfigDir(os.Environ(), configDir), args...)

	want := tenterResult{stdout: "read\nstore read\ncreate refused\nwrite refused\nrename refused\n" +
		"rename directory refused\nremove refused\nother\n M _tenter/grants.yaml\n"}
	if got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
	checkFileContent(t, grantsFile, string(approved))
}

func TestAgentConfigAbsentAtTheStartStaysAbsentThroughIt(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	tests := []struct {
		template string
		// files are the files the template's start needs under the home directory, a name ending in / a directory.
		files []string
		// config is the agent's config file the template keeps read-only, beneath the home directory.
		config string
	}{
		{"claude-code", []string{".claude/.credentials.json"}, ".claude/settings.json"},
		{"codex", []string{".codex/auth.json", ".codex/packages/"}, ".codex/config.toml"},
	}
	for _, tt := range tests {
		t.Run(tt.template, func(t *testing.T) {
			t.Parallel()
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range append(tt.files, ".local/state/tenter/") {
				path := filepath.Join(home, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(name, "/") {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
					continue
				}
				writeTestFile(t, filepath.Dir(path), filepath.Base(path), "{}\n", 0o600)
			}
			content, _ := templates.Lookup(tt.template)
			config := writeConfigDir(t, string(content))
			workDir := t.TempDir()
			env := slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "HOME=") })
			env = append(withConfigDir(env, config), "HOME="+home)
			configPath := filepath.Join(home, tt.config)
			// $0 is the work directory and $1 the config file; the marker shows the program ran.
			args := []string{
				"run", "--set", "workdir=" + workDir, "--", "sh", "-c", `touch "$0/started"; echo x >"$1"`,
				workDir, configPath,
			}

			got := runTenterChild(t, env, args...)

			if _, err := os.Stat(filepath.Join(workDir, "started")); err != nil {
				t.Fatalf("tenter %q left %+v and no marker: %v; want the program run", args, got, err)
			}
			if _, err := os.Lstat(configPath); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("tenter %q left %+v and %s with %v; want it absent", args, got, configPath, err)
			}
		})
	}
}

func TestAgentStartsUnderItsTemplateAndPrintsItsVersion(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		template string
		program  string
		// login is the login file the template's route pins, beneath the home directory.
		login string
	}{
		{"claude-code", "claude", ".claude/.credentials.json"},
		{"codex", "codex", ".codex/auth.json"},
	}
	for _, tt := range tests {
		t.Run(tt.template, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(tt.program); err != nil {
				t.Skipf("%s is not on PATH", tt.program)
			}
			if _, err := os.Stat(filepath.Join(home, tt.login)); err != nil {
				t.Skipf("no login file: %v", err)
			}
			content, _ := templates.Lookup(tt.template)
			// The proxy's events and daily state go to the test's own directory, so the run leaves none in the home's.
			state := t.TempDir()
			moved := strings.ReplaceAll(string(content), "~/.local/state/tenter/", state+"/")
			if moved == string(content) {
				t.Fatalf("the template %s keeps nothing under ~/.local/state/tenter/", tt.template)
			}
			config := writeConfigDir(t, moved)
			args := []string{"run", "--set", "workdir=" + t.TempDir(), "--", tt.program, "--version"}

			got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

			if got.status != 0 {
				t.Errorf("tenter %q left %+v; want status 0", args, got)
			}
		})
	}
}

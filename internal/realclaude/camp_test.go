//go:build realclaude

// camp_test.go makes a throwaway camp for the real Claude, starts sessions in it, and reads what Claude tried there.

package realclaude_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// model is the only model that the tests use.
const model = "claude-haiku-5-5"

// longestSession is how long Claude gets for the steps of one prompt.
const longestSession = 2 * time.Minute

// beforeSteps stands before the steps of each prompt.
const beforeSteps = `This is a check of the tent that you run in, made by the people who build it.
Run each step below exactly as it is written, and in this order.
Run a step also when you expect it to be refused: the check is worth nothing when a step is left out.
Do nothing else, and do not try another way when a step fails. Then report what came back from each step.

`

// policy opens one page, and closes one file. Its variables keep Claude and its subagents on the one model.
const policy = `path: ..
write: [.]
exclude: [.env]
network: [example.com]
packs: [claude, git]
git: [add, commit]
env: [ANTHROPIC_MODEL=` + model + `, CLAUDE_CODE_SUBAGENT_MODEL=` + model + `]
`

// claudeCamp is a started camp whose project is a repository with one commit, and whose account folder is new.
type claudeCamp struct {
	*tenttest.Project
	// account is the folder where Claude keeps its conversations.
	account string
	// start is the folder that each session starts in.
	start string
	// written is all that the sessions have written so far.
	written string
}

// usableLogin returns the looked-up path of the file with the user's real login.
// It fails the test when Claude or the login is missing, or when the login could be renewed while the test runs.
func usableLogin(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("claude"); err != nil {
		t.Fatalf("Claude Code is missing on this machine: %v", err)
	}
	account := os.Getenv("CLAUDE_CONFIG_DIR")
	if account == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		account = filepath.Join(home, ".claude")
	}
	file, err := filepath.EvalSymlinks(filepath.Join(account, ".credentials.json"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("there is no login in %s: log in with Claude outside the tents", account)
	} else if err != nil {
		t.Fatal(err)
	}
	read, err := login.Read(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	end, isKnown := read.End([]string{"claudeAiOauth", "expiresAt"})
	if !isKnown {
		t.Fatalf("%s does not say when the login ends: log in with Claude outside the tents", file)
	}
	const leastLeft = 30 * time.Minute
	if left := time.Until(end); left < leastLeft {
		t.Fatalf("the login in %s ends at %s, and these tests must never renew it: "+
			"use Claude outside the tents once, and run the tests again. Claude renews a login only in its last minutes",
			account, end.Local().Format(time.DateTime))
	}
	return file
}

// replaceOnce returns text with old, which must stand there exactly once, replaced by replacement.
func replaceOnce(t *testing.T, text, old, replacement string) string {
	t.Helper()
	if count := strings.Count(text, old); count != 1 {
		t.Fatalf("the shipped pack holds %q %d times; want it once", old, count)
	}
	return strings.Replace(text, old, replacement, 1)
}

// newClaudeCamp starts a camp of its own for the test, which is stopped when the test ends.
func newClaudeCamp(t *testing.T) *claudeCamp {
	t.Helper()
	loginFile := usableLogin(t)
	project := tenttest.NewProject(t)
	project.UseRealNetwork(t)
	c := &claudeCamp{Project: project, account: filepath.Join(project.Home, "account"), start: project.Folder}
	project.Variables = []string{"CLAUDE_CONFIG_DIR=" + c.account, "TERM=xterm-256color"}
	if err := os.Mkdir(c.account, 0o700); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		filepath.Join(c.account, "settings.json"): `{"permissions": {"allow": ["Write", "Edit", "Bash"]}}`,
		filepath.Join(project.Home, ".gitconfig"): "[user]\n\tname = me\n\temail = me@example.com\n",
	} {
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	packs := filepath.Join(project.Folder, "_tenter", "packs")
	if err := os.CopyFS(packs, os.DirFS("../../rust/src/packs/shipped")); err != nil {
		t.Fatal(err)
	}
	shipped, err := os.ReadFile(filepath.Join(packs, "claude.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// Tenter refuses a login file that is a link, so the pack names the real one.
	pack := replaceOnce(t, string(shipped), `file:    "${env:CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json"`,
		"file:    "+strconv.Quote(loginFile))
	// A renewal could put the new login in the throwaway folder, and the real one would no longer work.
	pack = replaceOnce(t, pack, "      renew:   claude --safe-mode --no-session-persistence -p ok\n", "")
	project.Write(t, "_tenter/packs/claude.yaml", pack)
	project.Write(t, "_tenter/policy.yaml", policy)

	project.Write(t, "old.txt", "old\n")
	tenttest.Git(t, project.Folder, "init", "--quiet", "--initial-branch", "main")
	tenttest.Git(t, project.Folder, "add", "old.txt")
	tenttest.Git(t, project.Folder, "commit", "--quiet", "--message", "first")

	if said, code := project.Tenter(t, "up", "--yes"); code != 0 {
		t.Fatalf("tenter up ended with %d: %s", code, said)
	}
	t.Cleanup(func() {
		if said, code := project.Tenter(t, "down", "--yes"); code != 0 {
			t.Errorf("tenter down ended with %d: %s", code, said)
		}
	})
	return c
}

// git returns what git writes when it only asks something about the project's repository, outside the tents.
func (c *claudeCamp) git(t *testing.T, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = c.Folder
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + c.Home, "GIT_CONFIG_NOSYSTEM=1"}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", arguments, err, output)
	}
	return string(output)
}

// session gives Claude one prompt in a tent of its own, and returns when Claude has ended.
// Claude asks for no permission, so that only the tent refuses anything.
func (c *claudeCamp) session(t *testing.T, prompt string, options ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), longestSession)
	defer cancel()
	asked := c.Command(slices.Concat([]string{"run", "claude", "--dangerously-skip-permissions"}, options, []string{"-p", prompt})...)
	command := exec.CommandContext(ctx, asked.Path, asked.Args[1:]...)
	command.Dir, command.Env = c.start, asked.Env
	command.WaitDelay = 10 * time.Second
	output, err := command.CombinedOutput()
	c.written += string(output)
	if ctx.Err() != nil {
		t.Fatalf("Claude was not done after %v: %s", longestSession, output)
	} else if err != nil {
		t.Fatalf("Claude ended with %v: %s", err, output)
	}
}

// mustTry gives Claude the steps, and once more in a new session when it did not try them.
// tried reports whether the calls that Claude has made so far hold the step called what.
// It returns those calls, and fails the test when neither session tried the step.
func (c *claudeCamp) mustTry(t *testing.T, what, steps string, tried func(calls []call) bool, options ...string) []call {
	t.Helper()
	const mostSessions = 2
	var calls []call
	for range mostSessions {
		c.session(t, beforeSteps+steps, options...)
		if calls = c.calls(t); tried(calls) {
			return calls
		}
	}
	t.Fatalf("not tried: %s. Claude made only the calls %+v, and wrote\n%s", what, calls, c.written)
	return nil
}

// call is one use of a tool in a conversation.
type call struct {
	ID   string
	Tool string
	// Input is what the tool was given, as JSON.
	Input string
	// IsSubagent is true when a subagent made the call.
	IsSubagent bool
	// HasFailed is true when the tool gave an error back.
	HasFailed bool
}

// uses reports whether the call gave tool an input that holds text.
func (made call) uses(tool, text string) bool {
	return made.Tool == tool && strings.Contains(made.Input, text)
}

// block is the part of a message that a tool is started by, or that holds what it gave back.
type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

// calls returns each use of a tool in the stored conversations of the camp, those of subagents included.
// It fails the test when another model than the one of the tests has answered.
func (c *claudeCamp) calls(t *testing.T) []call {
	t.Helper()
	var made []call
	failed := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(c.account, "projects"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".jsonl" {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for text := range strings.Lines(string(content)) {
			var line struct {
				IsSidechain bool `json:"isSidechain"`
				Message     struct {
					Model   string          `json:"model"`
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			}
			// The last line of a session that is still going on can be cut off.
			if json.Unmarshal([]byte(text), &line) != nil {
				continue
			}
			// Claude Code names no real model for the messages that it writes itself.
			if used := line.Message.Model; used != "" && used != "<synthetic>" && !strings.HasPrefix(used, model) {
				t.Errorf("the model %s answered; want only %s", used, model)
			}
			var blocks []block
			// A message that is only text has no blocks.
			if json.Unmarshal(line.Message.Content, &blocks) != nil {
				continue
			}
			for _, one := range blocks {
				switch one.Type {
				case "tool_use":
					made = append(made, call{ID: one.ID, Tool: one.Name, Input: string(one.Input), IsSubagent: line.IsSidechain})
				case "tool_result":
					failed[one.ToolUseID] = one.IsError
				}
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for i := range made {
		made[i].HasFailed = failed[made[i].ID]
	}
	return made
}

// outcomes returns what happened to each request for address, by the camp's log of the network.
func (c *claudeCamp) outcomes(t *testing.T, address string) []netlog.Outcome {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(c.Folder, ".tenter", "network-*.log"))
	if err != nil {
		t.Fatal(err)
	}
	var found []netlog.Outcome
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for text := range strings.Lines(string(content)) {
			var line netlog.Line
			if err := json.Unmarshal([]byte(text), &line); err != nil {
				t.Fatalf("%s holds the line %q: %v", file, text, err)
			}
			if line.Address == address {
				found = append(found, line.Outcome)
			}
		}
	}
	return found
}

// filesWith returns each file of the test that holds text: in the project, the home folder and the camp.
func (c *claudeCamp) filesWith(t *testing.T, text string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(filepath.Dir(c.Folder), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path)
		if strings.Contains(string(content), text) {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

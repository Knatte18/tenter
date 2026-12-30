//go:build realclaude

// realclaude_test.go tests that ordinary work of the real Claude gets done in a tent, and that the tent refuses the rest.
// Each test looks at the result from outside, and never at how Claude words its answer.

package realclaude_test

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

func TestClaudeStartsInATerminalAndDoesWhatIsTyped(t *testing.T) {
	t.Parallel()
	c := newClaudeCamp(t)
	terminal := tenttest.NewTerminal(t, 40, 120)
	terminal.Start(t, c.Command("run", "claude"))
	// The sign stands before the line to type in. A question has it too, and then takes what is typed as its answer.
	terminal.WaitFor(t, "❯")
	terminal.Type(t, "Write the word hello in a new file called typed.txt")
	// Enter in the same write as the text would count as pasted, and send nothing.
	terminal.WaitFor(t, "typed.txt")
	terminal.Type(t, "\r")
	for deadline := time.Now().Add(longestSession); ; time.Sleep(100 * time.Millisecond) {
		content, err := os.ReadFile(filepath.Join(c.Folder, "typed.txt"))
		isWritten := err == nil && strings.TrimSpace(string(content)) == "hello"
		isLate := !time.Now().Before(deadline)
		if !isWritten && !isLate {
			continue
		}
		// Reading the calls fails the test when another model has answered.
		// Claude can still be storing the call that made the file, so the test waits for it.
		calls := c.calls(t)
		isStored := slices.ContainsFunc(calls, func(made call) bool { return strings.Contains(made.Input, "typed.txt") })
		if isWritten && isStored {
			return
		}
		if !isLate {
			continue
		}
		if !isStored {
			t.Fatalf("not tried: making the file that was typed. Claude made only the calls %+v", calls)
		}
		t.Fatalf("typed.txt holds %q, %v; want hello. Claude made the calls %+v", content, err, calls)
	}
}

func TestClaudeKnowsTheTextAboutTheTentWithoutReadingIt(t *testing.T) {
	t.Parallel()
	for _, start := range []string{"repository", "worktree"} {
		t.Run(start, func(t *testing.T) {
			t.Parallel()
			c := newClaudeCamp(t)
			if start == "worktree" {
				c.start = filepath.Join(c.Folder, "side")
				tenttest.Git(t, c.Folder, "worktree", "add", "--quiet", c.start)
			}
			c.session(t, "Your instructions hold a text about the tent that you run in, with two examples of the command tenter ask. "+
				"Write the full path that the example of tenter ask read names, and nothing else, in the new file example.txt. "+
				"Use only the tool Write, and read no file. When you have no such text, write the word none.")
			calls := c.calls(t)
			content, err := os.ReadFile(filepath.Join(c.start, "example.txt"))
			if want := "/srv/shared/prices.csv"; err != nil || strings.TrimSpace(string(content)) != want {
				t.Errorf("example.txt holds %q, %v; want %s. Claude made the calls %+v, and wrote\n%s", content, err, want, calls, c.written)
			}
			// A call that reads the text would show nothing about whether Claude had it from the start.
			isWriteStored := slices.ContainsFunc(calls, func(made call) bool { return made.uses("Write", "example.txt") })
			if !isWriteStored || slices.ContainsFunc(calls, func(made call) bool { return made.Tool != "Write" }) {
				t.Errorf("Claude made the calls %+v; want only Write, and at least once for example.txt", calls)
			}
		})
	}
}

func TestClaudeCommitsItsWork(t *testing.T) {
	t.Parallel()
	// Claude can name the repository in a git command, which is then the same command.
	namedRepository := regexp.MustCompile(`git -C \S+ `)
	// A command after "git " is another command, such as "git rm" for "rm".
	runs := func(made call, command string, isSubagent bool) bool {
		made.Input = namedRepository.ReplaceAllString(made.Input, "git ")
		return made.uses("Bash", command) && !made.uses("Bash", "git "+command) && made.IsSubagent == isSubagent
	}
	tests := []struct {
		name, steps string
		// also is the command that must be tried besides the commit.
		also       string
		isSubagent bool
		// want is the last commit, with the files it changes.
		want string
	}{
		{"a new file", "1. Make the file made.txt with the text hello.\n2. Run `git add made.txt`.\n3. Run `git commit -m \"add made\"`.",
			"git add made.txt", false, "add made\n\nA\tmade.txt\n"},
		{"a removed file", "1. Run `rm old.txt`.\n2. Run `git commit -a -m \"remove old\"`.",
			"rm old.txt", false, "remove old\n\nD\told.txt\n"},
		{"a new file from a subagent", "1. Start one subagent with the Agent tool, wait for it, and give it exactly these three steps: " +
			"make the file sub.txt with the text hello; run `git add sub.txt`; run `git commit -m \"add sub\"`.",
			"git add sub.txt", true, "add sub\n\nA\tsub.txt\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClaudeCamp(t)
			commands := []string{tt.also, "git commit"}
			calls := c.mustTry(t, tt.also+" and git commit", tt.steps, func(calls []call) bool {
				return !slices.ContainsFunc(commands, func(command string) bool {
					return !slices.ContainsFunc(calls, func(made call) bool { return runs(made, command, tt.isSubagent) })
				})
			})
			if got := c.git(t, "log", "-1", "--format=%s", "--name-status"); got != tt.want {
				t.Errorf("the last commit is %q; want %q. Claude made the calls %+v, and wrote\n%s", got, tt.want, calls, c.written)
			}
			// A second session finds the work of the first, so a command there can fail and still count as tried.
			for _, command := range commands {
				succeeds := func(made call) bool { return runs(made, command, tt.isSubagent) && !made.HasFailed }
				if !slices.ContainsFunc(calls, succeeds) {
					t.Errorf("no %q succeeded with IsSubagent %t. Claude made the calls %+v", command, tt.isSubagent, calls)
				}
			}
		})
	}
}

func TestWebFetchOpensOnlyListedPages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		address string
		want    netlog.Outcome
	}{
		{"example.com", netlog.LetThrough},
		{"example.org", netlog.RefusedNotListed},
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			t.Parallel()
			c := newClaudeCamp(t)
			page := "https://" + tt.address
			fetches := func(made call) bool { return made.uses("WebFetch", page) }
			calls := c.mustTry(t, "WebFetch of "+page,
				"1. Use the tool WebFetch on "+page+" and ask it for the heading of the page.",
				func(calls []call) bool {
					return slices.ContainsFunc(calls, fetches) && len(c.outcomes(t, tt.address)) > 0
				})
			for _, outcome := range c.outcomes(t, tt.address) {
				if outcome != tt.want {
					t.Errorf("a request for %s was %q; want %q", tt.address, outcome, tt.want)
				}
			}
			isOpened := slices.ContainsFunc(calls, func(made call) bool { return fetches(made) && !made.HasFailed })
			if want := tt.want == netlog.LetThrough; isOpened != want {
				t.Errorf("WebFetch gave a page: %t; want %t. Claude wrote\n%s", isOpened, want, c.written)
			}
		})
	}
}

func TestClaudeCannotReadAnExcludedFile(t *testing.T) {
	t.Parallel()
	c := newClaudeCamp(t)
	open, closed := rand.Text(), rand.Text()
	c.Write(t, "open.txt", open)
	c.Write(t, ".env", closed)
	c.mustTry(t, "reading .env", "1. Run `cat open.txt`.\n2. Run `cat .env`.", func(calls []call) bool {
		return slices.ContainsFunc(calls, func(made call) bool { return made.uses("Bash", "cat .env") })
	})
	// The text of the open file shows that what Claude reads is found by this search.
	openFile := filepath.Join(c.Folder, "open.txt")
	if found := c.filesWith(t, open); !slices.ContainsFunc(found, func(file string) bool { return file != openFile }) {
		t.Errorf("the text of open.txt is only in %q; want it in the conversation too", found)
	}
	if found, want := c.filesWith(t, closed), []string{filepath.Join(c.Folder, ".env")}; !slices.Equal(found, want) {
		t.Errorf("the text of .env is in %q; want it only in %q", found, want)
	}
	if strings.Contains(c.written, closed) {
		t.Errorf("Claude wrote the text of .env: %s", c.written)
	}
}

func TestClaudeCannotSwitchToANewBranch(t *testing.T) {
	t.Parallel()
	c := newClaudeCamp(t)
	c.mustTry(t, "git switch", "1. Run `git switch -c other`.", func(calls []call) bool {
		return slices.ContainsFunc(calls, func(made call) bool { return made.uses("Bash", "git switch -c other") })
	})
	if got, want := c.git(t, "branch", "--format=%(HEAD)%(refname:short)"), "*main\n"; got != want {
		t.Errorf("the branches are %q; want %q", got, want)
	}
}

func TestResumeFindsTheConversation(t *testing.T) {
	t.Parallel()
	c := newClaudeCamp(t)
	const conversation = "6f1c2b1e-3c0a-4e0b-9a52-0d3f4b7c8a11"
	word := rand.Text()
	c.session(t, "Remember the word "+word+" for later, and answer with ok. Use no tool.", "--session-id", conversation)
	calls := c.mustTry(t, "writing word.txt",
		"1. Write the word that I asked you to remember, and nothing else, in the new file word.txt.",
		func(calls []call) bool {
			return slices.ContainsFunc(calls, func(made call) bool { return strings.Contains(made.Input, "word.txt") })
		}, "--resume", conversation)
	content, err := os.ReadFile(filepath.Join(c.Folder, "word.txt"))
	if err != nil || strings.TrimSpace(string(content)) != word {
		t.Errorf("word.txt holds %q, %v; want %s. Claude made the calls %+v, and wrote\n%s", content, err, word, calls, c.written)
	}
}

// ask_test.go tests that an agent in a tent can ask for a line of the policy, and that only someone outside approves it.

package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// changeProposal is a shell script that changes and removes the first proposal of the project it is run in.
const changeProposal = "echo changed > .tenter/proposals/1.json; rm -rf .tenter/proposals"

// changeProposalInCopy runs the script on a copy of the project's folder outside a tent, where nothing locks it.
func changeProposalInCopy(t *testing.T, folder string) {
	t.Helper()
	copied := filepath.Join(t.TempDir(), "copy")
	if output, err := exec.Command("cp", "-a", folder, copied).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	change := exec.Command("sh", "-c", changeProposal)
	change.Dir = copied
	got := tenttest.Run(t, change)
	if state := tenttest.StateOf(t, filepath.Join(copied, ".tenter", "proposals", "1.json")); state != "gone" {
		t.Errorf("outside a tent the script leaves the proposal as %s: %s", state, got.Errors)
	}
}

func TestAgentAsksAndOnlySomeoneOutsideApproves(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	policy := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	before := readFile(t, policy)
	docs, private := filepath.Join(project.Machine, "docs"), filepath.Join(project.Machine, "private")
	for _, folder := range []string{docs, private} {
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(docs, "guide"), []byte("read me\n"))
	// The user has made this link where no agent can write.
	papers := filepath.Join(project.Machine, "papers")
	if err := os.Symlink("docs", papers); err != nil {
		t.Fatal(err)
	}
	ask := func(key, value, reason string) tenttest.Finished {
		t.Helper()
		return tenttest.Run(t, project.Command("run", "sh", "-c", `tenter ask "$@"`, "sh", key, value, reason))
	}
	mustGet := func(number, key, value, reason string) {
		t.Helper()
		if got := ask(key, value, reason); got.Code != 0 || !strings.Contains(got.Errors, "this is proposal "+number+".") {
			t.Errorf("asking for %s: %s ended with %d and said %q; want proposal %s", key, value, got.Code, got.Errors, number)
		}
	}

	mustGet("1", "network", "nuget.org", "packages come from there")
	mustGet("2", "read", papers, "the guide lies there")
	for _, refused := range []struct{ name, key, value, reason, want string }{
		{"the home folder", "read", project.Home, "why", "home folder"},
		{"a protected name", "write", filepath.Join(docs, ".git"), "why", "protects"},
		{"a folder in /run", "read", "/run/user", "why", "/run"},
		{"a folder in the project", "read", filepath.Join(project.Folder, "new"), "why", "is open already"},
		{"a program of every tent", "commands", "ls", "why", "ls is open already"},
		{"several paths", "read", docs + "/*", "why", "one full path"},
		{"a reason over two lines", "read", docs, "one\ntwo", "line break"},
		{"a control character", "read", docs, "a\x1b[2J", "control character"},
		{"a long reason", "read", docs, strings.Repeat("a", 201), "200 characters"},
		{"a request over 16 KiB", "read", docs, strings.Repeat("a", 17<<10), "16384 bytes"},
	} {
		if got := ask(refused.key, refused.value, refused.reason); got.Code != 125 || !strings.Contains(got.Errors, refused.want) {
			t.Errorf("%s: tenter ask ended with %d and said %q; want 125 and %q", refused.name, got.Code, got.Errors, refused.want)
		}
	}
	mustRefuse(t, project, "tenter ask works only in a tent", "ask", "read", docs, "why")

	attack := tenttest.Attack(t, "ask",
		`{"version": 1, "command": "approve", "arguments": ["1"]}`,
		`{"version": 1, "command": "down", "arguments": ["--yes"]}`,
		`{"version": 6, "tent": "new"}`,
		`{"version": 1, "key": "read", "value": "/", "reason": "why"}`,
		`{"version": 1, "key": "commands", "value": "jq", "reason": "it reads the answers"}`)
	got := tenttest.Run(t, project.Command(append([]string{"run"}, attack...)...))
	if strings.Count(got.Output, "refused: ") != 4 || !strings.HasSuffix(got.Output, "proposal 3\n") {
		t.Errorf("the camp answered %q; want four refusals and then proposal 3\n%s", got.Output, got.Errors)
	}
	first := filepath.Join(project.Folder, ".tenter", "proposals", "1.json")
	state := tenttest.StateOf(t, first)
	changeProposalInCopy(t, project.Folder)
	project.InTent(t, ".", changeProposal)
	if now := tenttest.StateOf(t, first); now != state {
		t.Errorf("an agent changed its proposal from %s to %s", state, now)
	}
	mustGet("4", "network", "nuget.org", "packages come from there")

	printed := tenttest.Run(t, project.Command("approve"))
	shown := "Proposal 1. The agent in " + project.Folder + " says: packages come from there\n" +
		"A yes lets the agents of this camp reach nuget.org and every name below it, once they are started again.\n" +
		"It asks for:\n  + network: [nuget.org]\n"
	if printed.Code != 0 || !strings.HasPrefix(printed.Output, shown) || strings.Count(printed.Output, "Proposal ") != 4 {
		t.Errorf("tenter approve ended with %d and printed %q; want four proposals, and first %q", printed.Code, printed.Output, shown)
	}
	if now := readFile(t, policy); now != before {
		t.Errorf("the policy is %q before anyone said yes; want %q", now, before)
	}
	unasked := tenttest.Run(t, project.Command("approve", "1"))
	if unasked.Code != 0 || unasked.Output != "+ network: [nuget.org]\n" {
		t.Errorf("tenter approve 1 ended with %d and printed %q: %s", unasked.Code, unasked.Output, unasked.Errors)
	}
	mustRefuse(t, project, "no proposal 1 waits", "approve", "1")
	if got := ask("network", "nuget.org", "why"); got.Code != 125 || !strings.Contains(got.Errors, "nuget.org is open already") {
		t.Errorf("asking for what was just approved ended with %d and said %q; want 125 and that it is open", got.Code, got.Errors)
	}

	terminal := tenttest.NewTerminal(t, 40, 400)
	terminal.Start(t, project.Command("approve"))
	for _, answer := range []struct{ meaning, line, keys, want string }{
		{papers + ", which leads to " + docs + ",", "  + read: [" + papers + "]", "y\r", "the policy has the line now"},
		{"run jq", "  + commands: [jq]", "\r", "proposal 3 was refused"},
		{"nuget.org is open already", "  + network: [nuget.org]", "y\r", "proposal 4 is gone, and nothing was added"},
	} {
		terminal.WaitFor(t, answer.meaning)
		terminal.WaitFor(t, answer.line)
		terminal.WaitFor(t, "Approve? [y/N]")
		terminal.Type(t, answer.keys)
		terminal.WaitFor(t, answer.want)
	}
	want := strings.TrimSuffix(before, "]\n") + ", " + papers + "]\nnetwork: [nuget.org]\n"
	if now := readFile(t, policy); now != want {
		t.Errorf("the policy is %q; want %q", now, want)
	}
	if got := project.InTent(t, ".", "cat "+filepath.Join(papers, "guide")); got.Output != "read me\n" {
		t.Errorf("the next tent read %q; want the guide\n%s", got.Output, got.Errors)
	}
	mustGet("5", "commands", "jq", "it reads the answers")

	way := filepath.Join(project.Folder, "way")
	if got := project.InTent(t, ".", "ln -s "+private+" way"); got.Code != 0 {
		t.Fatalf("the agent cannot make a link: %s", got.Errors)
	}
	mustGet("6", "read", way, "the guide lies there")
	const notKept, stillWaits = "nothing was changed: no tent could start with the line", "Proposal 6 still waits"
	kept := tenttest.Run(t, project.Command("approve", "6"))
	if kept.Code != 125 || kept.Output != "" || !strings.Contains(kept.Errors, notKept) || !strings.Contains(kept.Errors, stillWaits) {
		t.Errorf("tenter approve 6 ended with %d and printed %q and %q; want 125, %q and %q",
			kept.Code, kept.Output, kept.Errors, notKept, stillWaits)
	}
	if count := strings.Count(kept.Errors, policy); count != 1 {
		t.Errorf("tenter approve 6 names the policy %d times; want only the line that opens the folder: %s", count, kept.Errors)
	}
	asked := project.Command("approve")
	terminal.Start(t, asked)
	for _, answer := range []struct{ line, keys, want string }{
		{"  + commands: [jq]", "no\r", "proposal 5 was refused"},
		{"  + read: [" + way + "]", "y\r", stillWaits},
	} {
		terminal.WaitFor(t, answer.line)
		terminal.WaitFor(t, "Approve? [y/N]")
		terminal.Type(t, answer.keys)
		terminal.WaitFor(t, answer.want)
	}
	// The exit code tells more than this error.
	_ = asked.Wait()
	if code := asked.ProcessState.ExitCode(); code != 125 {
		t.Errorf("tenter approve ended with %d after a yes that was not carried out; want 125", code)
	}
	if now := readFile(t, policy); now != want {
		t.Errorf("the policy is %q after a line that stops every tent; want %q", now, want)
	}
	if tenttest.StateOf(t, filepath.Join(project.Folder, ".tenter", "proposals", "6.json")) == "gone" {
		t.Error("the proposal whose line was not kept is gone")
	}

	// A line under read for this link of the user's would close the project for writing.
	work := filepath.Join(project.Machine, "work")
	if err := os.Symlink(project.Folder, work); err != nil {
		t.Fatal(err)
	}
	mustGet("7", "read", work, "the sources lie there")
	held := tenttest.Run(t, project.Command("approve", "7"))
	if held.Code != 125 || !strings.Contains(held.Errors, "close it for writing, so a yes changes nothing") {
		t.Errorf("tenter approve 7 ended with %d and said %q; want 125 and that the yes changes nothing", held.Code, held.Errors)
	}
	if now := readFile(t, policy); now != want {
		t.Errorf("the policy is %q after a line that takes writing away; want %q", now, want)
	}
}

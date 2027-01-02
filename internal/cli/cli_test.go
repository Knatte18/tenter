// cli_test.go tests the commands as a user runs them, each as a process of its own.

package cli_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

// readFile returns the content of a file that must be there.
func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// commandsIn returns the names of the commands that overview lists, which is the help of tenter itself.
func commandsIn(overview string) []string {
	_, listed, _ := strings.Cut(overview, "\nCommands:\n")
	listed, _, _ = strings.Cut(listed, "\n\n")
	var names []string
	for line := range strings.Lines(listed) {
		names = append(names, strings.Fields(line)[0])
	}
	return names
}

// mustRefuse runs a command that must be refused, and checks that its last line is an error that begins with reason.
func mustRefuse(t *testing.T, project *tenttest.Project, reason string, arguments ...string) {
	t.Helper()
	mustEndWith(t, project, 125, reason, arguments...)
}

// mustEndWith is mustRefuse for a command that must end with the exit code want.
func mustEndWith(t *testing.T, project *tenttest.Project, want int, reason string, arguments ...string) {
	t.Helper()
	output, code := project.Tenter(t, arguments...)
	if code != want {
		t.Errorf("tenter %v ended with %d; want %d", arguments, code, want)
	}
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "tenter: error: "+reason) {
		t.Errorf("tenter %v said %q; want an error that begins with %q", arguments, output, reason)
	}
}

// sameTime is what withSameTimes puts in the place of every time.
const sameTime = "2000-01-01 00:00:00"

// printedTime matches a time as tenter prints it.
var printedTime = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`)

// withSameTimes returns what a command printed with every time replaced by one that is always the same.
func withSameTimes(printed string) string {
	return printedTime.ReplaceAllString(printed, sameTime)
}

func TestCampGoesFromInitToDown(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	packsFolder := filepath.Join(project.Folder, "_tenter", "packs")

	mustRefuse(t, project, "there is no "+filepath.Join(project.Folder, "_tenter")+": run tenter init", "up")
	if said := project.MustRun(t, "init"); !strings.Contains(said, policyFile) || !strings.Contains(said, "tenter add") ||
		!strings.Contains(said, "tenter up") {
		t.Errorf("tenter init said %q; want the policy, tenter add and tenter up named", said)
	}
	const first = "# There are more keys, such as commands for programs and network for addresses. This page explains them all:\n" +
		"# https://github.com/Knatte18/tenter/blob/main/docs/design/packs.md\n" +
		"path:    ..\n" +
		"# An agent can change the git worktree that its tent is started in, or outside git the folder it is started in:\n" +
		"write:   [\"${worktree}\"]\n# It can read the rest of the project:\nread:    [.]\nexclude: [.env]\n" +
		"# tenter add <pack> puts a pack in this list: claude, dotnet, git, go, node, python, rust\npacks:   []\n" +
		"# What an agent may change with git, which needs the pack git. tenter add git writes both. The line can also list:\n" +
		"# rm, mv, restore, reset, checkout, switch, branch, tag, revert, cherry-pick, clean, merge, push, push-main\n" +
		"# git: [add, commit]\n"
	mustHold := func(when, want string) {
		t.Helper()
		if got := readFile(t, policyFile); got != want {
			t.Errorf("after %s, the policy is %q; want %q", when, got, want)
		}
	}
	mustHold("tenter init", first)
	mustRefuse(t, project, filepath.Join(project.Folder, "_tenter")+" is already there", "init")

	project.Write(t, "_tenter/packs/own.yaml", "read: [/usr/share/dict]")
	mustRefuse(t, project, "nothing was changed: there is no pack nope, only claude, dotnet, git, go, node, own, python and rust", "add", "git", "nope")
	mustHold("a pack that is not there", first)
	said, code := project.Tenter(t, "add", "git", "own")
	for _, want := range []string{"+ packs: [git]\n+ packs: [own]\n+ git: [add, commit]\n", "read it before tenter up"} {
		if code != 0 || !strings.Contains(said, want) {
			t.Errorf("tenter add ended with %d and said %q; want 0 and %q", code, said, want)
		}
	}
	added := strings.Replace(first, "packs:   []", "packs:   [git, own]", 1) + "git: [add, commit]\n"
	mustHold("tenter add", added)

	const remark = "has no line git"
	isStarted := fmt.Sprintf("tenter: the camp of %s is started, and covers %s\n", filepath.Dir(policyFile), project.Folder)
	if said := project.MustRun(t, "up"); !strings.Contains(said, isStarted) || !strings.Contains(said, "enable-linger") ||
		strings.Contains(said, remark) {
		t.Errorf("tenter up said %q; want %q and enable-linger named, and not that the policy %s", said, isStarted, remark)
	}
	if _, err := os.Stat(filepath.Join(packsFolder, "go.yaml")); err == nil {
		t.Error("tenter up copied a pack the policy does not name")
	}
	// The camp leads to the policy from every folder that it covers.
	project.Write(t, "deep/file", "")
	again := project.Command("add", "git")
	again.Dir = filepath.Join(project.Folder, "deep")
	if got := tenttest.Run(t, again); got.Code != 0 || got.Output != "" || !strings.Contains(got.Errors, "lists the pack git already") ||
		!strings.Contains(got.Errors, "has a line git already") {
		t.Errorf("a second tenter add ended with %d, printed %q and said %q; want no line, and what was there", got.Code, got.Output, got.Errors)
	}
	mustHold("a second tenter add", added)
	for _, tt := range []struct {
		policy  string
		remarks bool
	}{
		{strings.NewReplacer("packs:   []", "packs:   [git]", "# git:", "git:").Replace(first), false},
		{"path: ..\npacks: [git]\ngit: []", false},
		{"path: ..\npacks: [dotnet, git, go, own]", true},
	} {
		project.Write(t, "_tenter/policy.yaml", tt.policy)
		if said := project.MustRun(t, "up", "_tenter"); strings.Contains(said, remark) != tt.remarks {
			t.Errorf("with the policy %q, tenter up said %q; want it to say that it %s: %v", tt.policy, said, remark, tt.remarks)
		}
	}
	for _, name := range []string{"default", "dotnet", "git", "go"} {
		if _, err := os.Stat(filepath.Join(packsFolder, name+".yaml")); err != nil {
			t.Error(err)
		}
	}

	project.Write(t, "_tenter/policy.yaml", "path: ../..")
	mustRefuse(t, project, policyFile+":1: the camp was started for "+project.Folder, "up")
	project.Write(t, "inner/_tenter/policy.yaml", "path: ..")
	innerPolicy := filepath.Join(project.Folder, "inner", "_tenter", "policy.yaml")
	mustRefuse(t, project, innerPolicy+":1: "+filepath.Join(project.Folder, "inner")+" overlaps "+project.Folder, "up", "inner")

	project.MustRun(t, "down")
	mustRefuse(t, project, "no camp covers "+project.Folder, "down")
	project.MustRun(t, "up", "inner")

	project.Write(t, "my shop/file", "")
	if said := project.MustRun(t, "init", "my shop"); !strings.HasSuffix(said, "run tenter up 'my shop'\n") {
		t.Errorf("tenter init with a folder said %q; want it to end with tenter up and that folder", said)
	}
}

func TestCampsAreStartedAndListedFromAnyFolder(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..\nread: [., "+strconv.Quote(tenttest.Attacker(t))+"]")
	// The .. after the link leads to the folder around what the link names.
	project.Write(t, "../other/_tenter/policy.yaml", "path: ../way/..")
	project.Write(t, "../other/inner/deep/file", "")
	other := filepath.Join(filepath.Dir(project.Folder), "other")
	if err := os.Symlink(filepath.Join("inner", "deep"), filepath.Join(other, "way")); err != nil {
		t.Fatal(err)
	}
	// listed returns what tenter camps prints in a folder that no camp covers, and what it says.
	listed := func(options ...string) tenttest.Finished {
		t.Helper()
		command := project.Command(append([]string{"camps"}, options...)...)
		command.Dir = project.Machine
		got := tenttest.Run(t, command)
		if got.Code != 0 {
			t.Errorf("tenter camps %q ended with %d: %s", options, got.Code, got.Errors)
		}
		return got
	}

	for _, wrong := range []string{filepath.Join(other, "inner"), "../other"} {
		project.Variables = []string{"TENTER_CONFIG_DIR=" + wrong}
		mustRefuse(t, project, "TENTER_CONFIG_DIR ", "up")
	}
	if got := listed(); got.Output != "" || got.Errors != "tenter: there is no camp\n" {
		t.Errorf("without a camp, tenter camps printed %q and said %q; want no row and a message", got.Output, got.Errors)
	}
	if got := listed("--json"); got.Output != "[]\n" || got.Errors != "tenter: there is no camp\n" {
		t.Errorf("without a camp, tenter camps --json printed %q and said %q; want an empty array and a message", got.Output, got.Errors)
	}

	project.Variables = []string{"TENTER_CONFIG_DIR=" + other}
	project.MustRun(t, "up", ".")
	tenttest.StartReady(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...))
	project.KillProgram(t)
	if said := project.MustRun(t, "up"); !strings.Contains(said, "tenter: the camp of "+other+"/_tenter is started") {
		t.Errorf("tenter up said %q; want the camp of the folder in the variable started", said)
	}
	inner := other + "/inner"
	want := fmt.Sprintf("%-*s  STATE    TENTS  STARTED              POLICY\n", len(inner), "PATH") +
		fmt.Sprintf("%s  running  0      %s  %s/_tenter\n", inner, sameTime, other) +
		fmt.Sprintf("%-*s  crashed  1      %s  %s/_tenter\n", len(inner), project.Folder, sameTime, project.Folder)
	before := listed()
	if withSameTimes(before.Output) != want || before.Errors != "" {
		t.Errorf("tenter camps printed\n%s; want\n%s\n%s", before.Output, want, before.Errors)
	}
	forProgram := listed("--json")
	utcTime := regexp.MustCompile(`"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"`)
	started, err := time.Parse(`"`+time.RFC3339+`"`, utcTime.FindString(forProgram.Output))
	if err != nil || time.Since(started).Abs() > time.Hour {
		t.Errorf("tenter camps --json gives the first camp the time %v, %v; want one just now", started, err)
	}
	const described = `  {
    "path": %q,
    "state": %q,
    "tents": %d,
    "started": "TIME",
    "policy": %q
  }`
	wantJSON := fmt.Sprintf("[\n"+described+",\n"+described+"\n]\n", inner, "running", 0, other+"/_tenter",
		project.Folder, "crashed", 1, project.Folder+"/_tenter")
	if got := utcTime.ReplaceAllString(forProgram.Output, `"TIME"`); got != wantJSON || forProgram.Errors != "" {
		t.Errorf("tenter camps --json printed\n%s; want\n%s\n%s", got, wantJSON, forProgram.Errors)
	}

	records, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "camp.json"))
	if err != nil || len(records) != 2 {
		t.Fatalf("the camps have the records %q, %v; want two", records, err)
	}
	content, err := os.ReadFile(records[0])
	if err != nil {
		t.Fatal(err)
	}
	ofOtherForm := strings.Replace(string(content), `"version":1`, `"version":99`, 1)
	if err := os.WriteFile(records[0], []byte(ofOtherForm), 0o600); err != nil {
		t.Fatal(err)
	}
	if after := listed(); after.Output != before.Output || !strings.Contains(after.Errors, "tenter: warning: ") {
		t.Errorf("with a record of another form, tenter camps printed\n%s; want\n%s and a warning, not %q",
			after.Output, before.Output, after.Errors)
	}

	if err := os.WriteFile(records[0], []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := listed("--json")
	var camps []map[string]any
	if err := json.Unmarshal([]byte(broken.Output), &camps); err != nil || len(camps) != 2 {
		t.Fatalf("with a broken record, tenter camps --json printed\n%s, %v; want two camps", broken.Output, err)
	}
	for _, key := range []string{"path", "state", "started", "policy"} {
		if value, isThere := camps[0][key]; !isThere || value != nil {
			t.Errorf("with a broken record, %s is %v; want null", key, value)
		}
	}
	if fault, _ := camps[0]["fault"].(string); fault == "" || broken.Errors != "tenter: warning: "+fault+"\n" {
		t.Errorf("with a broken record, the fault is %q; want the text of the warning %q", fault, broken.Errors)
	}
	if fault, isThere := camps[1]["fault"]; isThere {
		t.Errorf("the camp with a whole record has the fault %v; want none", fault)
	}

	whole, _ := camps[1]["policy"].(string)
	project.MustRun(t, "up", whole)
	project.Write(t, "../third/_tenter/policy.yaml", "path: ..")
	third := filepath.Join(filepath.Dir(project.Folder), "third")
	mustRefuse(t, project, third+"/_tenter/policy.yaml:1: "+third+" may overlap what another camp covers: "+records[0]+" cannot be read",
		"up", third)
}

// filesBelow returns the path, rights, size and time of change of all that lies in folder.
func filesBelow(t *testing.T, folder string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files = append(files, fmt.Sprint(path, info.Mode(), info.Size(), info.ModTime()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestShowPrintsTheListAndChangesNothing(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	project.Write(t, ".git/config", "")
	project.Write(t, "a/.env", "")
	project.MustRun(t, "up")
	project.Variables = []string{"PATH=/usr/bin"}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [., ./out]\nexclude: [.env]\npacks: [own, other, go, claude, git]\n"+
		"network: [open.example.com, {address: other.example.com, via: OTHER_URL, allow: [GET /]}]\ngit: [restore, add]\n"+
		"env: [SHADE=dark]\nmemory: 8G")
	project.Write(t, "_tenter/packs/own.yaml", "env: [SHADE=light, SIZE=7]")
	project.Write(t, "_tenter/packs/other.yaml", "env: [SHADE=none]")
	packs := filepath.Join(project.Folder, "_tenter", "packs")
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	before := filesBelow(t, filepath.Dir(project.Folder))

	tests := []struct {
		arguments []string
		want      []string
	}{
		{[]string{"show"}, []string{
			" places:\n",
			"  read and change    " + project.Folder + "  (" + policyFile + ":2)\n",
			"  " + project.Folder + "/out  (" + policyFile + ":2)\n",
			"  " + project.Home + "/go/pkg/mod  (" + project.Folder + "/_tenter/packs/go.yaml:4)\n",
			"protects:\n  " + project.Home + "/.cache/go-build\n  " + project.Home + "/go/pkg/mod\n",
			"commands of the git door:\n  add\n  restore\n",
			"  SHADE=dark  (" + policyFile + ":7, in place of " + packs + "/own.yaml:1 and " + packs + "/other.yaml:1)\n  SIZE=7\n",
			"memory:\n  at most 8G for each tent  (" + policyFile + ":8)\n",
		}},
		{[]string{"show", project.Home + "/go/pkg/mod/a"}, []string{"/go.yaml:4 decides", project.Home + "/go/pkg/mod is a cache"}},
		{[]string{"show", "a/new"}, []string{"does not exist, and is open for writing: " + policyFile + ":2 decides"}},
		{[]string{"show", "a/.env"}, []string{"is closed: " + policyFile + ":3 decides"}},
		{[]string{"show", ".git/config"}, []string{"locked against changes: tenter's own rule decides"}},
		{[]string{"show", project.Machine}, []string{"is not in the tent: no line opens it"}},
	}
	for _, tt := range tests {
		output, code := project.Tenter(t, tt.arguments...)
		if code != 0 {
			t.Errorf("tenter %v ended with %d", tt.arguments, code)
		}
		for _, want := range tt.want {
			if !strings.Contains(output, want) {
				t.Errorf("tenter %v printed\n%s; want it to hold %q", tt.arguments, output, want)
			}
		}
	}
	for _, tt := range []struct{ policy, reason string }{
		{"path: ..\ncolour: red", policyFile + ":2: unknown key colour"},
		{"path: ..\nread: [/proc]", policyFile + ":2: /proc is a place that tenter makes for every tent"},
		{"path: ..\nread: [\"${env:SHARED}/share\"]", policyFile + ":2: the variable SHARED is not set"},
	} {
		wrong := tenttest.NewCamp(t, "")
		wrong.Write(t, "_tenter/policy.yaml", tt.policy)
		// A variable comes from the environment alone, so this file must set none.
		wrong.Write(t, ".env", "SHARED=/usr\n")
		reason := strings.ReplaceAll(tt.reason, project.Folder, wrong.Folder)
		mustRefuse(t, wrong, reason, "show")
	}
	// The pack claude is not copied, so its files are read from tenter itself.
	rest, _ := project.Tenter(t, "show")
	for _, want := range []string{"claude  (not copied yet)", "  api.anthropic.com:443  through ANTHROPIC_BASE_URL  (", "    renew: claude ",
		"  other.example.com:443  through OTHER_URL  (", "open addresses:\n", "  open.example.com:443  (", " places:\n",
		"  file put in        " + project.Home + "/.claude.json"} {
		_, after, isFound := strings.Cut(rest, want)
		if !isFound {
			t.Errorf("tenter show has no %q in\n%s", want, rest)
		}
		rest = after
	}
	if after := filesBelow(t, filepath.Dir(project.Folder)); !slices.Equal(after, before) {
		t.Errorf("tenter show left\n%q; want\n%q", after, before)
	}

	// The folder lies outside what the policy opens, since a tent does not start with such a folder open for writing.
	listed := filepath.Join(project.Machine, "listed")
	if err := os.Mkdir(listed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listed, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(listed, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(listed, 0o755); err != nil {
			t.Error(err)
		}
	})
	mustRefuse(t, project, listed+"/file: Permission denied (os error 13): the folder "+listed+
		" cannot be entered: give the right back with chmod u+x "+listed, "show", listed+"/file")
}

func TestEveryCommandHasAHelpThatIsPrintedAnywhere(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.UserNumber = 0
	if err := os.WriteFile(filepath.Join(project.Machine, "tent-mark"), nil, 0o444); err != nil {
		t.Fatal(err)
	}
	// sameHelp returns the help, or another fixed text, that each of asked prints, which must be the same.
	sameHelp := func(asked ...[]string) string {
		t.Helper()
		var first string
		for i, arguments := range asked {
			got := tenttest.Run(t, project.Command(arguments...))
			if got.Code != 0 || got.Output == "" || got.Errors != "" {
				t.Errorf("tenter %q ended with %d, printed %q and said %q; want 0 and only a printed help",
					arguments, got.Code, got.Output, got.Errors)
			}
			if i == 0 {
				first = got.Output
			} else if got.Output != first {
				t.Errorf("tenter %q printed\n%s; want\n%s", arguments, got.Output, first)
			}
		}
		return first
	}

	names := commandsIn(sameHelp([]string{"--help"}, []string{"-h"}, []string{"help"}))
	if !slices.Contains(names, "run") {
		t.Fatalf("tenter --help names the commands %q; want run among them", names)
	}
	for _, name := range names {
		printed := sameHelp([]string{name, "--help"}, []string{name, "-h"}, []string{name, "-h=true"}, []string{"help", name})
		if !strings.Contains(printed, "\nUsage: tenter "+name) {
			t.Errorf("tenter %s --help printed\n%s; want how the command is written", name, printed)
		}
	}
	sameHelp([]string{"run", "--help"}, []string{"run", "--write", "docs", "-h", "claude"})
	sameHelp([]string{"up", "--help"}, []string{"up", "--yes", "folder", "--help"}, []string{"help", "--", "up"})
	if index := sameHelp([]string{"help", "index"}); !strings.Contains(index, "- `run <program> [argument]...` `--write --without --label`: ") {
		t.Errorf("tenter help index printed\n%s; want how each command is written", index)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		if script := sameHelp([]string{"completion", shell}); !strings.Contains(script, "complet") {
			t.Errorf("tenter completion %s printed\n%s; want a script for the shell", shell, script)
		}
	}
	version := sameHelp([]string{"--version"}, []string{"--version", "up"})
	if !strings.HasPrefix(version, "tenter ") || strings.Index(version, "\n") != len(version)-1 {
		t.Errorf("tenter --version printed %q; want one line that begins with tenter", version)
	}
}

func TestCommandsAreRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	markAsTent := func(t *testing.T, project *tenttest.Project) {
		if err := os.WriteFile(filepath.Join(project.Machine, "tent-mark"), nil, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		// policy is left out when it is empty.
		policy    string
		prepare   func(t *testing.T, project *tenttest.Project)
		arguments []string
		// reason has PROJECT for the project's folder.
		reason string
	}{
		{
			name:      "root",
			prepare:   func(_ *testing.T, project *tenttest.Project) { project.UserNumber = 0 },
			arguments: []string{"init"},
			reason:    "tenter does not run as root",
		},
		{
			name:      "in a tent",
			prepare:   markAsTent,
			arguments: []string{"init"},
			reason:    "this is a tent",
		},
		{
			name:      "no name of a command outside, in a tent",
			prepare:   markAsTent,
			arguments: []string{"outside"},
			reason:    "name a command, as in tenter outside start-db",
		},
		{
			name:      "unknown option of a command for tents, in a tent",
			prepare:   markAsTent,
			arguments: []string{"ask", "--now"},
			reason:    "unexpected argument '--now' found",
		},
		{
			name:   "no command",
			reason: "'tenter' requires a subcommand but one was not provided; [subcommands: init, add, up, ",
		},
		{
			name:      "unknown command",
			arguments: []string{"upp"},
			reason:    "unrecognized subcommand 'upp'; tip: a similar subcommand exists: 'up'; Usage: tenter <command>",
		},
		{
			name:      "unknown shell",
			arguments: []string{"completion", "bassh"},
			reason:    "unrecognized subcommand 'bassh'; tip: a similar subcommand exists: 'bash'; Usage: tenter completion <command>",
		},
		{name: "command after the end of the options", arguments: []string{"--", "init"}, reason: "unexpected argument 'init' found"},
		{
			name:      "combining mark in an argument",
			arguments: []string{"camps", "e\u0301"},
			reason:    "unexpected argument 'e\u0301' found",
		},
		{
			name:      "control characters in an option",
			arguments: []string{"up", "--a\n\x1b[2J"},
			reason:    `unexpected argument '--a\x0a\x1b[2J' found; tip: to pass '--a\x0a\x1b[2J' as a value`,
		},
		{name: "empty path", arguments: []string{"up", ""}, reason: "invalid value '' for '[folder]': it is empty: name a folder"},
		{name: "empty folder to write", arguments: []string{"run", "--write=", "true"}, reason: "invalid value '' for '--write <folder>': it is empty: name a folder"},
		{name: "empty name of a pack", arguments: []string{"run", "--without", "", "true"}, reason: "invalid value '' for '--without <pack>': it is empty: name a pack"},
		{name: "empty name of a program", arguments: []string{"run", ""}, reason: "name a program, as in tenter run bash"},
		{name: "option of help", arguments: []string{"help", "up", "--yes"}, reason: "unexpected argument '--yes' found"},
		{name: "unknown letter after -h", arguments: []string{"-hx"}, reason: "unexpected argument '-hx' found"},
		{name: "unknown option after --help", arguments: []string{"--help", "--bad"}, reason: "unexpected argument '--bad' found"},
		{name: "unknown option after --version", arguments: []string{"--version", "--bad"}, reason: "unexpected argument '--bad' found"},
		{
			name:   "init of a folder named by .. after a link",
			policy: "path: ..",
			prepare: func(t *testing.T, project *tenttest.Project) {
				target := filepath.Join(project.Machine, "elsewhere", "folder")
				if err := os.MkdirAll(target, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(project.Folder, "link")); err != nil {
					t.Fatal(err)
				}
			},
			arguments: []string{"init", "link/.."},
			reason:    "PROJECT/_tenter is already there",
		},
		{
			name:   "up below a folder with a policy",
			policy: "path: ..",
			prepare: func(t *testing.T, project *tenttest.Project) {
				project.Write(t, "src/deep/file", "")
			},
			arguments: []string{"up", "src/deep"},
			reason:    "there is no PROJECT/src/deep/_tenter, but there is a _tenter in PROJECT: run tenter up PROJECT",
		},
		{
			name: "up of a folder without a policy",
			prepare: func(t *testing.T, project *tenttest.Project) {
				project.Write(t, "shop/file", "")
			},
			arguments: []string{"up", "./shop"},
			reason:    "there is no PROJECT/shop/_tenter: run tenter init ./shop to make one",
		},
		{
			name: "up of a missing _tenter in a folder with a space",
			prepare: func(t *testing.T, project *tenttest.Project) {
				project.Write(t, "my shop/file", "")
			},
			arguments: []string{"up", "my shop/_tenter"},
			reason:    "there is no PROJECT/my shop/_tenter: run tenter init 'my shop' to make one",
		},
		{name: "up of a missing folder", policy: "path: ..", arguments: []string{"up", "./missing"}, reason: "there is no folder PROJECT/missing"},
		{name: "init of a missing folder", arguments: []string{"init", "./missing"}, reason: "there is no folder PROJECT/missing"},
		{name: "unknown option", arguments: []string{"up", "--runtime=/tmp"}, reason: "unexpected argument '--runtime' found"},
		{name: "option with a letter too few", arguments: []string{"camps", "--jsn"}, reason: "unexpected argument '--jsn' found; tip: a similar argument exists: '--json'"},
		{name: "option before the command", arguments: []string{"--yes=true", "up"}, reason: "unexpected argument '--yes' found"},
		{name: "option taken as another's value", arguments: []string{"--yes", "--yes", "down"}, reason: "unexpected argument '--yes' found"},
		{
			name: "no runtime folder",
			prepare: func(t *testing.T, project *tenttest.Project) {
				if err := os.Remove(filepath.Join(project.Machine, "run")); err != nil {
					t.Fatal(err)
				}
			},
			policy:    "path: ..",
			arguments: []string{"up"},
			reason:    "there is no folder ",
		},
		{
			name:      "key with control characters",
			policy:    "path: ..\n\"a\\e[2J\\\\\\u202eå\": [.]",
			arguments: []string{"up"},
			reason:    `PROJECT/_tenter/policy.yaml:2: unknown key a\x1b[2J\\\xe2\x80\xaeå`,
		},
		{
			name:      "sign that ends a line in some readers of YAML",
			policy:    "path: ..\n# all but\u2028exclude: [.env]",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/policy.yaml:2: the sign U+2028 is not allowed",
		},
		{
			name:      "such a sign in a policy that gives no list",
			policy:    "path: ..\nwrite: [/etc]\n# all but\u2028exclude: [.env]",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/policy.yaml:3: the sign U+2028 is not allowed",
		},
		{
			name: "path from a variable",
			prepare: func(_ *testing.T, project *tenttest.Project) {
				project.Variables = []string{"WEBSHOP=/does/not/exist"}
			},
			policy:    "write: [.]\npath: ${env:WEBSHOP:-..}",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/policy.yaml:2: the path cannot be used",
		},
		{
			name: "variable that holds no full path",
			prepare: func(_ *testing.T, project *tenttest.Project) {
				project.Variables = []string{"SHOP=web\xffshop"}
			},
			policy:    "read: [.]\npath: ${env:SHOP}",
			arguments: []string{"up"},
			reason:    `PROJECT/_tenter/policy.yaml:2: the variable SHOP must hold a full path, and holds web\xffshop`,
		},
		{
			name:      "path that is a file",
			policy:    "path: ./policy.yaml",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/policy.yaml:1: PROJECT/_tenter/policy.yaml is not a folder",
		},
		{
			name:      "unknown pack",
			policy:    "path: ..\npacks: [git, cargo]",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/policy.yaml:2: the pack cargo is not shipped",
		},
		{
			name: "wrong pack",
			prepare: func(t *testing.T, project *tenttest.Project) {
				project.Write(t, "_tenter/packs/own.yaml", "commands: [a]\nread: [b]")
			},
			policy:    "path: ..\npacks: [own]",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/packs/own.yaml:2: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			if tt.policy != "" {
				project.Write(t, "_tenter/policy.yaml", tt.policy)
			}
			if tt.prepare != nil {
				tt.prepare(t, project)
			}
			mustRefuse(t, project, strings.ReplaceAll(tt.reason, "PROJECT", project.Folder), tt.arguments...)
			if marks, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "*")); err != nil || len(marks) > 0 {
				t.Errorf("a refused command left the camp %v, %v", marks, err)
			}
		})
	}
}

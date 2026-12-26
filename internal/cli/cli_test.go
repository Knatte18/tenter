// cli_test.go tests the commands as a user runs them, each as a process of its own.

package cli_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

// mustRun runs a command that must succeed and say only notes, and returns what it said.
func mustRun(t *testing.T, project *tenttest.Project, arguments ...string) string {
	t.Helper()
	output, code := project.Tenter(t, arguments...)
	if code != 0 {
		t.Fatalf("tenter %v ended with %d: %s", arguments, code, output)
	}
	for line := range strings.Lines(output) {
		if !strings.HasPrefix(line, "tenter: note: ") {
			t.Errorf("tenter %v said %q; want only notes", arguments, line)
		}
	}
	return output
}

// mustRefuse runs a command that must be refused, and checks that its last line is an error that begins with reason.
func mustRefuse(t *testing.T, project *tenttest.Project, reason string, arguments ...string) {
	t.Helper()
	output, code := project.Tenter(t, arguments...)
	if code != 125 {
		t.Errorf("tenter %v ended with %d; want 125", arguments, code)
	}
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "tenter: error: "+reason) {
		t.Errorf("tenter %v said %q; want an error that begins with %q", arguments, output, reason)
	}
}

func TestCampGoesFromInitToDown(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	packsFolder := filepath.Join(project.Folder, "_tenter", "packs")

	mustRefuse(t, project, "there is no "+filepath.Join(project.Folder, "_tenter")+": run tenter init", "up")
	if said := mustRun(t, project, "init"); !strings.Contains(said, policyFile) || !strings.Contains(said, "tenter up") {
		t.Errorf("tenter init said %q; want the policy and tenter up named", said)
	}
	first, err := os.ReadFile(policyFile)
	if err != nil {
		t.Fatal(err)
	}
	const want = "path:    ..\nwrite:   [.]\nexclude: [.env]\npacks:   []      # shipped with tenter: dotnet, git, go\n"
	if string(first) != want {
		t.Errorf("the first policy is %q; want %q", first, want)
	}
	mustRefuse(t, project, filepath.Join(project.Folder, "_tenter")+" is already there", "init")

	if said := mustRun(t, project, "up"); !strings.Contains(said, "enable-linger") {
		t.Errorf("tenter up said %q; want enable-linger named", said)
	}
	if _, err := os.Stat(filepath.Join(packsFolder, "go.yaml")); err == nil {
		t.Error("tenter up copied a pack the policy does not name")
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\npacks: [dotnet, git, go, own]")
	project.Write(t, "_tenter/packs/own.yaml", "read: [/usr/share/dict]")
	mustRun(t, project, "up", "_tenter")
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

	mustRun(t, project, "down")
	mustRefuse(t, project, "no camp covers "+project.Folder, "down")
	mustRun(t, project, "up", "inner")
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
	mustRun(t, project, "up")
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [., ./out]\nexclude: [.env]\npacks: [go]")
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
		}},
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
	if after := filesBelow(t, filepath.Dir(project.Folder)); !slices.Equal(after, before) {
		t.Errorf("tenter show left\n%q; want\n%q", after, before)
	}
}

func TestCommandsAreRefusedWithTheReason(t *testing.T) {
	t.Parallel()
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
			name: "in a tent",
			prepare: func(t *testing.T, project *tenttest.Project) {
				if err := os.WriteFile(filepath.Join(project.Machine, "tent-mark"), nil, 0o444); err != nil {
					t.Fatal(err)
				}
			},
			arguments: []string{"init"},
			reason:    "this is a tent",
		},
		{name: "unknown command", arguments: []string{"upp"}, reason: "unknown command upp"},
		{name: "unknown option", arguments: []string{"up", "--runtime=/tmp"}, reason: "tenter up has no option --runtime=/tmp"},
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
			name: "path from a variable",
			prepare: func(_ *testing.T, project *tenttest.Project) {
				project.Variables = []string{"WEBSHOP=/does/not/exist"}
			},
			policy:    "write: [.]\npath: ${env:WEBSHOP:-..}",
			arguments: []string{"up"},
			reason:    "PROJECT/_tenter/policy.yaml:2: the path cannot be used",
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

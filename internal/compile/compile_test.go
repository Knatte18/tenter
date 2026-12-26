// compile_test.go tests which finished list the lines of a policy and a pack become, on real files.

package compile_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// kindNames holds a short name for each kind of place.
var kindNames = map[place.Kind]string{
	place.Read: "read", place.Write: "write", place.ClosedFolder: "closed-folder", place.ClosedFile: "closed-file",
	place.Locked: "locked", place.Link: "link",
}

// machine is a throwaway folder with a project, a home, a camp and folders of programs.
type machine struct {
	base string
}

// newMachine makes a machine with the files in tree.
// A name that ends in a slash is a folder, and "a -> b" is a link.
func newMachine(t *testing.T, tree ...string) machine {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range append([]string{"camp/_tenter/", "home/", "project/", "run/tenter/"}, tree...) {
		name, target, isLink := strings.Cut(entry, " -> ")
		path := filepath.Join(base, name)
		folder := filepath.Dir(path)
		if strings.HasSuffix(name, "/") {
			folder = path
		}
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if isLink {
			err = os.Symlink(target, path)
		} else if folder != path {
			err = os.WriteFile(path, nil, 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return machine{base: base}
}

// input returns the input for a policy and a pack, in which BASE stands for the machine's folder.
func (m machine) input(t *testing.T, policyText, packText string) compile.Input {
	t.Helper()
	read, err := policy.ReadPolicy("policy", []byte(strings.ReplaceAll(policyText, "BASE", m.base)))
	if err != nil {
		t.Fatal(err)
	}
	pack, err := policy.ReadPack("pack", []byte(strings.ReplaceAll(packText, "BASE", m.base)))
	if err != nil {
		t.Fatal(err)
	}
	variables := map[string]string{"EDITOR": "vi", "PATH": strings.Join([]string{
		m.base + "/scripts", "relative", "", m.base + "/bin2", m.base + "/bin1", m.base + "/bin3", m.base + "/none",
	}, ":")}
	return compile.Input{
		Policy:        read,
		Packs:         []compile.Pack{{Name: "pack", Lines: pack}},
		ProjectFolder: m.base + "/project",
		TenterFolder:  m.base + "/camp/_tenter",
		RuntimeFolder: m.base + "/run/tenter",
		StartFolder:   "/home/me/Søk_1",
		Home:          m.base + "/home",
		User:          "me",
		Variable: func(name string) (string, bool) {
			value, isSet := variables[name]
			return value, isSet
		},
	}
}

// describe returns each place of list as its kind, its path in the machine and the line that decided it.
func (m machine) describe(list place.List) []string {
	var texts []string
	for _, p := range list.Places {
		text := fmt.Sprintf("%s %s", kindNames[p.Kind], strings.TrimPrefix(p.Path, m.base+"/"))
		if p.Decider != (place.Position{}) {
			text += fmt.Sprintf(" %s:%d", p.Decider.File, p.Decider.Line)
		}
		texts = append(texts, text)
	}
	return texts
}

func TestMostPreciseAndThenStrictestLineWins(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		tree []string
		// policy starts on line 2, after its path line.
		policy    string
		pack      string
		onlyWrite string
		// want leaves out the camp's own _tenter, which is locked in every tent.
		want []string
	}{
		{
			name:   "nested folders",
			tree:   []string{"project/web/private/"},
			policy: "write: [./web]\nread: [.]\nexclude: [./web/private]",
			want:   []string{"read project policy:3", "write project/web policy:2", "closed-folder project/web/private policy:4"},
		},
		{
			name:   "equal lines",
			tree:   []string{"project/a/", "project/b"},
			policy: "write: [., ./a]\nread: [./a, ./b]\nexclude: [./b]",
			pack:   "write: [BASE/project/a]",
			want:   []string{"write project policy:2", "read project/a policy:3", "closed-file project/b policy:4"},
		},
		{
			name: "star",
			tree: []string{"project/a/x.pem", "project/a/y", "project/.git/x.pem", "project/deep/er/x.pem",
				"project/shut/x.pem", "project/shut/doc/", "project/b/doc/", "project/linked -> b", "project/data/",
				"project/shut/x -> ../data"},
			policy: "write: [.]\nread: ['./*/doc', './*/x']\nexclude: ['./*/x.*', ./shut]",
			want: []string{"write project policy:2", "locked project/.git", "closed-file project/a/x.pem policy:4",
				"read project/b/doc policy:3", "closed-folder project/shut policy:4"},
		},
		{
			name: "bare names",
			tree: []string{"project/.env", "project/a/k.pem", "project/.git/k.pem", "project/hub.git/k.pem", "project/shut/.env",
				"project/keys", "certs/c.pem", "certs/.git/", "certs/.vscode/", "certs/.tenter/"},
			policy: "write: [.]\nexclude: [.env, '*.pem', ./shut, keys/]",
			pack:   "write: [BASE/certs]",
			want: []string{"write certs pack:1", "locked certs/.git", "closed-folder certs/.tenter", "write project policy:2",
				"closed-file project/.env policy:3", "locked project/.git", "closed-file project/a/k.pem policy:3",
				"closed-file project/hub.git/k.pem policy:3", "closed-folder project/shut policy:3"},
		},
		{
			name:   "scripts",
			tree:   []string{"project/scripts/", "tools/"},
			policy: "write: [.]\nscripts: [./scripts, BASE/tools]",
			want:   []string{"write project policy:2", "read tools policy:3"},
		},
		{
			name: "protected names",
			tree: []string{"project/.git/", "project/.idea/", "project/.vscode/", "project/sub/.vscode/", "project/sub/.git",
				"project/_tenter/.vscode/", "project/.tenter/", "home/.claude/"},
			policy: "write: [., .vscode, ~/.claude]",
			want: []string{"write home/.claude policy:2", "write project policy:2", "locked project/.git", "locked project/.idea",
				"closed-folder project/.tenter", "locked project/_tenter", "locked project/sub/.git"},
		},
		{
			name:   "star over protected names",
			tree:   []string{"project/.git/", "project/.tenter/", "project/.vscode/", "project/a/"},
			policy: "write: ['./*']",
			want:   []string{"locked project/.git policy:2", "locked project/.vscode policy:2", "write project/a policy:2"},
		},
		{
			name:   "star before protected names",
			tree:   []string{"project/.vscode/x", "project/.vscode/y", "project/_tenter/x", "project/a/x", "project/a/c -> ../.vscode"},
			policy: "write: ['./*/x', './*/c/y']\nread: [.]",
			want:   []string{"read project policy:3", "write project/a/x policy:2"},
		},
		{
			name:   "open folder in a closed one",
			tree:   []string{"project/shut/open/"},
			policy: "write: [., ./shut/open]\nexclude: [./shut]",
			want:   []string{"write project policy:2", "closed-folder project/shut policy:3", "write project/shut/open policy:2"},
		},
		{
			name:      "--write",
			tree:      []string{"project/fix/.env", "project/fix/.git/", "project/other/.vscode/", "home/own/", "home/cache/sub/"},
			policy:    "write: [., .vscode, ~/own, ~/cache/sub]\nexclude: [.env]",
			pack:      "write: [~/cache]",
			onlyWrite: "project/fix",
			want: []string{"write home/cache pack:1", "read home/own policy:2", "read project policy:2", "write project/fix policy:2",
				"closed-file project/fix/.env policy:3", "locked project/fix/.git"},
		},
		{
			name:   "links",
			tree:   []string{"home/shared -> ../step", "step -> data", "data/a/", "project/in -> ../more", "more/", "home/ring -> ring"},
			policy: "read: [., ~/shared/a, ./in, ~/ring]",
			want: []string{"read data/a policy:2", "link home/shared policy:2", "read more policy:2", "read project policy:2",
				"link step policy:2"},
		},
		{
			name:   "names of any bytes",
			tree:   []string{"project/a\xff\n/.env", "project/s*[r/.git/"},
			policy: "write: [.]\nexclude: [.env]",
			want:   []string{"write project policy:2", "closed-file project/a\xff\n/.env policy:3", "locked project/s*[r/.git"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t, tt.tree...)
			input := m.input(t, "path: ..\n"+tt.policy, tt.pack)
			if tt.onlyWrite != "" {
				input.OnlyWrite = []string{filepath.Join(m.base, tt.onlyWrite)}
			}
			list, err := compile.Compile(input)
			if err != nil {
				t.Fatal(err)
			}
			want := append([]string{"locked camp/_tenter"}, tt.want...)
			if got := m.describe(list); !reflect.DeepEqual(got, want) {
				t.Errorf("places =\n%q; want\n%q", got, want)
			}
		})
	}
}

func TestMissingFoldersAreMadeOrSkipped(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "project/a/", "project/.git/", "project/file", "project/b -> a", "seen/")
	list, err := compile.Compile(m.input(t, `path: ..
write: [., ./new/deep, ~/cache]
read: [./absent, BASE/seen]
exclude: ["./*/private/", ./shut/, ./gone, nothing/, BASE/seen/private/, ~/shut-cache]
`, "write: [~/shut-cache]"))
	if err != nil {
		t.Fatal(err)
	}
	wantPlaces := []string{"locked camp/_tenter", "write home/cache policy:2", "write project policy:2", "locked project/.git",
		"closed-folder project/a/private policy:4", "closed-folder project/shut policy:4", "read seen policy:3"}
	if got := m.describe(list); !reflect.DeepEqual(got, wantPlaces) {
		t.Errorf("places =\n%q; want\n%q", got, wantPlaces)
	}
	var toMake, skipped []string
	for _, folder := range list.FoldersToMake {
		toMake = append(toMake, strings.TrimPrefix(folder.Path, m.base+"/"))
	}
	for _, line := range list.Skipped {
		skipped = append(skipped, strings.TrimPrefix(line.Text, m.base+"/"))
	}
	want := []string{"project/new/deep", "home/cache", "home/shut-cache", "project/a/private", "project/shut"}
	if !reflect.DeepEqual(toMake, want) {
		t.Errorf("folders to make = %q; want %q", toMake, want)
	}
	if want := []string{"./absent", "./gone", "nothing/", "seen/private/"}; !reflect.DeepEqual(skipped, want) {
		t.Errorf("skipped lines = %q; want %q", skipped, want)
	}
}

func TestProgramsAndVariablesOfTheTent(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "bin1/tool -> ../opt/tool", "opt/tool", "bin2/other", "bin3/unlisted", "scripts/tool")
	input := m.input(t, `path: ..
read: [BASE/bin2]
scripts: [BASE/scripts]
commands: [tool, gone]
env: [EDITOR, NOT_SET, "A=~/x", "NAME=${folder-as-name}"]
`, "env: ['A=~/x']")
	list, err := compile.Compile(input)
	if err != nil {
		t.Fatal(err)
	}
	wantPlaces := []string{"link bin1/tool policy:4", "read bin2 policy:2", "locked camp/_tenter", "read opt/tool policy:4",
		"read scripts policy:3"}
	if got := m.describe(list); !reflect.DeepEqual(got, wantPlaces) {
		t.Errorf("places = %q; want %q", got, wantPlaces)
	}
	if want := []place.Program{{Name: "tool", Path: m.base + "/bin1/tool"}}; !reflect.DeepEqual(list.Programs, want) {
		t.Errorf("Programs = %q; want %q", list.Programs, want)
	}
	wantPath := []string{m.base + "/bin1", m.base + "/bin2", m.base + "/scripts"}
	if !reflect.DeepEqual(list.SearchPath, wantPath) {
		t.Errorf("SearchPath = %q; want %q", list.SearchPath, wantPath)
	}
	wantVariables := []place.Variable{
		{Name: "HOME", Value: m.base + "/home"}, {Name: "USER", Value: "me"}, {Name: "LANG", Value: "C.UTF-8"},
		{Name: "EDITOR", Value: "vi"}, {Name: "A", Value: m.base + "/home/x"}, {Name: "NAME", Value: "-home-me-S-k-1"},
	}
	if !reflect.DeepEqual(list.Environment, wantVariables) {
		t.Errorf("Environment = %q; want %q", list.Environment, wantVariables)
	}
	outside, _ := input.Variable("PATH")
	for name, want := range map[string]compile.Absence{
		"gone": compile.ListedButMissing, "unlisted": compile.NotListed, "never": compile.Unknown,
	} {
		if got := compile.WhyAbsent(list, name, outside); got != want {
			t.Errorf("WhyAbsent(%s) = %d; want %d", name, got, want)
		}
	}
}

func TestLinesAreRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		policy string
		// onlyWrite is a folder in the machine, and own is a program there that tenter itself starts.
		onlyWrite, own string
		// line is 0 when the error names no line.
		line   int
		reason string
	}{
		{name: "own program", policy: "write: [., BASE/bin1]", own: "bin1/bwrap", line: 2, reason: "bwrap"},
		{name: "own program left out by --write", policy: "write: [., BASE/bin1]", onlyWrite: "project", own: "bin1/bwrap", line: 2, reason: "bwrap"},
		{name: "own program behind a link", policy: "write: [., BASE/bin2]", own: "bin2/bwrap", line: 2, reason: "bwrap"},
		{name: "folder in _tenter", policy: "write:\n  - .\n  - ./_tenter/packs", line: 4, reason: "_tenter"},
		{name: "folder in _tenter through a link", policy: "write: [./linked]", line: 2, reason: "_tenter"},
		{name: "file in .tenter", policy: "read: [./.tenter/log]", line: 2, reason: ".tenter"},
		{name: "write through a dead link", policy: "write: [./dead]", line: 2, reason: "cannot be looked up"},
		{name: "--write outside the policy", policy: "write: [.]", onlyWrite: "home", reason: "--write"},
		{name: "--write in a locked folder", policy: "write: [.]", onlyWrite: "project/.git", reason: "--write"},
		{name: "two values", policy: "env: [A=1]\nread: [.]", line: 1, reason: "line 2 of policy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t, "bin1/bwrap", "bin2/bwrap -> ../bin1/bwrap", "project/_tenter/packs/", "project/linked -> _tenter",
				"project/.tenter/log", "project/.git/", "project/dead -> gone/../real", "project/real/")
			input := m.input(t, "path: ..\n"+tt.policy, "env: [A=2]")
			if tt.onlyWrite != "" {
				input.OnlyWrite = []string{filepath.Join(m.base, tt.onlyWrite)}
			}
			if tt.own != "" {
				input.OwnPrograms = []string{filepath.Join(m.base, tt.own)}
			}
			_, err := compile.Compile(input)
			if err == nil || !strings.Contains(err.Error(), tt.reason) {
				t.Fatalf("error = %v; want it to name %q", err, tt.reason)
			}
			var refusal *policy.LineError
			if errors.As(err, &refusal) != (tt.line > 0) || refusal != nil && refusal.Line != tt.line {
				t.Errorf("error = %v; want line %d", err, tt.line)
			}
		})
	}
}

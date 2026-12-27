// compile_test.go tests which finished list the lines of a policy and a pack become, on real files.

package compile_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// kindNames holds a short name for each kind of place.
var kindNames = map[place.Kind]string{
	place.Read: "read", place.Write: "write", place.ClosedFolder: "closed-folder", place.ClosedFile: "closed-file",
	place.Locked: "locked", place.Link: "link", place.PutIn: "put-in", place.Sockets: "sockets",
}

// machine is a throwaway folder with a project, a home, a camp and folders of programs.
type machine struct {
	base string
}

// newMachine makes a machine with the files in tree.
// A name that ends in a slash is a folder, "a -> b" is a link, and "a = b" is a second name of the file b.
func newMachine(t *testing.T, tree ...string) machine {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range append([]string{"camp/_tenter/", "home/", "project/", "run/tenter/"}, tree...) {
		name, target, isLink := strings.Cut(entry, " -> ")
		name, sameFile, isSecondName := strings.Cut(name, " = ")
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
		} else if isSecondName {
			err = os.Link(filepath.Join(base, sameFile), path)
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
		m.base + "/guard/first", m.base + "/bin2/shut", m.base + "/scripts", "relative", "", m.base + "/bin2", m.base + "/bin1", m.base + "/bin3", m.base + "/none",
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

// checkTold checks that each line of told holds the part in want that has its place.
func (m machine) checkTold(t *testing.T, told, want []string) {
	t.Helper()
	if len(told) != len(want) {
		t.Errorf("the user is told\n%q; want\n%q", told, want)
		return
	}
	for i, part := range want {
		if part = strings.ReplaceAll(part, "BASE", m.base); !strings.Contains(told[i], part) {
			t.Errorf("line %d is %q; want it to hold %q", i, told[i], part)
		}
	}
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
		// warnings holds a part of each warning, in which BASE stands for the machine's folder.
		warnings []string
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
			name:   "sockets",
			tree:   []string{"project/work/service/sub/", "project/both/", "project/shut/"},
			policy: "write: [., ./both, ./new]\nread: [./both, ./work/service/sub]\nexclude: [./shut]\nsockets: [./work/service, ./both, ./shut, ./new, ./gone]",
			want: []string{"write project policy:2", "sockets project/both policy:5", "sockets project/new policy:5",
				"closed-folder project/shut policy:4", "sockets project/work/service policy:5"},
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
			name:   "star in protected names that are listed, or outside the policy's folders",
			tree:   []string{"project/.vscode/x", "home/.claude/x", "certs/.vscode/x"},
			policy: "write: [., .vscode, 'BASE/project/.vscode/*', '~/.claude/*']",
			pack:   "write: [BASE/certs, 'BASE/certs/.vscode/*']",
			want:   []string{"write certs pack:1", "write home/.claude/x policy:2", "write project policy:2"},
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
		{
			name: "links under exclude",
			tree: []string{"project/a.pem -> data/a", "project/data/a", "project/b.pem -> ../certs/b", "certs/b", "certs/c",
				"project/c.pem -> /tmp", "project/d.pem -> gone", "project/e.pem -> kept", "project/kept/.git/", "project/kept/x/y",
				"project/named -> ../certs/c", "project/both.pem -> own", "project/own", "project/f -> ../run",
				// The link leads to where only another user can look.
				"project/star/k.key", "project/star/z.key -> /proc/1/cwd"},
			policy: "write: [.]\nread: ['./*/x']\nexclude: ['*.pem', ./named, ./own, './f/*', './star/*.key']",
			pack:   "read: [BASE/certs]",
			want: []string{"read certs pack:1", "closed-file certs/c policy:4", "write project policy:2",
				"closed-file project/data/a policy:4", "closed-folder project/kept policy:4", "closed-file project/own policy:4",
				"closed-file project/star/k.key policy:4"},
			warnings: []string{
				"BASE/project/named to BASE/certs/c, which is closed only while",
				"BASE/project/f to BASE/run/tenter, which tenter makes",
				"BASE/project/a.pem to BASE/project/data/a, which is closed only while",
				"BASE/project/b.pem to BASE/certs/b, which is left open",
				"BASE/project/c.pem to /tmp, which tenter makes",
				"BASE/project/e.pem to BASE/project/kept, which is closed only while",
			},
		},
		{
			name:   "protected name that is a link in a folder for reading",
			tree:   []string{"project/.vscode -> ../editor", "editor/"},
			policy: "read: [.]",
			want:   []string{"read project policy:2"},
		},
		{
			name: "second names that are closed or locked too, or not reached",
			tree: []string{"project/.env", "project/a/.env = project/.env", "project/shut/s", "unseen = project/shut/s",
				"project/.git/HEAD", "project/.git/refs/",
				"project/.git/objects/ab/0123456789abcdef0123456789abcdef012345",
				"project/copy = project/.git/objects/ab/0123456789abcdef0123456789abcdef012345",
				"project/.git/objects/pack/multi-pack-index", "project/index = project/.git/objects/pack/multi-pack-index",
				"project/.git/objects/info/packs", "project/packs = project/.git/objects/info/packs",
				"project/.git/objects/pack/tmp_pack_x", "project/unfinished = project/.git/objects/pack/tmp_pack_x",
				"project/.git/config", "project/b/.git/config = project/.git/config", "seen/config = project/.git/config"},
			policy: "write: [.]\nread: [BASE/seen]\nexclude: [.env, ./shut]",
			want: []string{"write project policy:2", "closed-file project/.env policy:4", "locked project/.git",
				"closed-file project/a/.env policy:4", "locked project/b/.git", "closed-folder project/shut policy:4", "read seen policy:3"},
		},
		{
			name: "files put in",
			tree: []string{"home/.example -> dots", "home/dots/", "project/login.json", "project/shut/login.json",
				"camp/_tenter/files/a", "camp/_tenter/packs/pack/b"},
			policy: "write: [.]\nexclude: [./shut, login.json]\nfiles: {./login.json: a, ~/.example/new: a}",
			pack:   "files: {BASE/project/shut/login.json: b}",
			want: []string{"link home/.example policy:4", "put-in home/dots/new policy:4", "write project policy:2",
				"put-in project/login.json policy:4", "closed-folder project/shut policy:3", "put-in project/shut/login.json pack:1"},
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
			m.checkTold(t, list.Warnings, tt.warnings)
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
sockets: [./.git]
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
	if want := []string{"./absent", "./gone", "nothing/", "seen/private/", "project/.git"}; !reflect.DeepEqual(skipped, want) {
		t.Errorf("skipped lines = %q; want %q", skipped, want)
	}
}

func TestProtectedNamesMadeLaterAreFound(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "project/main/.git/", "project/.vscode/", "project/library/", "project/shut/", "project/hidden/",
		"cache/package/", "cache/mine/", "project/shut/cache/.vscode/")
	list, err := compile.Compile(m.input(t, `path: ..
write: [., .vscode, BASE/cache/mine]
read: [./library]
exclude: [./shut]
`, "write: [BASE/cache, BASE/project/shut/cache]"))
	if err != nil {
		t.Fatal(err)
	}
	if names, unsearched := compile.MadeNames(list); len(names)+len(unsearched) > 0 {
		t.Errorf("before anything is made, MadeNames = %q, %q; want nothing", names, unsearched)
	}

	for _, folder := range []string{"project/new/.git/deep/.git", "project/new/_tenter", "project/main/.vscode",
		"project/.vscode/.claude", "project/library/.git", "project/shut/.git", "project/main/.git/.vscode",
		"cache/package/.vscode", "cache/package/.git", "cache/mine/.idea", "project/plain", "project/shut/cache/deep/.git"} {
		if err := os.MkdirAll(filepath.Join(m.base, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("nowhere", filepath.Join(m.base, "project", ".envrc")); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(m.base, "project", "hidden")
	if err := os.Chmod(hidden, 0); err != nil {
		t.Fatal(err)
	}
	// The folder's removal at the end needs the right again.
	t.Cleanup(func() { _ = os.Chmod(hidden, 0o755) })
	names, unsearched := compile.MadeNames(list)
	fromBase := func(paths []string) []string {
		for i := range paths {
			paths[i] = strings.TrimPrefix(paths[i], m.base+"/")
		}
		slices.Sort(paths)
		return paths
	}
	want := []string{"cache/mine/.idea", "cache/package/.git", "project/.envrc", "project/.vscode/.claude",
		"project/main/.vscode", "project/new/.git", "project/new/_tenter", "project/shut/cache/deep/.git"}
	if got := fromBase(names); !reflect.DeepEqual(got, want) {
		t.Errorf("names =\n%q; want\n%q", got, want)
	}
	want = []string{"project/library/.git", "project/main/.git", "project/new/.git", "project/shut/cache/deep/.git"}
	if got := fromBase(compile.GitNames(list, filepath.Join(m.base, "project"))); !reflect.DeepEqual(got, want) {
		t.Errorf("GitNames =\n%q; want\n%q", got, want)
	}
	if !reflect.DeepEqual(unsearched, []string{hidden}) {
		t.Errorf("unsearched = %q; want %q", unsearched, hidden)
	}
}

func TestProgramsAndVariablesOfTheTent(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "bin1/shared", "bin1/tool -> ../opt/tool", "opt/tool", "bin2/other", "bin3/unlisted", "scripts/tool",
		"guard/first/shared", "guard/first/only", "bin2/shut/tool", "scripts/only")
	input := m.input(t, `path: ..
read: [BASE/bin2]
scripts: [BASE/scripts]
commands: [tool, gone, only]
env: [EDITOR, NOT_SET, "A=~/x", "NAME=${folder-as-name}"]
network: [NRK.no]
exclude: [shut]
`, "commands: [shared]\nenv: ['A=~/x']\nnetwork: [nrk.no, 'nrk.no:80']\nexclude: [BASE/guard]")
	second, err := policy.ReadPack("second", []byte("commands: [shared]"))
	if err != nil {
		t.Fatal(err)
	}
	input.Packs = append(input.Packs, compile.Pack{Name: "second", Lines: second})
	list, err := compile.Compile(input)
	if err != nil {
		t.Fatal(err)
	}
	wantPlaces := []string{"read bin1/shared pack:1", "link bin1/tool policy:4", "read bin2 policy:2",
		"closed-folder bin2/shut policy:7", "locked camp/_tenter", "read guard/first/only policy:4",
		"read opt/tool policy:4", "read scripts policy:3"}
	if got := m.describe(list); !reflect.DeepEqual(got, wantPlaces) {
		t.Errorf("places = %q; want %q", got, wantPlaces)
	}
	wantPrograms := []place.Program{{Name: "only", Path: m.base + "/guard/first/only"},
		{Name: "shared", Path: m.base + "/bin1/shared"}, {Name: "tool", Path: m.base + "/bin1/tool"}}
	if !reflect.DeepEqual(list.Programs, wantPrograms) {
		t.Errorf("Programs = %q; want %q", list.Programs, wantPrograms)
	}
	wantPath := []string{m.base + "/bin1", m.base + "/guard/first", m.base + "/bin2", m.base + "/scripts"}
	if !reflect.DeepEqual(list.SearchPath, wantPath) {
		t.Errorf("SearchPath = %q; want %q", list.SearchPath, wantPath)
	}
	wantNetwork := []place.Address{
		{Host: "nrk.no", Port: 443, Decider: place.Position{File: "policy", Line: 6}},
		{Host: "nrk.no", Port: 80, Decider: place.Position{File: "pack", Line: 3}},
	}
	if !reflect.DeepEqual(list.Network, wantNetwork) || list.EveryAddress {
		t.Errorf("Network = %v, every address = %v; want only %v", list.Network, list.EveryAddress, wantNetwork)
	}
	const proxy, direct = "http://127.0.0.1:28128", "localhost,127.0.0.1,::1"
	wantVariables := []place.Variable{
		{Name: "HOME", Value: m.base + "/home"}, {Name: "USER", Value: "me"}, {Name: "LANG", Value: "C.UTF-8"},
		{Name: "HTTPS_PROXY", Value: proxy}, {Name: "HTTP_PROXY", Value: proxy}, {Name: "NO_PROXY", Value: direct},
		{Name: "https_proxy", Value: proxy}, {Name: "http_proxy", Value: proxy}, {Name: "no_proxy", Value: direct},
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

func TestAddressesWithRulesAndTheirLogins(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "real/login.json", "home/.example -> ../real", "home/beside/", "project/fix/", "bin1/renewer",
		"camp/_tenter/files/false", "camp/_tenter/files/settings")
	for name, content := range map[string]string{
		"false":    `{"token": "a.b.${false-key}"}`,
		"settings": "${via:OPEN_URL}/v1 ${via:LOGIN_URL} ${via:OPEN_URL} ${other}",
	} {
		if err := os.WriteFile(filepath.Join(m.base, "camp/_tenter/files", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	input := m.input(t, `path: ..
write: [.]
read: [~/beside]
exclude: [~/.example/login.json]
network:
  - example.com
  - {address: open.example.com, via: OPEN_URL, allow: [POST /b, GET /a, GET /a]}
  - address: login.example.com
    via: LOGIN_URL
    allow: [GET /]
    login: {file: ~/.example/login.json, key: token, adds: {X-B: b, X-A: a.c}}
  - {address: trust.example.com, trust: CERTIFICATES, allow: [GET /], login: {file: ~/.example/login.json, key: token, expires: a.d, renew: renewer}}
env: [C=3, "D=~/d"]
files: {~/.example/login.json: "false", ~/settings: settings}
`, `env: [B=2, A]
network:
  - {address: trust2.example.com, trust: CERTIFICATES, allow: [GET /], login: {file: ~/.example/login.json, key: token}}
  - {address: OPEN.example.com:443, via: OPEN_URL, allow: [GET /a, POST /b]}
  - address: login.example.com
    via: LOGIN_URL
    allow: [GET /]
    login: {file: BASE/real/login.json, key: token, header: authorization, adds: {X-A: a.c, X-B: b}}
  - {address: trust.example.com, trust: CERTIFICATES, allow: [GET /], login: {file: ~/.example/login.json, key: token, expires: a.d, renew: renewer}}
  - {address: login.example.com:8443, via: GONE_URL, allow: [GET /], login: {file: ~/gone/login.json, key: token, expires: b, renew: no-renewer -x}}
`)
	input.FalseKey = "FALSE"
	input.OnlyWrite = []string{m.base + "/project/fix"}
	list, err := compile.Compile(input)
	if err != nil {
		t.Fatal(err)
	}
	at := func(file string, line int) place.Position { return place.Position{File: file, Line: line} }
	root := []place.Request{{Method: "GET", Path: "/"}}
	want := []place.Entry{
		{Host: "open.example.com", Port: 443, Decider: at("policy", 7), Variable: "OPEN_URL", LocalPort: 28129,
			Allow: []place.Request{{Method: "GET", Path: "/a"}, {Method: "POST", Path: "/b"}}},
		{Host: "login.example.com", Port: 443, Decider: at("policy", 8), Variable: "LOGIN_URL", LocalPort: 28130, Allow: root,
			Login: &place.Login{File: m.base + "/real/login.json", Key: []string{"token"}, Header: "Authorization",
				Adds: []place.AddedHeader{{Name: "X-A", Field: []string{"a", "c"}}, {Name: "X-B", Field: []string{"b"}}}}},
		{Host: "trust.example.com", Port: 443, Decider: at("policy", 12), Trust: "CERTIFICATES", Allow: root,
			Login: &place.Login{File: m.base + "/real/login.json", Key: []string{"token"}, Header: "Authorization", Expires: []string{"a", "d"},
				Renew: []string{"renewer"}, RenewEnvironment: []place.Variable{{Name: "C", Value: "3"}, {Name: "D", Value: m.base + "/home/d"}}}},
		{Host: "trust2.example.com", Port: 443, Decider: at("pack", 3), Trust: "CERTIFICATES", Allow: root,
			Login: &place.Login{File: m.base + "/real/login.json", Key: []string{"token"}, Header: "Authorization"}},
		{Host: "login.example.com", Port: 8443, Decider: at("pack", 10), Variable: "GONE_URL", LocalPort: 28131, Allow: root,
			Login: &place.Login{File: m.base + "/home/gone/login.json", Key: []string{"token"}, Header: "Authorization", Expires: []string{"b"},
				Renew: []string{"no-renewer", "-x"}, RenewEnvironment: []place.Variable{{Name: "B", Value: "2"}}}},
	}
	if !reflect.DeepEqual(list.Entries, want) || list.FalseKey != "FALSE" {
		t.Errorf("Entries = %+v with the false key %q; want %+v", list.Entries, list.FalseKey, want)
	}
	outside, _ := input.Variable("PATH")
	if list.Home != m.base+"/home" || list.OutsidePath != outside {
		t.Errorf("Home = %q and OutsidePath = %q; want what the input holds", list.Home, list.OutsidePath)
	}
	// --write leaves this folder out, and another tent of the same policy can write there all the same.
	narrowed, _ := list.Decide(m.base + "/project")
	if by, isOpen := list.OpenForWriting(m.base + "/project/new"); narrowed.Kind != place.Read || !isOpen || by.Decider != at("policy", 2) {
		t.Errorf("the project is %s, and %+v, %v opens it for writing; want it read, and opened by line 2",
			kindNames[narrowed.Kind], by, isOpen)
	}
	if len(list.Network) != 1 || list.Network[0].Host != "example.com" {
		t.Errorf("Network = %v; want only example.com", list.Network)
	}
	wantVariables := []place.Variable{{Name: "OPEN_URL", Value: "http://127.0.0.1:28129"},
		{Name: "LOGIN_URL", Value: "http://127.0.0.1:28130"}, {Name: "CERTIFICATES", Value: "/run/tenter/certificates.pem"},
		{Name: "GONE_URL", Value: "http://127.0.0.1:28131"}}
	if got := list.Environment[len(list.Environment)-len(wantVariables):]; !reflect.DeepEqual(got, wantVariables) {
		t.Errorf("the last variables are %q; want %q", got, wantVariables)
	}
	inPolicy, inPack := []string{"C=3", "D=~/d"}, []string{"A", "B=2"}
	wantLogins := place.WrittenLogins{
		{File: "policy", Address: "login.example.com:443", Environment: inPolicy, Rules: []string{"via: LOGIN_URL", "allow: GET /",
			"file: ~/.example/login.json", "key: token", "header: Authorization", "adds: X-A from a.c", "adds: X-B from b"}},
		{File: "policy", Address: "trust.example.com:443", Environment: inPolicy, Rules: []string{"trust: CERTIFICATES", "allow: GET /",
			"file: ~/.example/login.json", "key: token", "header: Authorization", "expires: a.d", "renew: renewer"}},
		{File: "pack", Address: "trust2.example.com:443", Environment: inPack, Rules: []string{"trust: CERTIFICATES", "allow: GET /",
			"file: ~/.example/login.json", "key: token", "header: Authorization"}},
		{File: "pack", Address: "login.example.com:443", Environment: inPack, Rules: []string{"via: LOGIN_URL", "allow: GET /",
			"file: " + m.base + "/real/login.json", "key: token", "header: Authorization", "adds: X-A from a.c", "adds: X-B from b"}},
		{File: "pack", Address: "trust.example.com:443", Environment: inPack, Rules: []string{"trust: CERTIFICATES", "allow: GET /",
			"file: ~/.example/login.json", "key: token", "header: Authorization", "expires: a.d", "renew: renewer"}},
		{File: "pack", Address: "login.example.com:8443", Environment: inPack, Rules: []string{"via: GONE_URL", "allow: GET /",
			"file: ~/gone/login.json", "key: token", "header: Authorization", "expires: b", "renew: no-renewer -x"}},
	}
	if !reflect.DeepEqual(list.Logins, wantLogins) {
		t.Errorf("Logins =\n%q; want\n%q", list.Logins, wantLogins)
	}
	for path, content := range map[string]string{
		"real/login.json": `{"token": "a.b.FALSE"}`,
		"home/settings":   "http://127.0.0.1:28129/v1 http://127.0.0.1:28130 http://127.0.0.1:28129 ${other}",
	} {
		if found, _ := list.Decide(filepath.Join(m.base, path)); found.Kind != place.PutIn || string(found.Content) != content {
			t.Errorf("%s is %s and holds %q; want a file put in with %q", path, kindNames[found.Kind], found.Content, content)
		}
	}
	m.checkTold(t, list.Warnings, []string{"the login file BASE/home/gone/login.json is missing",
		"login.example.com is not renewed (pack:10): no-renewer"})
}

func TestShippedPackClaudeOpensOnlyItsOwnAccount(t *testing.T) {
	t.Parallel()
	const pack = "claude"
	for _, tt := range []struct {
		name string
		// account is the folder in the machine that the variable names, and empty when it is not set.
		account string
		// login and start are where the false login and the file about the first start are put in.
		login, start string
	}{
		{"without a variable", "", "home/.claude/.credentials.json", "home/.claude.json"},
		{"with a variable", "accounts/two", "accounts/two/.credentials.json", "accounts/two/.claude.json"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t, "bin1/claude", "home/.claude/.credentials.json", "home/.claude/settings.json",
				"accounts/two/.credentials.json", "accounts/two/settings.json", "accounts/two/history")
			input := m.input(t, "path: ..\nwrite: [.]", "")
			content, err := packs.Shipped().File(pack)
			if err != nil {
				t.Fatal(err)
			}
			lines, err := policy.ReadPack("pack", content)
			if err != nil {
				t.Fatal(err)
			}
			input.Packs = []compile.Pack{{Name: pack, Lines: lines, Uncopied: packs.Shipped().Folder(pack)}}
			input.FalseKey = "FALSE"
			usual := input.Variable
			input.Variable = func(name string) (string, bool) {
				if name == "CLAUDE_CONFIG_DIR" {
					if tt.account == "" {
						return "", false
					}
					return m.base + "/" + tt.account, true
				}
				return usual(name)
			}
			list, err := compile.Compile(input)
			if err != nil {
				t.Fatal(err)
			}
			account := m.base + "/" + filepath.Dir(tt.login)
			if len(list.Entries) != 1 || list.Entries[0].Login.File != m.base+"/"+tt.login || len(list.Warnings) > 0 {
				t.Errorf("the entries are %+v, with the warnings %q; want one with the login of the account", list.Entries, list.Warnings)
			}
			putIn := map[string]map[string]any{}
			for _, p := range list.Places {
				if p.Kind != place.PutIn || filepath.Ext(p.Path) != ".json" {
					continue
				}
				read := map[string]any{}
				if err := json.Unmarshal(p.Content, &read); err != nil {
					t.Errorf("%s is no JSON: %v\n%s", p.Path, err, p.Content)
				}
				putIn[strings.TrimPrefix(p.Path, m.base+"/")] = read
			}
			login, _ := putIn[tt.login]["claudeAiOauth"].(map[string]any)
			if len(putIn) != 3 || login["accessToken"] != "FALSE" || putIn[tt.start]["hasCompletedOnboarding"] != true {
				t.Errorf("the files put in are %v; want the false login, the start and the settings", putIn)
			}
			for path, want := range map[string]place.Kind{
				account + "/projects/-home-me-S-k-1/a": place.Write, account + "/projects/-home-me-S-k-1/memory/a": place.ClosedFolder,
				account + "/settings.json": place.Read, account + "/projects/other": 0, account + "/history": 0,
			} {
				if found, _ := list.Decide(path); found.Kind != want {
					t.Errorf("%s is %q; want %q", path, kindNames[found.Kind], kindNames[want])
				}
			}
		})
	}
}

func TestRepositoriesOfWorktreesAreLockedOrOpened(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "project/main/", "project/false/", "project/made/", "far/main/", "camp/_tenter/files/start.json",
		"project/fake/HEAD", "project/fake/objects/", "project/fake/refs/", "project/fake/.env", "project/fake/worktrees/w/")
	git := func(folder string, arguments ...string) { tenttest.Git(t, filepath.Join(m.base, folder), arguments...) }
	for _, folder := range []string{"project/main", "far/main"} {
		git(folder, "init", "-q")
		git(folder, "commit", "-q", "--allow-empty", "-m", "first")
	}
	git("project/main", "submodule", "--quiet", "add", m.base+"/far/main", "lib")
	git("project/main", "worktree", "add", "-q", m.base+"/project/tree")
	// The object files of the clone are second names of those in main.
	git("project", "clone", "-q", "--bare", "main", "shop.git")
	git("project/shop.git", "worktree", "add", "-q", m.base+"/project/shop.git/inner", "-b", "inner")
	git("far/main", "worktree", "add", "-q", m.base+"/project/far")
	git("far", "clone", "-q", "--bare", "main", "bare")
	git("far/bare", "worktree", "add", "-q", m.base+"/project/near", "-b", "near")
	git("far/bare", "worktree", "add", "-q", m.base+"/far/bare/other", "-b", "other")
	for name, content := range map[string]string{
		"project/false/.git":                 "gitdir: " + m.base + "/far/main/.git/worktrees/far\n",
		"project/made/.git":                  "gitdir: ../fake/worktrees/w\n",
		"project/fake/worktrees/w/commondir": "../..\n",
		"project/fake/worktrees/w/gitdir":    m.base + "/project/made/.git\n",
		"project/shop.git/x.pem":             "",
		"camp/_tenter/files/start.json":      `{"${repository}": 1}`,
	} {
		if err := os.WriteFile(filepath.Join(m.base, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	input := m.input(t, "path: ..\nwrite: [., ./shop.git/inner]\nexclude: [.env, '*.pem']\nfiles: {~/start.json: start.json}", "")
	input.StartFolder = m.base + "/project/tree"
	withoutPack, err := compile.Compile(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, isOpen := withoutPack.Decide(m.base + "/far/main/.git"); isOpen || len(withoutPack.Notes) > 0 {
		t.Errorf("a repository outside is open without the pack git, with the notes %q", withoutPack.Notes)
	}
	input.Packs[0].Name = "git"
	list, err := compile.Compile(input)
	if err != nil {
		t.Fatal(err)
	}
	wantPlaces := []string{"locked camp/_tenter", "read far/bare", "closed-folder far/bare/other", "read far/main/.git",
		"put-in home/start.json policy:4", "write project policy:2", "locked project/fake", "closed-file project/fake/.env policy:3",
		"locked project/false/.git", "locked project/far/.git", "locked project/made/.git", "locked project/main/.git",
		"locked project/main/lib/.git", "locked project/near/.git", "locked project/shop.git",
		"write project/shop.git/inner policy:2", "locked project/shop.git/inner/.git", "closed-file project/shop.git/x.pem policy:3",
		"locked project/tree/.git"}
	if got := m.describe(list); !reflect.DeepEqual(got, wantPlaces) {
		t.Errorf("places =\n%q; want\n%q", got, wantPlaces)
	}
	var repositories []string
	for _, found := range list.Repositories {
		repositories = append(repositories,
			strings.ReplaceAll(found.Folder+" "+found.GitFolder+" "+found.CommonFolder, m.base+"/", ""))
	}
	wantRepositories := []string{
		" project/fake project/fake",
		" project/shop.git project/shop.git",
		"project/far far/main/.git/worktrees/far far/main/.git",
		"project/made project/fake/worktrees/w project/fake",
		"project/main project/main/.git project/main/.git",
		"project/main/lib project/main/.git/modules/lib project/main/.git/modules/lib",
		"project/near far/bare/worktrees/near far/bare",
		"project/shop.git/inner project/shop.git/worktrees/inner project/shop.git",
		"project/tree project/main/.git/worktrees/tree project/main/.git",
	}
	if !reflect.DeepEqual(repositories, wantRepositories) {
		t.Errorf("Repositories =\n%q; want\n%q", repositories, wantRepositories)
	}
	m.checkTold(t, list.Notes, []string{"BASE/far/main/.git for reading", "BASE/far/bare for reading"})
	putIn, _ := list.Decide(m.base + "/home/start.json")
	if want := `{"` + m.base + `/project/main": 1}`; string(putIn.Content) != want {
		t.Errorf("the file put in holds %q; want %q", putIn.Content, want)
	}

	input = m.input(t, "path: ..\nwrite: [., ./shop.git/hooks]", "")
	var refusal *policy.LineError
	if _, err := compile.Compile(input); !errors.As(err, &refusal) || refusal.Line != 2 {
		t.Errorf("a line that opens the hooks of a locked repository gave %v; want line 2 refused", err)
	}

	// The .git of the worktree in the bare folder is not open, and the line opens only a part of that worktree.
	if _, err := compile.Compile(m.input(t, "path: ..\nwrite: [., BASE/far/bare/other/src]", "")); err != nil {
		t.Errorf("a line for a part of a worktree in a bare repository gave %v", err)
	}

	closedGit, err := compile.Compile(m.input(t, "path: ..\nwrite: [.]\nexclude: [.git]", ""))
	if err != nil {
		t.Fatal(err)
	}
	if found, _ := closedGit.Decide(m.base + "/project/shop.git"); found.Kind != place.Locked {
		t.Errorf("with .git closed, the repository of a worktree is %q; want it locked", kindNames[found.Kind])
	}

	// The login file lies in a repository that only the pack git opens.
	input = m.input(t, "path: ..\nwrite: [.]\nnetwork: [{address: api.example.com, via: API_URL, allow: [GET /], "+
		"login: {file: BASE/far/bare/login.json, key: token}}]", "")
	input.Packs[0].Name = "git"
	if _, err := compile.Compile(input); !errors.As(err, &refusal) || refusal.Line != 3 ||
		!strings.Contains(err.Error(), "which tenter opens") {
		t.Errorf("a login file in a repository that the pack git opens gave %v; want line 3 refused", err)
	}

	if err := os.Link(m.base+"/far/main/.git/config", m.base+"/project/copy"); err != nil {
		t.Fatal(err)
	}
	// A file put in over it leaves the file outside as it is.
	for _, files := range []string{"", "\nfiles: {BASE/far/main/.git/config: start.json}"} {
		input = m.input(t, "path: ..\nwrite: [.]"+files, "")
		input.Packs[0].Name = "git"
		if _, err := compile.Compile(input); !errors.As(err, &refusal) || !strings.Contains(err.Error(), "project/copy") {
			t.Errorf("a second name of a file that the pack git opens gave %v with %q; want it refused", err, files)
		}
	}
}

func TestLinesAreRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	const madeByAgent = "an agent could have made"
	const opensLogin = "with it the login file"
	const realLogin = "home/.example/login.json"
	// withLogin returns a line, and one below it for an address whose login lies in file.
	withLogin := func(line, file string) string {
		return line + "\nnetwork: [{address: api.example.com, via: API_URL, allow: [GET /], login: {file: " + file + ", key: token}}]"
	}
	userFolder := fmt.Sprintf("/run/user/%d", os.Getuid())
	tests := []struct {
		name string
		// tree is added to what every machine here has.
		tree   []string
		policy string
		// pack is written after a line that sets A to 2.
		pack string
		// onlyWrite is a folder in the machine, and own is a program there that tenter itself starts.
		onlyWrite, own string
		// unsearchable is a folder in the machine that can be listed, and not searched.
		unsearchable string
		// line is 0 when the error names no line.
		line   int
		reason string
	}{
		{name: "file under sockets", policy: "sockets: [~/open/file]", line: 2, reason: "sockets takes the folder"},
		{name: "own program", policy: "write: [., BASE/bin1]", own: "bin1/bwrap", line: 2, reason: "bwrap"},
		{name: "own program left out by --write", policy: "write: [., BASE/bin1]", onlyWrite: "project", own: "bin1/bwrap", line: 2, reason: "bwrap"},
		{name: "own program behind a link", policy: "write: [., BASE/bin2]", own: "bin2/bwrap", line: 2, reason: "bwrap"},
		{name: "folder of git", tree: []string{"bin1/git"}, policy: "write: [BASE/bin1]", own: "bin1/git", line: 2, reason: "bin1/git"},
		{name: "program of renew", policy: withLogin("write: [BASE/bin1]", "~/a, expires: b, renew: bwrap"),
			line: 2, reason: "to renew a login"},
		{name: "program of renew by its full path", policy: withLogin("write: [BASE/bin1]", "~/a, expires: b, renew: BASE/bin1/bwrap"),
			line: 2, reason: "to renew a login"},
		{name: "program of renew left out by --write", policy: withLogin("write: [., BASE/bin1]", "~/a, expires: b, renew: bwrap"),
			onlyWrite: "project", line: 2, reason: "to renew a login"},
		{name: "program of renew behind a link", policy: withLogin("write: [BASE/bin2]", "~/a, expires: b, renew: bwrap"),
			line: 2, reason: "to renew a login"},
		{name: "folder in _tenter", policy: "write:\n  - .\n  - ./_tenter/packs", line: 4, reason: "_tenter"},
		{name: "folder in _tenter through a link", policy: "write: [./linked]", line: 2, reason: "_tenter"},
		{name: "file in .tenter", policy: "read: [./.tenter/log]", line: 2, reason: ".tenter"},
		{name: "write through a dead link", policy: "write: [./dead]", line: 2, reason: "cannot be looked up"},
		{name: "--write outside the policy", policy: "write: [.]", onlyWrite: "home", reason: "--write"},
		{name: "--write in a locked folder", policy: "write: [.]", onlyWrite: "project/.git", reason: "--write"},
		{name: "two values", policy: "env: [A=1]\nread: [.]", line: 1, reason: "line 2 of policy"},

		{name: "link under write", policy: "write: [., ./way]", line: 2, reason: madeByAgent},
		{name: "link under read", policy: "write: [.]\nread: [./way/in]", line: 3, reason: madeByAgent},
		{name: "link that a * matches", policy: "write: [.]\nread: ['./w*']", line: 3, reason: madeByAgent},
		{name: "link under scripts", policy: "write: [.]\nscripts: [./way]", line: 3, reason: madeByAgent},
		{name: "link under commands", policy: "write: [BASE/bin2]\ncommands: [bwrap]", line: 3, reason: madeByAgent},
		{name: "link under files", policy: "write: [.]\nfiles: {./way/file: a}", line: 3, reason: madeByAgent},
		{name: "link in a folder that --write leaves out", policy: "write: [.]\nread: [./way]", onlyWrite: "project/real", line: 3, reason: madeByAgent},
		{name: "protected name is a link", tree: []string{"project/.vscode -> real"}, policy: "write: [.]", line: 2, reason: ".vscode is a link"},
		{name: "_tenter is a link", tree: []string{"cache/_tenter -> x"}, pack: "write: [BASE/cache]", line: 2, reason: "_tenter is a link"},
		{name: ".tenter is a link", tree: []string{"cache/.tenter -> x"}, pack: "write: [BASE/cache]", line: 2, reason: ".tenter is a link"},

		{name: "link in a folder that cannot be searched", tree: []string{"project/d/z.pem -> x"}, unsearchable: "project/d",
			policy: "write: [.]\nexclude: ['*.pem']", line: 3, reason: "cannot be looked up"},

		{name: "protected name by its full path", policy: "read: [.]\nwrite: [BASE/project/.idea/x]", line: 3, reason: ".idea"},
		{name: "protected name through a link", tree: []string{"home/tasks -> ../project/.idea"}, policy: "read: [.]\nwrite: [~/tasks]", line: 3, reason: ".idea"},
		{name: "* in a protected name by its full path", policy: "read: [.]\nwrite: ['BASE/project/.idea/*']", line: 3, reason: "leads to .idea"},
		{name: "* in a protected name in the home folder", tree: []string{"home/open/.vscode/x"},
			policy: "read: [~/open]\nwrite: ['~/open/.vscode/*']", line: 3, reason: "leads to .vscode"},
		{name: "* that matches nothing in a missing protected name", policy: "read: [.]\nwrite: ['BASE/project/.husky/*']",
			line: 3, reason: "leads to .husky"},
		{name: "* in a protected name through a link", tree: []string{"home/tasks -> ../project/.idea"},
			policy: "read: [.]\nwrite: ['~/tasks/*']", line: 3, reason: "leads to .idea"},
		{name: ".git through a link", tree: []string{"home/hooks -> ../project/.git"}, policy: "write: [~/hooks]", line: 2, reason: ".git"},
		{name: "* that matches nothing in .git through a link", tree: []string{"home/hooks -> ../project/.git"},
			policy: "write: ['~/hooks/*']", line: 2, reason: "lies in a .git"},

		{name: "refused /", policy: "read: [/]", line: 2, reason: "no line can name it"},
		{name: "refused /etc", policy: "write: [/etc]", line: 2, reason: "no line can name it"},
		{name: "refused /etc/hosts", policy: "read: [/etc/hosts]", line: 2, reason: "no line can name it"},
		{name: "refused /etc/gitconfig", policy: "read: [/etc/gitconfig]", line: 2, reason: "no line can name it"},
		{name: "refused /etc/tenter", policy: "read: [/etc/tenter]", line: 2, reason: "no line can name it"},
		{name: "refused /run", policy: "scripts: [/run]", line: 2, reason: "no line can name it"},
		{name: "refused /run/user", policy: "read: [/run/user]", line: 2, reason: "no line can name it"},
		{name: "refused user folder", policy: "read: [" + userFolder + "]", line: 2, reason: "no line can name it"},
		{name: "refused tenter in the user folder", policy: "read: [" + userFolder + "/tenter/x]", line: 2, reason: "no line can name it"},
		{name: "refused folder of the camp", policy: "read: [BASE/run/tenter/x]", line: 2, reason: "no line can name it"},
		{name: "refused in /run/tenter", policy: "read: [/run/tenter/x]", line: 2, reason: "no line can name it"},
		{name: "refused in /proc", policy: "read: [/proc/version]", line: 2, reason: "no line can name it"},
		{name: "refused /dev in a pack", pack: "write: [/dev]", policy: "read: [.]", line: 2, reason: "no line can name it"},
		{name: "refused /tmp under exclude", policy: "exclude: [/tmp]", line: 2, reason: "no line can name it"},
		{name: "refused by a *", policy: "read: ['/e*c']", line: 2, reason: "no line can name it"},
		{name: "refused through a link", tree: []string{"home/out -> /tmp"}, policy: "read: [~/out]", line: 2, reason: "no line can name it"},
		{name: "refused under files", policy: "files: {/etc/passwd: a}", line: 2, reason: "no line can name it"},

		{name: "closed file open by another name", tree: []string{"project/.env", "project/copy = project/.env"},
			policy: "write: [.]\nexclude: [.env]", line: 3, reason: "project/copy"},
		{name: "closed file open in .git", tree: []string{"project/.env", "project/.git/copy = project/.env"},
			policy: "read: [.]\nexclude: [.env]", line: 3, reason: ".git/copy"},
		{name: "file in a closed folder open by another name", tree: []string{"project/shut/in/s", "cache/s = project/shut/in/s"},
			policy: "write: [.]\nexclude: [./shut]", pack: "read: [BASE/cache]", line: 3, reason: "cache/s"},
		{name: "locked file open by another name", tree: []string{"project/.git/config", "project/copy = project/.git/config"},
			policy: "write: [.]", line: 2, reason: "project/copy"},
		{name: "closed file under a file put in open by another name",
			tree:   []string{"project/login.json", "project/copy = project/login.json"},
			policy: "write: [.]\nexclude: [login.json]\nfiles: {./login.json: a}", line: 3, reason: "project/copy"},
		{name: "file in a closed folder that only looks like git's objects",
			tree:   []string{"project/HEAD", "project/refs/", "project/objects/s", "project/copy = project/objects/s"},
			policy: "write: [.]\nexclude: [./objects]", line: 3, reason: "project/copy"},
		{name: "file in _tenter open by another name", tree: []string{"cache/policy = camp/_tenter/files/a"},
			policy: "read: [.]", pack: "write: [BASE/cache]", line: 2, reason: "cache/policy"},

		{name: "file put in _tenter", policy: "files: {./_tenter/x: a}", line: 2, reason: "_tenter"},
		{name: "file put in a .tenter", policy: "files: {./.tenter/log: a}", line: 2, reason: ".tenter"},
		{name: "file put in an open folder without one", policy: "write: [.]\nfiles: {./real/new: a}", line: 3, reason: "there is no file"},
		{name: "file put in the place of a folder", policy: "write: [.]\nfiles: {./real: a}", line: 3, reason: "not an ordinary file"},
		{name: "file put in that is not there", policy: "files: {~/new: gone}", line: 2, reason: "cannot be read"},
		{name: "two files for one place", policy: "files: {~/new: a}", pack: "files: {~/new: b}", line: 2, reason: "another file"},
		{name: "link under an equal second files line", policy: "write: [.]\nfiles: {BASE/home/open/file: a, ./way/file: a}",
			line: 3, reason: madeByAgent},
		{name: "file put in inside another", policy: "files: {~/new: a, ~/new/b: a}", line: 2, reason: "puts a file in as"},
		{name: "file put in where a folder is made", policy: "write: [~/made]\nfiles: {~/made: a}", line: 3, reason: "makes a folder"},

		{name: "line that opens a login file", tree: []string{realLogin},
			policy: withLogin("read: [~/.example/login.json]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "line that opens a folder above a login file", tree: []string{realLogin},
			policy: withLogin("write: [~/]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "line above a login file that is closed again", tree: []string{realLogin},
			policy: withLogin("read: [~/.example]\nexclude: [~/.example/login.json]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "line with a * for a login file in a closed folder", tree: []string{realLogin},
			policy: withLogin("read: ['~/.example/*']\nexclude: [~/.example]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "line above a login file that --write leaves out", tree: []string{"project/login.json"},
			policy: withLogin("write: [.]", "./login.json"), onlyWrite: "project/real", line: 2, reason: opensLogin},
		{name: "scripts beside a login file", tree: []string{realLogin},
			policy: withLogin("scripts: [~/.example]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "program that is a login file", tree: []string{"bin1/login"},
			policy: withLogin("commands: [login]", "BASE/bin1/login"), line: 2, reason: opensLogin},
		{name: "pack above a login file behind a link", tree: []string{"real/login.json", "home/.example -> ../real"},
			policy: withLogin("", "~/.example/login.json"), pack: "read: [BASE/real]", line: 2, reason: opensLogin},
		{name: "missing login file below an opened folder", tree: []string{"home/.example/"},
			policy: withLogin("read: [~/.example]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "scripts for the missing folder of a login file",
			policy: withLogin("scripts: [~/.example]", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "line with a * for a missing login file", tree: []string{"home/.example/"},
			policy: withLogin("read: ['~/.example/*']", "~/.example/login.json"), line: 2, reason: opensLogin},
		{name: "line for a missing login file", policy: withLogin("read: [~/.example/login.json]", "~/.example/login.json"),
			line: 2, reason: opensLogin},
		{name: "login file in _tenter", policy: withLogin("", "BASE/camp/_tenter/login.json"), line: 3, reason: "which tenter opens"},
		{name: "login file put in as it is", tree: []string{realLogin, "camp/_tenter/files/login -> ../../../home/.example/login.json"},
			policy: withLogin("files: {~/copy: login}", "~/.example/login.json"), line: 2, reason: "it is the login file"},
		{name: "login file with a second name", tree: []string{realLogin, "copy = " + realLogin},
			policy: withLogin("", "~/.example/login.json"), line: 3, reason: "second name"},
		{name: "login file that is a link", tree: []string{"real/login.json", realLogin + " -> ../../real/login.json"},
			policy: withLogin("", "~/.example/login.json"), line: 3, reason: "is a link"},
		{name: "login file that is a folder", tree: []string{realLogin + "/"},
			policy: withLogin("", "~/.example/login.json"), line: 3, reason: "not an ordinary file"},
		{name: "login file behind a link that an agent can replace",
			policy: withLogin("write: [.]", "./way/login.json"), line: 3, reason: madeByAgent},

		{name: "two sets of rules for one address", policy: withLogin("", "~/a"),
			pack: "network: [{address: api.example.com, via: API_URL, allow: [GET /]}]", line: 2, reason: "other rules"},
		{name: "line without rules beside an address with them", policy: withLogin("", "~/a"),
			pack: "network: [api.example.com]", line: 2, reason: "has rules"},
		{name: "two addresses for one variable", policy: withLogin("", "~/a"),
			pack: "network: [{address: other.example.com, via: API_URL, allow: [GET /]}]", line: 2, reason: "is set for api.example.com already"},
		{name: "one variable under via and trust", policy: withLogin("", "~/a"),
			pack: "network: [{address: other.example.com, trust: API_URL, allow: [GET /], login: {file: ~/a, key: b}}]",
			line: 2, reason: "is set for api.example.com already"},
		{name: "variable of an address under env", policy: withLogin("env: [API_URL]", "~/a"), line: 2, reason: "API_URL gets"},
		{name: "variable under trust and env", policy: "env: [FILE=/a]",
			pack: "network: [{address: other.example.com, trust: FILE, allow: [GET /], login: {file: ~/a, key: b}}]",
			line: 2, reason: "FILE gets"},
		{name: "false key without a login", policy: "files: {~/new: key}", line: 2, reason: "no address in this tent has a login"},
		{name: "address of an unknown variable", policy: withLogin("files: {~/new: url}", "~/a"), line: 2, reason: "${via:GONE_URL}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t, append([]string{"bin1/bwrap", "bin2/bwrap -> ../bin1/bwrap", "project/_tenter/packs/",
				"project/linked -> _tenter", "project/.tenter/log", "project/.git/", "project/dead -> gone/../real",
				"project/real/", "project/way -> ../home/open", "home/open/in/", "home/open/file", "project/.idea/x",
				"camp/_tenter/files/a", "camp/_tenter/packs/pack/b"}, tt.tree...)...)
			for name, content := range map[string]string{
				"packs/pack/b": "b", "files/key": "${false-key}", "files/url": "${via:GONE_URL}",
			} {
				if err := os.WriteFile(filepath.Join(m.base, "camp/_tenter", name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			input := m.input(t, "path: ..\n"+tt.policy, "env: [A=2]\n"+tt.pack)
			if tt.onlyWrite != "" {
				input.OnlyWrite = []string{filepath.Join(m.base, tt.onlyWrite)}
			}
			if tt.own != "" {
				input.OwnPrograms = []string{filepath.Join(m.base, tt.own)}
			}
			if tt.unsearchable != "" {
				folder := filepath.Join(m.base, tt.unsearchable)
				if err := os.Chmod(folder, 0o400); err != nil {
					t.Fatal(err)
				}
				// The folder's removal at the end needs the right again.
				t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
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

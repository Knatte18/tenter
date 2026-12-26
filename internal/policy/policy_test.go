// policy_test.go tests which policies and packs are refused and on which line, and what the others become.

package policy_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/policy"
)

// environment has the home folder /home/me and the variables SHARED, EMPTY, WORD and STAR.
func environment() policy.Environment {
	variables := map[string]string{"SHARED": "/data/", "EMPTY": "", "WORD": "docs", "STAR": "/data/*"}
	return policy.Environment{
		Home: "/home/me",
		Variable: func(name string) (string, bool) {
			value, set := variables[name]
			return value, set
		},
	}
}

// pathLines returns every path line in lines.
func pathLines(lines policy.Lines) []policy.PathLine {
	all := append([]policy.PathLine{}, lines.Write...)
	all = append(all, lines.Read...)
	all = append(all, lines.Exclude...)
	all = append(all, lines.Scripts...)
	for _, file := range lines.Files {
		all = append(all, file.Place)
	}
	return all
}

// readAndResolve reads content and resolves each of its path lines.
func readAndResolve(content string, asPack bool) error {
	var lines policy.Lines
	var toResolve []policy.PathLine
	if asPack {
		pack, err := policy.ReadPack("the-file", []byte(content))
		if err != nil {
			return err
		}
		lines = pack
	} else {
		read, err := policy.ReadPolicy("the-file", []byte(content))
		if err != nil {
			return err
		}
		lines = read.Lines
		toResolve = append(toResolve, read.Path)
	}
	for _, line := range append(toResolve, pathLines(lines)...) {
		if _, err := line.Resolve(environment()); err != nil {
			return err
		}
	}
	return nil
}

func TestWrongLinesAreRefusedWithFileAndLine(t *testing.T) {
	t.Parallel()
	const policyFile, packFile = false, true
	tests := []struct {
		name    string
		asPack  bool
		content string
		line    int
		reason  string
	}{
		{"unknown key", policyFile, "path: ..\nexlude: [.env]", 2, "exlude"},
		{"key given twice", policyFile, "path: ..\nread: [.]\nread: [.]", 3, "twice"},
		{"file given twice", policyFile, "path: ..\nfiles:\n  /a: a\n  /a: b", 4, "twice"},
		{"text for a list", policyFile, "path: ..\nwrite: .", 2, "list"},
		{"list for a text", policyFile, "path: [..]", 1, "path"},
		{"list in a list", policyFile, "path: ..\nread:\n  - .\n  - [.]", 4, "read"},
		{"nothing for a list", policyFile, "path: ..\nread:", 2, "list"},
		{"tilde alone", policyFile, "path: ..\nread: [~]", 2, "quotes"},
		{"file without a map", policyFile, "- path: ..", 1, "lines"},
		{"anchor and alias", policyFile, "path: ..\nread: &a [.]\nwrite: *a", 2, "anchor"},
		{"alias", policyFile, "path: ..\nread: [*pem]", 2, "pem"},
		{"tag", policyFile, "path: ..\nread: [!!binary Lg==]", 2, "tag"},
		{"zero byte", policyFile, "path: ..\nread: [\"/a\\0b\"]", 2, "zero"},
		{"second document", policyFile, "path: ..\n---\npath: ..", 2, "second document"},
		{"broken YAML", policyFile, "path: ..\nread: [.]\nwrite: \"", 3, "YAML"},
		{"key indented too far", policyFile, "# a\npath: ..\nread: [.]\n  write: [.]", 4, "YAML"},
		{"not UTF-8", policyFile, "path: ..\nread: [\"\xff\"]", 2, "YAML"},
		{"no path", policyFile, "read: [.]", 1, "path"},
		{"path as a bare name", policyFile, "path: webshop", 1, "webshop"},
		{"path with a star", policyFile, "path: ../*", 1, "*"},
		{"path from the start folder", policyFile, "path: /a/${folder-as-name}", 1, "folder-as-name"},

		{"missing variable", policyFile, "path: ..\nread: ['${env:MISSING}/prices']", 2, "MISSING"},
		{"empty variable", policyFile, "path: ..\nread: ['${env:EMPTY}/prices']", 2, "EMPTY"},
		{"variable without a full path", policyFile, "path: ..\nread: ['${env:WORD:-/a}']", 2, "WORD"},
		{"variable with a star", policyFile, "path: ..\nread: ['${env:STAR}']", 2, "STAR"},
		{"variable inside a path", policyFile, "path: ..\nread: ['/a/${env:SHARED}']", 2, "first"},
		{"variable grown to another name", policyFile, "path: ..\nread: ['${env:SHARED}x']", 2, "follow"},
		{"variable in a value", policyFile, "path: ..\nenv: ['A=${env:SHARED}']", 2, "paths"},
		{"unknown word", policyFile, "path: ..\nread: ['/a/${repository}']", 2, "${"},

		{"bare name under write", policyFile, "path: ..\nwrite: [docs]", 2, "./docs"},
		{"bare name under read", policyFile, "path: ..\nread: [.vscode]", 2, "bare"},
		{"name without ./", policyFile, "path: ..\nread: [docs/a]", 2, "./"},
		{"path that leads out", policyFile, "path: ..\nwrite: [./../other]", 2, ".."},
		{"another user's home", policyFile, "path: ..\nread: [~root/a]", 2, "~"},
		{"bare .git", policyFile, "path: ..\nwrite: [., .git]", 2, ".git"},
		{"path into a .git", policyFile, "path: ..\nwrite:\n  - .\n  - /srv/a/.git/hooks", 4, ".git"},
		{"default that is a .git", policyFile, "path: ..\nwrite: ['${env:MISSING:-/a/.git/}']", 2, ".git"},
		{"path into a protected name", policyFile, "path: ..\nwrite: [./.vscode/tasks.json]", 2, "bare name"},

		{"address with a login", policyFile, "path: ..\nnetwork:\n  - nrk.no\n  - address: a.example.com\n    login: {file: ~/a}", 4, "no logins"},
		{"address with rules in a pack", packFile, "network:\n  - address: a.example.com\n    allow: [GET /]", 2, "no logins"},
		{"false key", policyFile, "path: ..\nenv: ['KEY=${false-key}']", 2, "no logins"},
		{"address without a dot", policyFile, "path: ..\nnetwork: [com]", 2, "dot"},
		{"address that is a number", policyFile, "path: ..\nnetwork: [nrk.no, 127.1]", 2, "ends in a number"},
		{"address as a link", policyFile, "path: ..\nnetwork: ['https://nrk.no']", 2, "https"},
		{"port out of range", policyFile, "path: ..\nnetwork: ['nrk.no:65536']", 2, "port"},

		{"program as a path", policyFile, "path: ..\ncommands: [/usr/bin/go]", 2, "commands"},
		{"pack as a path", policyFile, "path: ..\npacks: [../go]", 2, "pack"},
		{"variable tenter sets", policyFile, "path: ..\nenv: [PATH=/a]", 2, "PATH"},
		{"file from elsewhere", policyFile, "path: ..\nfiles:\n  /etc/a: ../a", 3, "../a"},

		{"path in a pack", packFile, "read: [/a]\npath: ..", 2, "path"},
		{"pack in a pack", packFile, "packs: [go]", 1, "packs"},
		{"relative path in a pack", packFile, "read: [./a]", 1, "relative"},
		{"protected name in a pack", packFile, "write: [.vscode]", 1, "protects"},
		{"every address in a pack", packFile, "network: all", 1, "every address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := readAndResolve(tt.content, tt.asPack)
			var refusal *policy.LineError
			if !errors.As(err, &refusal) {
				t.Fatalf("error = %v; want a LineError", err)
			}
			if want := (policy.Position{File: "the-file", Line: tt.line}); refusal.Position != want {
				t.Errorf("position = %v; want %v (%v)", refusal.Position, want, err)
			}
			if !strings.Contains(refusal.Reason, tt.reason) {
				t.Errorf("reason = %q; want it to name %q", refusal.Reason, tt.reason)
			}
		})
	}
}

func TestPolicyBecomesTypedLines(t *testing.T) {
	t.Parallel()
	content := `path: ${env:MISSING:-..}
packs: [go, my-pack]
write: [., .vscode, ~/.claude]
read:
  - ${env:SHARED}/prices
  - "${env:EMPTY:-~/shared}/prices"
exclude: [.env, "*.pem", private/, ./a//b/]
scripts: [./scripts]
commands: [git, "[", true]
network: [NRK.no, "example.com:8443"]
env: [EDITOR, "A=b=${folder-as-name}"]
files:
  ~/.example/login.json: login/a.json
`
	at := func(line int) policy.Position { return policy.Position{File: "policy.yaml", Line: line} }
	read, err := policy.ReadPolicy("policy.yaml", []byte(content))
	if err != nil {
		t.Fatal(err)
	}

	var paths []policy.Path
	var pathPositions []policy.Position
	for _, line := range append([]policy.PathLine{read.Path}, pathLines(read.Lines)...) {
		path, err := line.Resolve(environment())
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
		pathPositions = append(pathPositions, line.Position)
	}
	wantPaths := []policy.Path{
		{Form: policy.Relative, Text: ".."},
		{Form: policy.Relative, Text: "."},
		{Form: policy.Bare, Text: ".vscode"},
		{Form: policy.Full, Text: "/home/me/.claude"},
		{Form: policy.Full, Text: "/data/prices"},
		{Form: policy.Full, Text: "/home/me/shared/prices"},
		{Form: policy.Bare, Text: ".env"},
		{Form: policy.Bare, Text: "*.pem"},
		{Form: policy.Bare, Text: "private", Folder: true},
		{Form: policy.Relative, Text: "a/b", Folder: true},
		{Form: policy.Relative, Text: "scripts"},
		{Form: policy.Full, Text: "/home/me/.example/login.json"},
	}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Errorf("paths = %+v; want %+v", paths, wantPaths)
	}
	wantPositions := []policy.Position{at(1), at(3), at(3), at(3), at(5), at(6), at(7), at(7), at(7), at(7), at(8), at(13)}
	if !reflect.DeepEqual(pathPositions, wantPositions) {
		t.Errorf("positions = %v; want %v", pathPositions, wantPositions)
	}

	if want := []policy.Name{{at(2), "go"}, {at(2), "my-pack"}}; !reflect.DeepEqual(read.Packs, want) {
		t.Errorf("Packs = %v; want %v", read.Packs, want)
	}
	if want := []policy.Name{{at(9), "git"}, {at(9), "["}, {at(9), "true"}}; !reflect.DeepEqual(read.Commands, want) {
		t.Errorf("Commands = %v; want %v", read.Commands, want)
	}
	if want := []policy.Address{{at(10), "nrk.no", 443}, {at(10), "example.com", 8443}}; !reflect.DeepEqual(read.Network, want) {
		t.Errorf("Network = %v; want %v", read.Network, want)
	}
	wantEnv := []policy.Variable{
		{Position: at(11), Name: "EDITOR"},
		{Position: at(11), Name: "A", Value: "b=${folder-as-name}", HasValue: true},
	}
	if !reflect.DeepEqual(read.Env, wantEnv) {
		t.Errorf("Env = %+v; want %+v", read.Env, wantEnv)
	}
	if source := read.Files[0].Source; source != "login/a.json" {
		t.Errorf("Source = %q; want login/a.json", source)
	}

	open, err := policy.ReadPolicy("policy.yaml", []byte("path: /a\nnetwork: all"))
	if err != nil {
		t.Fatal(err)
	}
	if open.EveryAddress == nil || *open.EveryAddress != at(2) {
		t.Errorf("EveryAddress = %v; want %v", open.EveryAddress, at(2))
	}
}

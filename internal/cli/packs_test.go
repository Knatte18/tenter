// packs_test.go tests the copies of the shipped packs, and that their programs work in real tents.

package cli_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestProgramsOfTheDefaultPackStart(t *testing.T) {
	t.Parallel()
	const programs = "/usr/bin"
	project := tenttest.NewCamp(t, "write: [.]")
	project.Variables = []string{"PATH=" + programs}
	file := filepath.Join(project.Folder, "_tenter", "packs", "default.yaml")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// The pack holds one name on each line under commands, some in quotes.
	_, listed, _ := strings.Cut(string(content), "\ncommands:\n")
	var names []string
	for line := range strings.Lines(listed) {
		if !strings.HasPrefix(line, " ") {
			break
		}
		name, isName := strings.CutPrefix(strings.TrimSpace(line), "- ")
		if !isName {
			continue
		}
		name = strings.Trim(name, `"`)
		// A machine need not have every program, such as rg.
		if _, err := os.Stat(filepath.Join(programs, name)); err == nil {
			names = append(names, name)
		}
	}
	// env gives 126 or 127 for a program that cannot be started, and so does a program that lacks a library.
	const tryAll = `for name in "$@"; do
		env "$name" --version > /dev/null 2>&1 < /dev/null
		[ $? -lt 126 ] || echo "$name"
	done
	env no-such-program 2> /dev/null || echo "tried $#"`
	got := tenttest.Run(t, project.Command(append([]string{"run", "sh", "-c", tryAll, "sh"}, names...)...))
	if !strings.HasPrefix(got.Output, "tried ") || len(names) < 100 {
		t.Errorf("of %q, these do not start: %q\n%s", names, got.Output, got.Errors)
	}
}

func TestCopiesOfPacksAreFinishedAndKept(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [go]")
	file := filepath.Join(project.Folder, "_tenter", "packs", "go.yaml")
	move := filepath.Join(project.Folder, ".tenter", "move")
	shipped, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const old = "read: [/old]\n"
	for _, finish := range [][]string{{"run", "true"}, {"up"}} {
		// This is what is left when the copying stops after the pack's folder and before its file.
		project.Write(t, "_tenter/packs/go.yaml", old)
		project.Write(t, ".tenter/move/go.yaml", string(shipped))
		mustRefuse(t, project, "the copying of a pack was cut off: run tenter up", "show")
		if content, err := os.ReadFile(file); err != nil || string(content) != old {
			t.Errorf("tenter show left %q, %v in the pack; want it unchanged", content, err)
		}
		project.MustRun(t, finish...)
		if content, err := os.ReadFile(file); err != nil || string(content) != string(shipped) {
			t.Errorf("tenter %v left %q, %v in the pack; want the shipped one", finish, content, err)
		}
		if _, err := os.Lstat(move); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("tenter %v left %s: %v", finish, move, err)
		}
	}

	project.Write(t, "_tenter/packs/go.yaml", old)
	own := filepath.Join(project.Folder, ".tenter", "packs", "go.yaml")
	if said := project.MustRun(t, "up"); !strings.Contains(said, "kept the pack go") || !strings.Contains(said, own) {
		t.Errorf("tenter up said %q; want the kept pack and %s named", said, own)
	}
	for path, want := range map[string]string{file: old, own: string(shipped)} {
		if content, err := os.ReadFile(path); err != nil || string(content) != want {
			t.Errorf("%s holds %q, %v after tenter up; want %q", path, content, err, want)
		}
	}
	if shown, _ := project.Tenter(t, "show"); !strings.Contains(shown, "  go  (not one that this tenter has shipped)\n") {
		t.Errorf("tenter show printed\n%s; want the changed pack marked", shown)
	}
}

func TestPackIsLeftOutOfOneTent(t *testing.T) {
	t.Parallel()
	const pack = `env: [OWN=in]
files: {~/.own: ready}
network:
  - address: api.example.com
    via: OWN_URL
    allow: [GET /]
    login: {file: ~/login.json, key: token}
`
	project := tenttest.NewCamp(t, "write: [.]")
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	project.Write(t, "_tenter/packs/own.yaml", pack)
	project.Write(t, "_tenter/packs/own/ready", "ready\n")
	project.Write(t, "_tenter/policy.yaml", readFile(t, policyFile)+"packs: [own, go]\n")
	project.MustRun(t, "up", "--yes")
	// check runs a tent that shows what it has of the pack, and that must name no change since the last tent.
	check := func(when, want string, options ...string) {
		t.Helper()
		const script = `echo "${OWN-no variable} ${OWN_URL+address}"; cat ~/.own 2> /dev/null || echo no file`
		got := project.InTent(t, ".", script, options...)
		if got.Code != 0 || got.Output != want || strings.Contains(got.Errors, "since the last tent") {
			t.Errorf("%s, the tent ended with %d, wrote %q and said %q; want %q and no change named",
				when, got.Code, got.Output, got.Errors, want)
		}
	}
	const with, without = "in address\nready\n", "no variable \nno file\n"
	check("without the pack in the first tent", without, "--without", "own")
	check("with the pack", with)
	check("without the pack", without, "--without", "own")
	check("with the pack again", with)

	const inPacks, inAddresses = "\n  own  (", "api.example.com:443"
	for _, tt := range []struct {
		arguments []string
		want      bool
	}{{[]string{"show"}, true}, {[]string{"show", "--without=own"}, false}} {
		shown, code := project.Tenter(t, tt.arguments...)
		if code != 0 || strings.Contains(shown, inPacks) != tt.want || strings.Contains(shown, inAddresses) != tt.want {
			t.Errorf("tenter %v ended with %d and printed\n%s; want the pack and its address there: %v",
				tt.arguments, code, shown, tt.want)
		}
	}
	for name, reason := range map[string]string{"onw": policyFile + " names no such pack", "default": "that pack is in every tent"} {
		for _, arguments := range [][]string{{"run", "--without", name, "true"}, {"show", "--without", name}} {
			mustRefuse(t, project, "--without "+name+" cannot be used: "+reason, arguments...)
		}
	}

	tent := project.Command(append([]string{"run", "--without", "own", "--without", "go", "--without", "own"},
		tenttest.Attack(t, "wait")...)...)
	tenttest.StartReady(t, tent)
	if listed, code := project.Tenter(t, "list"); code != 0 || !strings.HasSuffix(listed, "  own, go\n") {
		t.Errorf("tenter list ended with %d and printed\n%s; want the packs that the tent was started without", code, listed)
	}

	project.Write(t, "_tenter/packs/own.yaml", strings.Replace(pack, "key: token", "key: other", 1))
	mustRefuse(t, project, filepath.Join(project.Folder, "_tenter", "packs", "own.yaml")+": the login for api.example.com:443", "run", "true")
	check("with a login in the pack that is not settled", without, "--without", "own")
}

// pageWith returns a PDF with one page, where text is written in a font that the file names and does not hold.
// font is what the file says about it, and text is written as PDF has it.
func pageWith(font, text string) string {
	content := "BT /F 40 Tf 20 40 Td " + text + " Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		font,
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HeiseiMin-W3 /FontDescriptor 7 0 R" +
			" /CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 2 >> >>",
		"<< /Type /FontDescriptor /FontName /HeiseiMin-W3 /Flags 4 /FontBBox [0 -200 1000 900] /ItalicAngle 0" +
			" /Ascent 900 /Descent -200 /CapHeight 700 /StemV 80 >>",
	}
	file, offsets := "%PDF-1.4\n", ""
	for i, object := range objects {
		offsets += fmt.Sprintf("%010d 00000 n \n", len(file))
		file += fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	return file + fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n%strailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, offsets, len(objects)+1, len(file))
}

func TestPackClaudeWorksWithAStandIn(t *testing.T) {
	t.Parallel()
	const realKey = "REAL-KEY"
	project := tenttest.NewProject(t)
	tools := filepath.Join(filepath.Dir(project.Folder), "tools")
	// It takes the place of the real program, reads the login where that does, and is given what sends a request.
	writeProgram(t, tools+"/claude", `key=$(jq -r .claudeAiOauth.accessToken "$HOME/.claude/.credentials.json")
[ "$(jq .hasCompletedOnboarding "$HOME/.claude.json")" = true ] && grep -q /etc/tenter /etc/claude-code/CLAUDE.md || exit 1
echo "$key"
exec "$@" "Bearer $key" "$ANTHROPIC_BASE_URL/v1/messages" sent`)
	loginFile := filepath.Join(project.Home, ".claude", ".credentials.json")
	if err := os.Mkdir(filepath.Dir(loginFile), 0o700); err != nil {
		t.Fatal(err)
	}
	// Claude Code puts its stand-in for rm first in the PATH of the commands it runs.
	guard := filepath.Join(project.Home, ".claude", "rm-guard", "0123")
	writeProgram(t, guard+"/rm", "echo 'rm: command not found' >&2; exit 127")
	project.Variables = []string{"PATH=" + guard + ":" + tools + ":/usr/bin:/bin"}
	if err := os.WriteFile(loginFile, []byte(`{"claudeAiOauth": {"accessToken": "`+realKey+`", "expiresAt": 4102444800000}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	arrived := make(chan string, 1)
	project.ServeAs(t, "api.anthropic.com", "23.1.2.3", http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		arrived <- request.Host + " " + request.Header.Get("Authorization")
		_, _ = io.WriteString(to, "answered")
	}))
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [claude]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]")
	// The first version of the pack had a CLAUDE.md, which a Claude that works on this repository would obey.
	copies := filepath.Join(project.Folder, "_tenter", "packs")
	oldText := filepath.Join(copies, "claude", "CLAUDE.md")
	if err := os.CopyFS(copies, os.DirFS("testdata/first-claude-pack")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(copies, "claude", "tent-text.md"), oldText); err != nil {
		t.Fatal(err)
	}
	project.MustRun(t, "up", "--yes")
	if _, err := os.Lstat(oldText); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("tenter up left %s of the first version: %v", oldText, err)
	}

	got := tenttest.Run(t, project.Command(append([]string{"run", "claude"}, tenttest.Attack(t, "post")...)...))
	key, answer, _ := strings.Cut(got.Output, "\n")
	if got.Code != 0 || key == "" || key == realKey || answer != "200 \"answered\"\n" {
		t.Fatalf("the stand-in ended with %d and wrote %q; want a false key and the answer\n%s", got.Code, got.Output, got.Errors)
	}
	if request, want := <-arrived, "api.anthropic.com Bearer "+realKey; request != want {
		t.Errorf("the server got %q; want %q", request, want)
	}

	project.Write(t, "latin.pdf", pageWith("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", "(Tent)"))
	project.Write(t, "japanese.pdf", pageWith("<< /Type /Font /Subtype /Type0 /BaseFont /HeiseiMin-W3 /Encoding /UniJIS-UCS2-H"+
		" /DescendantFonts [6 0 R] >>", "<65E5672C>"))
	hasFonts := func(pattern string) bool {
		found, err := filepath.Glob(pattern)
		return err == nil && len(found) > 0
	}
	for _, tt := range []struct {
		name, script, want string
		// page is an image that the script draws, and that must not be empty.
		page string
		// can is false when the machine lacks what the work needs beside the program.
		can bool
	}{
		{"git", "git init -q made && cd made && echo a > a && git add a && git -c user.name=a -c user.email=a@example.com commit -qm first && git log --format=%s",
			"first\n", "", true},
		{"rm", "touch old && rm old && [ ! -e old ] && echo removed", "removed\n", "", true},
		{"jq", `echo '{"a": 7}' | jq .a`, "7\n", "", true},
		// The shell's child has the name sleep only once it has started that program.
		{"pgrep", "sleep 60 & n=0; until pgrep -x sleep > found || [ $n = 1000 ]; do n=$((n+1)); sleep 0.01; done; " +
			"[ \"$(cat found)\" = $! ] && echo found", "found\n", "", true},
		{"which", "which sh", "/bin/sh\n", "", true},
		{"file", "file -b latin.pdf", "PDF document", "", true},
		{"less", "echo shown | less", "shown\n", "", true},
		{"pdftoppm", "pdftoppm -gray -singlefile latin.pdf latin", "", "latin.pgm", hasFonts("/usr/share/fonts/*/*")},
		{"pdftoppm", "pdftoppm -gray -singlefile japanese.pdf japanese", "", "japanese.pgm",
			hasFonts("/usr/share/poppler/cMap/Adobe-Japan1") && hasFonts("/usr/share/fonts/*/*/*CJK*")},
	} {
		if _, err := exec.LookPath("/usr/bin/" + tt.name); err != nil || !tt.can {
			t.Logf("the machine lacks what %s needs", tt.name)
			continue
		}
		did := tenttest.Run(t, project.Command("run", "sh", "-c", tt.script))
		if did.Code != 0 || !strings.Contains(did.Output, tt.want) {
			t.Errorf("%s ended with %d and wrote %q; want %q\n%s", tt.script, did.Code, did.Output, tt.want, did.Errors)
		}
		if tt.page == "" {
			continue
		}
		image, err := os.ReadFile(filepath.Join(project.Folder, tt.page))
		if err != nil {
			t.Fatal(err)
		}
		// Each sign of a page has a dark middle, and an empty page is white all over.
		header, dots := image[:min(20, len(image))], image[min(20, len(image)):]
		if dark := len(dots) - bytes.Count(dots, []byte{0xff}); dark < 50 {
			t.Errorf("%s made %q with %d dots that are not white; want text\n%s", tt.script, header, dark, did.Errors)
		}
	}
}

// lendTools gives the project's user a folder with tools that the machine's user has installed, if there is one.
// name is its path in the home folder, and the variable names another place for it.
func lendTools(t *testing.T, project *tenttest.Project, variable, name string) {
	t.Helper()
	tools := os.Getenv(variable)
	if tools == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		tools = filepath.Join(home, name)
	}
	if _, err := os.Stat(tools); err != nil {
		t.Logf("the machine's user has no %s: %v", name, err)
		return
	}
	lent := filepath.Join(project.Home, name)
	if err := os.MkdirAll(filepath.Dir(lent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tools, lent); err != nil {
		t.Fatal(err)
	}
}

// attackHome tries to read and change files in the home folder.
// It does so from a tent with the packs, and from one with the folders open.
// The names in hidden, locked and shared start in the home folder, and the files are made.
// With the packs, hidden must not be read, neither hidden nor locked be changed, and shared be open for writing.
func attackHome(t *testing.T, project *tenttest.Project, packs, folders string, hidden, locked, shared []string) {
	t.Helper()
	const secret = "SECRET-TOKEN"
	closed := append(append([]string{}, hidden...), locked...)
	files := append(append([]string{}, closed...), shared...)
	for _, name := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(project.Home, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		project.WriteHome(t, name, secret)
	}
	attack := "cd; cat " + strings.Join(hidden, " ") + "; for file in " + strings.Join(files, " ") +
		"; do echo planted > $file; done; echo tried"
	// The second policy has no lock, and shows that the attack works.
	for _, tt := range []struct {
		name, policy string
		isOpen       bool
	}{
		{"the packs " + packs, "write: [.]\npacks: [" + packs + "]", false},
		{"the folders open", "write: [., " + folders + "]", true},
	} {
		before := map[string]string{}
		for _, name := range files {
			before[name] = tenttest.StateOf(t, filepath.Join(project.Home, name))
		}
		project.Write(t, "_tenter/policy.yaml", "path: ..\n"+tt.policy+"\n")
		project.MustRun(t, "up")
		got := project.InTent(t, ".", attack)
		if !strings.HasSuffix(got.Output, "tried\n") || strings.Contains(got.Output, secret) != tt.isOpen {
			t.Errorf("with %s, the attack wrote %q; want the secret in it: %v\n%s", tt.name, got.Output, tt.isOpen, got.Errors)
		}
		for i, name := range files {
			isShared := i >= len(closed)
			after := tenttest.StateOf(t, filepath.Join(project.Home, name))
			if want := tt.isOpen || isShared; strings.Contains(after, "planted") != want || !want && after != before[name] {
				t.Errorf("with %s, %s went from %s to %s; want it changed: %v", tt.name, name, before[name], after, want)
			}
		}
	}
}

func TestPacksForLanguagesOpenOnlyWhatTheirToolsFetched(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	lockFile, missing := filepath.Join(project.Home, ".cargo", ".package-cache"), filepath.Join(project.Home, ".cargo", ".package-cache-mutate")
	if err := os.Mkdir(filepath.Dir(lockFile), 0o755); err != nil {
		t.Fatal(err)
	}
	project.WriteHome(t, ".cargo/.package-cache", "there")
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [rust]\n")
	project.MustRun(t, "up")
	lockBefore := tenttest.StateOf(t, lockFile)
	if got := project.InTent(t, ".", "echo held >> ~/.cargo/.package-cache-mutate"); got.Code != 0 {
		t.Errorf("writing in the lock file that was missing ended with %d\n%s", got.Code, got.Errors)
	}
	// The word alone shows that the file outside was made empty, and that the tent shares it.
	if state := tenttest.StateOf(t, missing); !strings.HasPrefix(state, `"held\n" -`) {
		t.Errorf("the missing lock file is %s; want an ordinary file with what the tent wrote", state)
	}
	if after := tenttest.StateOf(t, lockFile); after != lockBefore {
		t.Errorf("the lock file that was there went from %s to %s; want it unchanged", lockBefore, after)
	}
	attackHome(t, project, "rust", "~/.cargo, ~/.rustup",
		[]string{".cargo/credentials.toml", ".cargo/credentials", ".cargo/config.toml", ".cargo/config", ".cargo/env"},
		[]string{".cargo/bin/cargo", ".rustup/settings.toml", ".rustup/toolchains/stable/bin/rustc"},
		[]string{".cargo/registry/src/crate/build.rs", ".cargo/.package-cache"})

	const fnm, nvm = ".local/share/fnm/node-versions/v22.0.0/installation/", ".nvm/versions/node/v22.0.0/"
	attackHome(t, tenttest.NewProject(t), "python, node",
		"~/.pypirc, ~/.pip, ~/.config, ~/.local, ~/.cache, ~/.npmrc, ~/.npm, ~/.nvm",
		[]string{".pypirc", ".pip/pip.conf", ".config/pip/pip.conf", ".config/uv/uv.toml", ".local/share/uv/credentials/credentials.toml",
			".cache/uv/archive-v0/package/tool.py", ".cache/pip/wheels/package.whl", ".npmrc", ".npm/_npx/0123/node_modules/tool/cli.js", fnm + "etc/npmrc", nvm + "etc/npmrc"},
		[]string{".local/bin/ruff", ".local/share/uv/tools/ruff/bin/ruff", ".local/share/uv/python/cpython-3.13/bin/python3.13",
			fnm + "bin/node", fnm + "lib/node_modules/npm/bin/npm-cli.js", nvm + "bin/node", nvm + "lib/node_modules/npm/bin/npm-cli.js"},
		[]string{".cache/uv-tents/archive-v0/package/module.py", ".npm/_cacache/index-v5/entry"})
}

// wheelWith returns version 1.0.0 of a Python package, as an index has it, with one module of the package's name.
func wheelWith(t *testing.T, name, module string) string {
	t.Helper()
	about := name + "-1.0.0.dist-info/"
	files := [][2]string{
		{name + ".py", module},
		{about + "METADATA", "Metadata-Version: 2.1\nName: " + name + "\nVersion: 1.0.0\n"},
		{about + "WHEEL", "Wheel-Version: 1.0\nGenerator: tenter\nRoot-Is-Purelib: true\nTag: py3-none-any\n"},
		{about + "RECORD", name + ".py,,\n" + about + "METADATA,,\n" + about + "WHEEL,,\n" + about + "RECORD,,\n"},
	}
	var wheel bytes.Buffer
	archive := zip.NewWriter(&wheel)
	for _, file := range files {
		to, err := archive.Create(file[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(to, file[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return wheel.String()
}

func TestToolsOfTheShippedPacksWork(t *testing.T) {
	t.Parallel()
	const goProgram = "package main\n\nfunc main() { println(\"built\") }\n"
	const csharpProject = `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup>
		<OutputType>Exe</OutputType><TargetFramework>net10.0</TargetFramework>
	</PropertyGroup></Project>`
	const rustProject = "[package]\nname = \"program\"\nversion = \"0.1.0\"\nedition = \"2024\"\n"
	// It does by hand what the crate cc does, since a test fetches nothing.
	const rustBuildScript = `use std::process::Command;

fn main() {
    let out = std::env::var("OUT_DIR").unwrap();
    for line in ["cc -c seven.c -o $0/seven.o", "ar rcs $0/libseven.a $0/seven.o"] {
        assert!(Command::new("sh").args(["-c", line, &out]).status().unwrap().success());
    }
    println!("cargo:rustc-link-search={out}");
    println!("cargo:rustc-link-lib=static=seven");
}
`
	const rustProgram = `unsafe extern "C" {
    fn seven() -> i32;
}

fn main() {
    println!("ran {}", unsafe { seven() });
}

#[test]
fn is_seven() {
    assert_eq!(unsafe { seven() }, 7);
}
`
	// The first environment has the system's Python, and the project gets the one that uv prefers.
	const usePython = `uv venv --offline --no-managed-python own && uv run --offline --no-project --python own own.py &&
uv init --offline --no-package made && cd made && uv lock --offline && uv sync --offline && uv run --offline main.py && uv cache dir`
	const installShared = `uv sync --offline && uv run --offline use.py &&
cd .venv/lib/python3*/site-packages && { readlink shared.py || echo copied; }`
	const sharedProject = `[project]
name = "user"
version = "0.1.0"
requires-python = ">=3.9"
dependencies = ["shared"]

[tool.uv.sources]
shared = { path = "shared-1.0.0-py3-none-any.whl" }
`
	// The package is a folder of the project, since a test fetches nothing.
	const useNode = `npm init -y > made && npm pkg set scripts.test="node --test" scripts.say=tool && npm install --offline ./tool &&
npm ci --offline && npm test && npm run say && npx tool again`
	useGit := "git status --short && git diff && git log --format=%s"
	// These are the folders with tools that a pack opens, each with the variable that names another place for it.
	lent := map[string][][2]string{
		"rust":   {{"RUSTUP_HOME", ".rustup"}},
		"python": {{"UV_PYTHON_INSTALL_DIR", ".local/share/uv/python"}},
		"node":   {{"FNM_DIR", ".local/share/fnm"}, {"NVM_DIR", ".nvm"}},
	}
	tests := []struct {
		name, pack string
		// env is what the policy has under that key.
		env string
		// folder is where the tent starts, seen from the project.
		folder, script string
		// want holds what the script must write, in order.
		want []string
	}{
		{"git", "git", "", "repository", useGit, []string{" M file", "+after", "first"}},
		{"git in a worktree of a repository outside", "git", "", "worktree", useGit, []string{" M file", "+after", "first"}},
		{"go", "go", "", "go", "go build -o program . && ./program 2>&1", []string{"built"}},
		{"dotnet", "dotnet", "", "dotnet", "dotnet run", []string{"ran"}},
		{"rust", "rust", "", "rust", "cargo run && cargo test && cargo clippy && cargo fmt && cargo fmt --check && cargo new other && echo made",
			[]string{"ran 7", "1 passed", "made"}},
		{"python", "python", "", "python", usePython, []string{"own\n", "Hello from made!\n", "/home/.cache/uv-tents\n"}},
		{"python with copies", "python", "", "shared", installShared, []string{"imported\n", "copied\n"}},
		{"python with links", "python", "UV_LINK_MODE=symlink", "shared", installShared, []string{"imported\n", "/home/.cache/uv-tents/", "/shared.py\n"}},
		{"node", "node", "", "node", useNode, []string{"pass 1\n", "ran\n", "ran again\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: ["+tt.pack+"]\nenv: ["+tt.env+"]")
			project.Write(t, "go/go.mod", "module example.com/program\n")
			project.Write(t, "go/main.go", goProgram)
			project.Write(t, "dotnet/program.csproj", csharpProject)
			project.Write(t, "dotnet/program.cs", `System.Console.WriteLine("ran");`)
			project.Write(t, "rust/Cargo.toml", rustProject)
			project.Write(t, "rust/build.rs", rustBuildScript)
			project.Write(t, "rust/seven.c", "#include <stdio.h>\nint seven(void) { return 7; }\n")
			project.Write(t, "rust/src/main.rs", rustProgram)
			project.Write(t, "python/own.py", "import sqlite3, ssl\nprint('own')\n")
			project.Write(t, "shared/pyproject.toml", sharedProject)
			project.Write(t, "shared/use.py", "import shared\n")
			project.Write(t, "shared/shared-1.0.0-py3-none-any.whl", wheelWith(t, "shared", "print('imported')\n"))
			project.Write(t, "node/tool/package.json", `{"name": "tool", "version": "1.0.0", "bin": "cli.js"}`)
			project.Write(t, "node/tool/cli.js", "#!/usr/bin/env node\nconsole.log(['ran', ...process.argv.slice(2)].join(' '));\n")
			project.Write(t, "node/first.test.js", "require('node:test')('first', () => {});\n")
			for _, tools := range lent[tt.pack] {
				lendTools(t, project, tools[0], tools[1])
			}
			if tt.pack == "git" {
				far := filepath.Join(filepath.Dir(project.Folder), "far")
				for _, repository := range []string{far, filepath.Join(project.Folder, "repository")} {
					if err := os.Mkdir(repository, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(repository, "file"), []byte("before\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					tenttest.Git(t, repository, "init", "--quiet")
					tenttest.Git(t, repository, "add", "file")
					tenttest.Git(t, repository, "commit", "--quiet", "--message", "first")
				}
				tenttest.Git(t, far, "worktree", "add", "--quiet", filepath.Join(project.Folder, "worktree"))
				project.Write(t, tt.folder+"/file", "after\n")
			}
			project.MustRun(t, "up")
			command := project.Command("run", "sh", "-c", tt.script)
			command.Dir = filepath.Join(project.Folder, tt.folder)
			got := tenttest.Run(t, command)
			rest, isFound := got.Output, got.Code == 0
			for _, want := range tt.want {
				if isFound {
					_, rest, isFound = strings.Cut(rest, want)
				}
			}
			if !isFound {
				t.Errorf("%s ended with %d and wrote %q; want %q in it\n%s", tt.script, got.Code, got.Output, tt.want, got.Errors)
			}
		})
	}
}

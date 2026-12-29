// pattern_test.go reads the imports of every Go package, the source of the program in Rust, the names of the examples,
// and the direct libraries in Go and in Rust.

package pattern_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	// top is the top folder of the repository, seen from this package.
	top   = "../.."
	cobra = "github.com/spf13/cobra"
)

// sourceFile is one Go file of the repository.
type sourceFile struct {
	// name and folder are paths seen from the top folder.
	name, folder string
	isTest       bool
	// paths holds the path of every import.
	paths []string
}

// readSource returns every Go file of the repository, but for those in folders that the go command passes over.
// It passes over the folder that Cargo builds in too.
func readSource(t *testing.T) []sourceFile {
	t.Helper()
	var files []sourceFile
	err := filepath.WalkDir(top, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			isHidden := strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_")
			// Cargo removes folders in its own while it builds, and the walk would fail on one that goes away.
			isBuilt := name == filepath.Join(top, "target")
			if name != top && (isHidden || isBuilt || entry.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(name) != ".go" {
			return nil
		}
		syntax, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		seen, err := filepath.Rel(top, name)
		if err != nil {
			return err
		}
		file := sourceFile{name: seen, folder: filepath.Dir(seen), isTest: strings.HasSuffix(seen, "_test.go")}
		for _, one := range syntax.Imports {
			imported, err := strconv.Unquote(one.Path.Value)
			if err != nil {
				return err
			}
			file.paths = append(file.paths, imported)
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// readFile returns the text of the file at name, which is a path seen from the top folder.
func readFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(top, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// rustFiles returns the path of each Rust file in folder and below it. All paths are seen from the top folder.
func rustFiles(t *testing.T, folder string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(filepath.Join(top, folder), func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(name) != ".rs" {
			return err
		}
		seen, err := filepath.Rel(top, name)
		names = append(names, seen)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// textOrComment matches a string, a character or a comment of Rust. Only a comment begins with a slash.
var textOrComment = regexp.MustCompile(`(?s)"(?:\\.|[^"\\])*"|'(?:\\.[^']*|[^'\\])'|//[^\n]*|/\*.*?\*/`)

// rustModules returns the text of each file in rust/src without its comments, by its path.
func rustModules(t *testing.T) map[string]string {
	t.Helper()
	texts := map[string]string{}
	for _, name := range rustFiles(t, "rust/src") {
		texts[name] = textOrComment.ReplaceAllStringFunc(readFile(t, name), func(found string) string {
			if strings.HasPrefix(found, "/") {
				return ""
			}
			return found
		})
	}
	return texts
}

var (
	// declaredModule matches a line that declares a module in a file of its own.
	declaredModule = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+(\w+)\s*;`)
	// fromAbove matches the start of a path that begins at the crate or above the module it stands in.
	fromAbove = regexp.MustCompile(`\b(crate|super(?:::super)*)::`)
	firstName = regexp.MustCompile(`^\s*(\w+)`)
)

// firstNames returns the first name of the path that text begins with, or of each path in the braces it begins with.
func firstNames(text string) []string {
	var names []string
	addName := func(part string) {
		if found := firstName.FindStringSubmatch(part); found != nil {
			names = append(names, found[1])
		}
	}
	inner, isBraced := strings.CutPrefix(text, "{")
	if !isBraced {
		addName(text)
		return names
	}
	addName(inner)
	depth := 0
	for at, sign := range inner {
		switch {
		case sign == '{':
			depth++
		case sign == '}' && depth == 0:
			return names
		case sign == '}':
			depth--
		case sign == ',' && depth == 0:
			addName(inner[at+1:])
		}
	}
	return names
}

// walkModules returns the text of each file that the modules in from reach, those of from included, by its path.
// A module is one that lib.rs declares, with every module below it.
// A file reaches a module when it names it after crate, or after as many super as lead out of its own module.
// lib.rs is not gone into.
func walkModules(t *testing.T, texts map[string]string, from ...string) map[string]string {
	t.Helper()
	read := map[string]string{}
	reached := slices.Clone(from)
	// take reads the file of the module at the depth given, and those of the modules that it declares.
	var take func(folder, name string, depth int)
	take = func(folder, name string, depth int) {
		file, below := path.Join(folder, name+".rs"), path.Join(folder, name)
		if _, isFile := texts[file]; !isFile {
			file = path.Join(below, "mod.rs")
		}
		text, isFile := texts[file]
		if !isFile {
			t.Fatalf("there is no file for the module %s in %s", name, folder)
		}
		read[file] = text
		for _, found := range fromAbove.FindAllStringSubmatchIndex(text, -1) {
			start := text[found[2]:found[3]]
			if start != "crate" && strings.Count(start, "super") < depth {
				continue
			}
			for _, module := range firstNames(text[found[1]:]) {
				_, isFile := texts["rust/src/"+module+".rs"]
				_, isFolder := texts["rust/src/"+module+"/mod.rs"]
				if (isFile || isFolder) && !slices.Contains(reached, module) {
					reached = append(reached, module)
				}
			}
		}
		for _, declared := range declaredModule.FindAllStringSubmatch(text, -1) {
			take(below, declared[1], depth+1)
		}
	}
	for next := 0; next < len(reached); next++ {
		take("rust/src", reached[next], 1)
	}
	return read
}

func TestOnlyTheCommandLineImportsCobra(t *testing.T) {
	t.Parallel()
	const home = "internal/cli"
	isUsed := false
	for _, file := range readSource(t) {
		for _, imported := range file.paths {
			if imported != cobra && !strings.HasPrefix(imported, cobra+"/") {
				continue
			}
			isUsed = true
			if file.folder != home {
				t.Errorf("%s imports %s; only %s may", file.name, imported, home)
			}
		}
	}
	if !isUsed {
		t.Errorf("no file imports %s, so this test looks for the wrong name", cobra)
	}
}

func TestTheListIsDecidedBeforeTheTentIsBuilt(t *testing.T) {
	t.Parallel()
	texts := rustModules(t)
	deciding := []string{"decide", "policy", "packs", "repositories", "finished", "camp_path"}
	building := []string{"make", "tent"}
	// isInModule reports whether the file at name is one of the module, or of one below it.
	isInModule := func(name, module string) bool {
		return name == "rust/src/"+module+".rs" || strings.HasPrefix(name, "rust/src/"+module+"/")
	}
	// walk walks from the modules in from, and fails the test when the walk cannot have found what it looks for.
	walk := func(from []string, mustRead string) []string {
		read := walkModules(t, texts, from...)
		names := slices.Sorted(maps.Keys(read))
		isOther := func(name string) bool {
			return !slices.ContainsFunc(from, func(module string) bool { return isInModule(name, module) })
		}
		if _, isRead := read[mustRead]; !isRead || !slices.ContainsFunc(names, isOther) {
			t.Errorf("the walk from %v read only %v; want %s and a module other than those", from, names, mustRead)
		}
		return names
	}

	// A glob or another name for the module would hide what is taken from it.
	starting := regexp.MustCompile(`process::Command|process::\{[^}]*\bCommand\b|\bCommandExt\b|\b(?:exec|fork)\s*\(|\bunsafe\b` +
		`|process::\*|process::\{[^}]*\*|\buse\s+(?:::)?(?:std\b|\{)[^;]*\bprocess\s+as\b|process::\{[^}]*\bself\s+as\b`)
	for _, name := range walk(deciding, "rust/src/decide/making.rs") {
		if found := starting.FindString(texts[name]); found != "" {
			t.Errorf("%s has %q, and what decides may start no program", name, found)
		}
		if isInModule(name, "kernel") {
			t.Errorf("what decides uses the module kernel, which %s is", name)
		}
	}
	for _, name := range walk(building, "rust/src/tent/plan.rs") {
		for _, module := range []string{"decide", "policy", "packs", "repositories", "camp_path", "guard", "helper", "daemon"} {
			if isInModule(name, module) {
				t.Errorf("what makes a tent comes to %s, and may know only the finished list", name)
			}
		}
	}
}

func TestExamplesAreReadOnBothSides(t *testing.T) {
	t.Parallel()
	var inGo, inRust strings.Builder
	for _, file := range readSource(t) {
		// The source of this package names examples itself, and reads none.
		if file.isTest && file.folder != "internal/pattern" {
			inGo.WriteString(readFile(t, file.name))
		}
	}
	for _, name := range rustFiles(t, "rust/tests") {
		inRust.WriteString(readFile(t, name))
	}
	entries, err := os.ReadDir(filepath.Join(top, "examples"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".json")
		if !strings.Contains(inGo.String(), name) {
			t.Errorf("no test in Go reads the example %s", entry.Name())
		}
		if !strings.Contains(inRust.String(), name) {
			t.Errorf("no test in rust/tests reads the example %s", entry.Name())
		}
	}
}

func TestDirectLibrariesAreTheAgreedOnes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		file   string
		read   func(content string) []string
		agreed []string
	}{
		{"go.mod", goLibraries, []string{
			"github.com/spf13/cobra",
			"github.com/spf13/pflag",
			"golang.org/x/sys",
			"golang.org/x/term",
		}},
		{"rust/Cargo.toml", rustLibraries, []string{
			"base64",
			"jiff",
			"landlock",
			"rustix",
			"saphyr-parser",
			"seccompiler",
			"serde",
			"serde_json",
			"signal-hook",
		}},
		{"rust/tester/Cargo.toml", rustLibraries, []string{"tenter-tent"}},
		// A build of a release must leave the program for the tests out.
		{"Cargo.toml", rustWorkspace, []string{`default-members = ["rust"]`, `members = ["rust", "rust/tester"]`}},
	}
	for _, tt := range tests {
		direct := tt.read(readFile(t, tt.file))
		slices.Sort(direct)
		if !slices.Equal(direct, tt.agreed) {
			t.Errorf("%s has %q as its direct libraries and programs; the agreed ones are %q", tt.file, direct, tt.agreed)
		}
	}
}

// rustLibraries returns the direct libraries in the manifest of a Rust program, those for tests and builds included.
// One that has another name in the program comes with its whole line, and so does one with a table of its own.
// So does every other line that can bring a library or put another source in the place of one:
// a key or a header that names dependencies outside their tables, and a key or a table that patches or replaces.
func rustLibraries(manifest string) []string {
	var direct []string
	isInTable := false
	for line := range strings.Lines(manifest) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "["):
			header, _, _ := strings.Cut(line, "#")
			header = strings.ReplaceAll(strings.TrimSpace(header), " ", "")
			isInTable = strings.HasSuffix(header, "dependencies]")
			isOtherSource := strings.HasPrefix(header, "[patch") || strings.HasPrefix(header, "[replace")
			if isOtherSource || !isInTable && strings.Contains(header, "dependencies") {
				direct = append(direct, line)
			}
		case isInTable && strings.Contains(line, "package"):
			direct = append(direct, line)
		case isInTable:
			name, _, _ := strings.Cut(line, "=")
			name, _, _ = strings.Cut(name, ".")
			direct = append(direct, strings.TrimSpace(name))
		default:
			key, _, _ := strings.Cut(line, "=")
			isOtherSource := strings.HasPrefix(key, "patch") || strings.HasPrefix(key, "replace")
			if isOtherSource || strings.Contains(key, "dependencies") {
				direct = append(direct, line)
			}
		}
	}
	return direct
}

// rustWorkspace returns what rustLibraries finds in the manifest of a Rust workspace,
// and each line that lists its programs.
func rustWorkspace(manifest string) []string {
	found := rustLibraries(manifest)
	for line := range strings.Lines(manifest) {
		if line = strings.TrimSpace(line); strings.HasPrefix(strings.TrimPrefix(line, "default-"), "members") {
			found = append(found, line)
		}
	}
	return found
}

// goLibraries returns the direct libraries in the go.mod of a Go program.
func goLibraries(module string) []string {
	var direct []string
	isInBlock := false
	for line := range strings.Lines(module) {
		words := strings.Fields(line)
		switch {
		case len(words) == 0:
			continue
		case words[0] == "require" && len(words) > 1 && words[1] == "(":
			isInBlock = true
			continue
		case words[0] == ")":
			isInBlock = false
			continue
		case words[0] == "require":
			words = words[1:]
		case !isInBlock:
			continue
		}
		if !strings.HasPrefix(words[0], "//") && !strings.Contains(line, "// indirect") {
			direct = append(direct, words[0])
		}
	}
	return direct
}

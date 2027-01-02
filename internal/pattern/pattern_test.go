// pattern_test.go reads the source of the program in Rust, the names of the examples,
// and the direct libraries in Go and in Rust.

package pattern_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// top is the top folder of the repository, seen from this package.
const top = "../.."

// goTests returns the path of each Go test file of the repository, seen from the top folder.
// It passes over the folders that the go command passes over, and the one that Cargo builds in.
func goTests(t *testing.T) []string {
	t.Helper()
	var names []string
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
		if !strings.HasSuffix(name, "_test.go") {
			return nil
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

const (
	// sourceFolder holds the source of the program in Rust, seen from the top folder.
	sourceFolder = "rust/src/"
	// doorsModule is the one top-level module that is not read whole when a file names a module in it.
	doorsModule = "doors"
)

var (
	// declaredModule matches a line that declares a module in a file of its own.
	declaredModule = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+(\w+)\s*;`)
	// pathStart matches the start of a path that begins at the crate, above the module it stands in, or in that module.
	pathStart = regexp.MustCompile(`\b(?:crate|super|self)\s*::`)
	// pathName matches one name of a path, or the glob that ends it.
	pathName = regexp.MustCompile(`^(?:(?:r#)?\w+|\*)`)
	// givenName matches the other name that a path is given.
	givenName = regexp.MustCompile(`^as\s+(?:r#)?\w+`)
	// renamedAbove matches another name for the crate or the module above that no path need stand before.
	renamedAbove = regexp.MustCompile(`\b(?:crate|super)\s+as\b|\bextern\s+crate\s+self\b`)
	// useOfDoors matches a use with a path that names the doors.
	useOfDoors = regexp.MustCompile(`\buse\b[^;]*\b` + doorsModule + `\b`)
)

// fileOf returns the file of the module, whose names have a slash between them, and nothing when it has none.
func fileOf(texts map[string]string, module string) string {
	for _, end := range []string{".rs", "/mod.rs"} {
		if _, isFile := texts[sourceFolder+module+end]; isFile {
			return sourceFolder + module + end
		}
	}
	return ""
}

// isInModule reports whether the file at name is one of the module, or of one below it.
func isInModule(name, module string) bool {
	return name == sourceFolder+module+".rs" || strings.HasPrefix(name, sourceFolder+module+"/")
}

// pathsFrom returns each path that text begins with, as its names, and the text after them.
// Braces give one path for each that they hold. A path that is given another name ends with the word as.
// Braces that cannot be read to their end give one more path, whose last name is r# with the text that stopped it.
func pathsFrom(text string) (paths [][]string, rest string) {
	text = strings.TrimSpace(text)
	if inner, isBraced := strings.CutPrefix(text, "{"); isBraced {
		for {
			var found [][]string
			found, inner = pathsFrom(inner)
			paths = append(paths, found...)
			inner = strings.TrimSpace(inner)
			if next, isMore := strings.CutPrefix(inner, ","); isMore {
				inner = next
				continue
			}
			if after, isClosed := strings.CutPrefix(inner, "}"); isClosed {
				return paths, after
			}
			unread := inner
			if end := strings.IndexAny(inner, ",};"); end >= 0 {
				unread = inner[:end]
			}
			return append(paths, []string{"r#" + unread}), inner
		}
	}
	name := pathName.FindString(text)
	if name == "" {
		return nil, text
	}
	rest = strings.TrimSpace(text[len(name):])
	if given := givenName.FindString(rest); given != "" {
		return [][]string{{name, "as"}}, strings.TrimSpace(rest[len(given):])
	}
	after, isLonger := strings.CutPrefix(rest, "::")
	if !isLonger {
		return [][]string{{name}}, rest
	}
	found, rest := pathsFrom(after)
	if len(found) == 0 {
		return [][]string{{name}}, rest
	}
	for _, names := range found {
		paths = append(paths, append([]string{name}, names...))
	}
	return paths, strings.TrimSpace(rest)
}

// usedPaths returns where each path in the text of the module leads, as names from the crate on.
// Only paths that begin with crate, super or self count.
// hidden holds what would keep a path from being seen:
// another name for the crate or for a module above, a glob that takes all of the crate, and a name written with r#.
// It also holds braces that cannot be read to their end.
func usedPaths(text string, module []string) (used [][]string, hidden []string) {
	hidden = renamedAbove.FindAllString(text, -1)
	for at := pathStart.FindStringIndex(text); at != nil; at = pathStart.FindStringIndex(text) {
		var paths [][]string
		paths, text = pathsFrom(text[at[0]:])
		for _, names := range paths {
			to, isNamed, isHidden := slices.Clone(module), false, false
			for _, name := range names {
				switch {
				case name == "crate":
					to = nil
				case name == "super":
					to = to[:max(len(to)-1, 0)]
				case name == "self":
				case name == "as":
					isHidden = isHidden || !isNamed
				case name == "*":
					isHidden = isHidden || len(to) == 0
				default:
					isHidden = isHidden || strings.HasPrefix(name, "r#")
					to, isNamed = append(to, name), true
				}
			}
			if isHidden {
				hidden = append(hidden, strings.Join(names, "::"))
			}
			used = append(used, to)
		}
	}
	return used, hidden
}

// moduleAt returns the module that a path from the crate leads to, and nothing when it begins with no module.
// In the doors, that is the deepest module that the path names, and elsewhere the top-level one.
func moduleAt(texts map[string]string, names []string) string {
	if len(names) == 0 || fileOf(texts, names[0]) == "" {
		return ""
	}
	module := names[0]
	if module != doorsModule {
		return module
	}
	for _, name := range names[1:] {
		if fileOf(texts, module+"/"+name) == "" {
			break
		}
		module += "/" + name
	}
	return module
}

// walkModules returns the path of each file that the modules in from reach, those of from included.
// A module is read with every module below it. lib.rs is not gone into.
// faults says what keeps the walk from seeing all: a module without a file, and what hides a path.
func walkModules(texts map[string]string, from ...string) (read, faults []string) {
	reached := slices.Clone(from)
	reach := func(module string) {
		if module != "" && !slices.Contains(reached, module) {
			reached = append(reached, module)
		}
	}
	for next := 0; next < len(reached); next++ {
		module := reached[next]
		file := fileOf(texts, module)
		if file == "" {
			faults = append(faults, "there is no file for the module "+module)
			continue
		}
		read = append(read, file)
		used, hidden := usedPaths(texts[file], strings.Split(module, "/"))
		for _, words := range hidden {
			faults = append(faults, file+" hides from the walk what it takes, with "+words)
		}
		for _, names := range used {
			reach(moduleAt(texts, names))
		}
		for _, declared := range declaredModule.FindAllStringSubmatch(texts[file], -1) {
			reach(module + "/" + declared[1])
		}
	}
	slices.Sort(read)
	return read, faults
}

func TestTheWalkFollowsAPathIntoTheDoors(t *testing.T) {
	t.Parallel()
	const making, shim = "rust/src/make.rs", "rust/src/doors/git_door/shim.rs"
	const gitDoor, doorman, table = "rust/src/doors/git_door/mod.rs", "rust/src/doors/git_door/doorman.rs", "rust/src/doors/git_door/table.rs"
	tests := []struct {
		name, shim string
		// reached holds the files that are read beside those of the making and the shim.
		reached   []string
		isRefused bool
	}{
		{"a full path", "use crate::doors::git_door::doorman::judge;", []string{doorman}, false},
		{"nested braces", "use crate::{escape, doors::{git_door::{table::{self, Work}, doorman::judge}}};", []string{doorman, table}, false},
		{"super inside the doors", "use super::{doorman::judge, table::Work};", []string{doorman, table}, false},
		{"super out of the doors", "fn run() { super::super::super::daemon::start() }", []string{"rust/src/daemon.rs"}, false},
		{"a path that ends at a folder", "use super::super::git_door;", []string{doorman, gitDoor, table}, false},
		{"another name for super", "use super as up; use up::doorman::judge;", nil, true},
		{"an allowed neighbour only", "use super::table::Work;", []string{table}, false},
	}
	for _, tt := range tests {
		read, faults := walkModules(map[string]string{
			making:                  "use crate::doors::git_door::shim::add_mounts;",
			shim:                    tt.shim,
			gitDoor:                 "mod doorman;\nmod shim;\nmod table;",
			doorman:                 "",
			table:                   "",
			"rust/src/doors/mod.rs": "mod git_door;",
			"rust/src/daemon.rs":    "",
		}, "make")
		want := append([]string{making, shim}, tt.reached...)
		slices.Sort(want)
		if hasFault := len(faults) > 0; !slices.Equal(read, want) || hasFault != tt.isRefused {
			t.Errorf("%s: the walk read %v and found the faults %q; want %v, and a fault: %t",
				tt.name, read, faults, want, tt.isRefused)
		}
	}
}

func TestTheListIsDecidedBeforeTheTentIsBuilt(t *testing.T) {
	t.Parallel()
	texts := rustModules(t)
	deciding := []string{"decide", "policy", "packs", "repositories", "finished", "camp_path"}
	building := []string{"make", "tent"}
	// These are all that each may reach in the doors.
	decidingDoors := []string{"doors/git_door/table"}
	buildingDoors := []string{
		"doors/door/beside", "doors/door/calling", "doors/git_door/table", "doors/git_door/shim", "doors/outside_door/caller",
	}
	keptFromBuilding := []string{"decide", "policy", "packs", "repositories", "camp_path", "helper", "daemon", "listening"}
	const startsPrograms = "kernel"
	for _, module := range slices.Concat(decidingDoors, buildingDoors, keptFromBuilding, []string{startsPrograms}) {
		if fileOf(texts, module) == "" {
			t.Errorf("this test names the module %s, which has no file", module)
		}
	}
	// lib.rs is where a name of the crate could come to stand for a module that the walk does not see.
	const library = sourceFolder + "lib.rs"
	if _, hidden := usedPaths(texts[library], nil); len(hidden) > 0 || texts[library] == "" {
		t.Errorf("%s hides from the walk what it takes, with %q", library, hidden)
	}
	if found := useOfDoors.FindString(texts[library]); found != "" {
		t.Errorf("%s has %q; want the full path at the place that needs it", library, found)
	}

	// walk walks from the modules in from, and fails the test when the walk cannot have found what it looks for.
	// It also fails the test when the walk comes to a file in the doors that is in none of the modules in doors.
	walk := func(from, doors []string, mustRead string) []string {
		names, faults := walkModules(texts, from...)
		for _, fault := range faults {
			t.Error(fault)
		}
		isIn := func(name string, modules []string) bool {
			return slices.ContainsFunc(modules, func(module string) bool { return isInModule(name, module) })
		}
		isOther := func(name string) bool { return !isIn(name, from) }
		if !slices.Contains(names, mustRead) || !slices.ContainsFunc(names, isOther) {
			t.Errorf("the walk from %v read only %v; want %s and a module other than those", from, names, mustRead)
		}
		for _, name := range names {
			if isInModule(name, doorsModule) && !isIn(name, doors) {
				t.Errorf("the walk from %v comes to %s; of the doors, it may reach only %v", from, name, doors)
			}
		}
		return names
	}

	// A glob or another name for the module would hide what is taken from it.
	starting := regexp.MustCompile(`process::Command|process::\{[^}]*\bCommand\b|\bCommandExt\b|\b(?:exec|fork)\s*\(|\bunsafe\b` +
		`|process::\*|process::\{[^}]*\*|\buse\s+(?:::)?(?:std\b|\{)[^;]*\bprocess\s+as\b|process::\{[^}]*\bself\s+as\b`)
	for _, name := range walk(deciding, decidingDoors, "rust/src/decide/making.rs") {
		if found := starting.FindString(texts[name]); found != "" {
			t.Errorf("%s has %q, and what decides may start no program", name, found)
		}
		if isInModule(name, startsPrograms) {
			t.Errorf("what decides uses the module %s, which %s is", startsPrograms, name)
		}
	}
	for _, name := range walk(building, buildingDoors, "rust/src/tent/plan.rs") {
		for _, module := range keptFromBuilding {
			if isInModule(name, module) {
				t.Errorf("what makes a tent comes to %s, and may know only the finished list", name)
			}
		}
	}
}

func TestExamplesAreReadOnBothSides(t *testing.T) {
	t.Parallel()
	var inGo, inRust strings.Builder
	for _, name := range goTests(t) {
		// The source of this package names examples itself, and reads none.
		if filepath.Dir(name) != "internal/pattern" {
			inGo.WriteString(readFile(t, name))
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

func TestDirectLibrariesAreTheListedOnes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		file   string
		read   func(content string) []string
		listed []string
	}{
		{"go.mod", goLibraries, []string{"golang.org/x/sys"}},
		{"rust/Cargo.toml", rustLibraries, []string{
			"base64",
			"clap",
			"clap_complete",
			"jiff",
			"landlock",
			"rustix",
			"saphyr-parser",
			"seccompiler",
			"serde",
			"serde_json",
			"signal-hook",
		}},
		{"rust/tester/Cargo.toml", rustLibraries, []string{"tenter"}},
		// A build of a release must leave the program for the tests out.
		{"Cargo.toml", rustWorkspace, []string{`default-members = ["rust"]`, `members = ["rust", "rust/tester"]`}},
	}
	for _, tt := range tests {
		direct := tt.read(readFile(t, tt.file))
		slices.Sort(direct)
		if !slices.Equal(direct, tt.listed) {
			t.Errorf("%s has %q as its direct libraries and programs; the listed ones are %q", tt.file, direct, tt.listed)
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

// pattern_test.go reads the imports of every package, and the libraries in go.mod.

package pattern_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	// top is the top folder of the repository, seen from this package.
	top    = "../.."
	module = "github.com/Knatte18/tenter/"
	cobra  = "github.com/spf13/cobra"
)

// sourceFile is one Go file of the repository.
type sourceFile struct {
	// name and folder are paths seen from the top folder.
	name, folder string
	isTest       bool
	// imports holds the path of each import by the name it has in the file, the last one where two share a name.
	imports map[string]string
	// paths holds the path of every import.
	paths  []string
	syntax *ast.File
}

// readSource returns every Go file of the repository, but for those in folders that the go command passes over.
func readSource(t *testing.T) []sourceFile {
	t.Helper()
	var files []sourceFile
	err := filepath.WalkDir(top, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			isHidden := strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_")
			if name != top && (isHidden || entry.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(name) != ".go" {
			return nil
		}
		syntax, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		seen, err := filepath.Rel(top, name)
		if err != nil {
			return err
		}
		file := sourceFile{name: seen, folder: filepath.Dir(seen), isTest: strings.HasSuffix(seen, "_test.go"),
			imports: map[string]string{}, syntax: syntax}
		for _, one := range syntax.Imports {
			imported, err := strconv.Unquote(one.Path.Value)
			if err != nil {
				return err
			}
			called := path.Base(imported)
			if one.Name != nil {
				called = one.Name.Name
			}
			if _, isTaken := file.imports[called]; isTaken && called == "." && !file.isTest {
				return fmt.Errorf("%s has two dot imports, and only one can be looked up", seen)
			}
			file.imports[called] = imported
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

// programOf returns the files of the package in folder that are no tests, and fails the test when there are none.
func programOf(t *testing.T, files []sourceFile, folder string) []sourceFile {
	t.Helper()
	var found []sourceFile
	for _, file := range files {
		if file.folder == folder && !file.isTest {
			found = append(found, file)
		}
	}
	if len(found) == 0 {
		t.Fatalf("no Go file was read in %s", folder)
	}
	return found
}

// walkImports calls visit for the files, tests apart, of the package in from.
// It does the same for every package of the repository that this one reaches through its imports.
// It goes into an imported package only when follow reports true for it.
func walkImports(t *testing.T, files []sourceFile, from string,
	follow func(file sourceFile, folder string) bool, visit func(file sourceFile)) {
	t.Helper()
	reached := []string{from}
	for next := 0; next < len(reached); next++ {
		for _, file := range programOf(t, files, reached[next]) {
			visit(file)
			for _, imported := range file.paths {
				folder, isOwn := strings.CutPrefix(imported, module)
				if isOwn && !slices.Contains(reached, folder) && follow(file, folder) {
					reached = append(reached, folder)
				}
			}
		}
	}
}

// checkStartsNoProgram fails the test for each import and each use of a name in file that can start a program.
// starting holds those names by the path of their package,
// and an empty list of them means that the package may not be imported at all.
func checkStartsNoProgram(t *testing.T, file sourceFile, starting map[string][]string) {
	t.Helper()
	for _, imported := range file.paths {
		if names, isListed := starting[imported]; isListed && len(names) == 0 {
			t.Errorf("%s imports %s, which can start a program", file.name, imported)
		}
	}
	if len(starting[file.imports["."]]) > 0 {
		t.Errorf("%s has a dot import of %s, so a call that starts a program cannot be seen",
			file.name, file.imports["."])
	}
	ast.Inspect(file.syntax, func(node ast.Node) bool {
		selected, isSelector := node.(*ast.SelectorExpr)
		if !isSelector {
			return true
		}
		from, isName := selected.X.(*ast.Ident)
		if isName && slices.Contains(starting[file.imports[from.Name]], selected.Sel.Name) {
			t.Errorf("%s uses %s.%s, which can start a program", file.name, from.Name, selected.Sel.Name)
		}
		return true
	})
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
	files := readSource(t)

	// An empty list of names means that the package may not be imported at all.
	starting := map[string][]string{
		"os":                            {"StartProcess"},
		"os/exec":                       {},
		"syscall":                       {"Exec", "ForkExec", "StartProcess"},
		"golang.org/x/sys/unix":         {},
		module + "internal/door":        {},
		module + "internal/gitsettings": {},
		module + "internal/inside":      {},
		module + "internal/login":       {"Job", "Renewals", "RunWhenAsked"},
		module + "internal/program":     {},
		module + "internal/shim":        {},
		module + "internal/tent":        {},
	}
	// A raw system call can start a program too. A package that compile calls makes one to open files.
	strict := maps.Clone(starting)
	strict["syscall"] = append(slices.Clone(starting["syscall"]), "Syscall", "Syscall6", "RawSyscall", "RawSyscall6")
	walkImports(t, files, "internal/compile",
		// A listed package is not gone into: of login, compile may use all but the names above.
		func(_ sourceFile, folder string) bool {
			_, isListed := starting[module+folder]
			return !isListed
		},
		func(file sourceFile) {
			if file.folder == "internal/compile" {
				checkStartsNoProgram(t, file, strict)
				return
			}
			checkStartsNoProgram(t, file, starting)
		})

	deciding := []string{"internal/policy", "internal/packs", "internal/compile"}
	walkImports(t, files, "internal/tent",
		func(file sourceFile, folder string) bool {
			if slices.Contains(deciding, folder) {
				t.Errorf("internal/tent reaches %s through %s; it may know only the finished list", folder, file.name)
				return false
			}
			return true
		},
		func(sourceFile) {})
}

func TestDirectLibrariesAreTheAgreedOnes(t *testing.T) {
	t.Parallel()
	agreed := []string{
		"github.com/spf13/cobra",
		"github.com/spf13/pflag",
		"go.yaml.in/yaml/v3",
		"golang.org/x/sys",
		"golang.org/x/term",
	}
	content, err := os.ReadFile(filepath.Join(top, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var direct []string
	isInBlock := false
	for line := range strings.Lines(string(content)) {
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
	slices.Sort(direct)
	if !slices.Equal(direct, agreed) {
		t.Errorf("go.mod has the direct libraries %q; PATTERN.md allows %q", direct, agreed)
	}
}

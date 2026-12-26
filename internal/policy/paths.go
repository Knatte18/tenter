// paths.go reads lines that name files and folders: their forms, the variables in them,
// and the names that a line under write can never open.

package policy

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FolderAsName is the word in a path or a value that stands for the folder a tent is started in, written as one name.
const FolderAsName = "${folder-as-name}"

const variableStart = "${env:"

// protectedNames holds the names that only a bare name in the policy opens for writing.
// .git is left out, since nothing opens it.
var protectedNames = []string{".claude", ".vscode", ".idea", ".envrc", ".mcp.json", ".husky", ".githooks"}

// PathForm says where a path starts.
type PathForm int

// The forms of a path.
const (
	// Relative paths start in the folder that the policy's path line names.
	// The path line itself starts in the folder that holds the policy.
	Relative PathForm = iota
	Full
	// Bare names cover every file and folder of that name.
	Bare
)

// Path is a path line with its variables and the home folder filled in.
type Path struct {
	Form PathForm
	// Text has no slash at its end, and can hold * and FolderAsName.
	// It holds .. only when it comes from the policy's path line.
	Text string
	// Folder is true when the line ends in a slash, and so names a folder.
	Folder bool
}

// PathLine is a line that names a file or a folder, as written.
type PathLine struct {
	Position
	// Key is the key the line stands under, such as write.
	Key    string
	Text   string
	inPack bool
}

// Environment is what path lines are resolved with.
type Environment struct {
	// Home is the full path of the home folder.
	Home string
	// Variable returns the value of an environment variable, and whether it is set.
	Variable func(name string) (string, bool)
}

// variable is a ${env:} at the start of a path line.
type variable struct {
	name        string
	fallback    string
	hasFallback bool
	// rest is what follows the variable in the line.
	rest string
}

// Resolve returns the path the line names in environment.
func (line PathLine) Resolve(environment Environment) (Path, error) {
	if strings.ContainsAny(environment.Home, "*") || strings.Contains(environment.Home, "${") {
		return Path{}, line.Refuse("the home folder " + environment.Home + " has a * or ${ in its path, which tenter cannot use")
	}
	return line.resolve(environment.Home, func(v variable) (string, error) {
		value, _ := environment.Variable(v.name)
		if value == "" {
			if v.hasFallback {
				return v.fallback, nil
			}
			return "", line.Refuse("the variable " + v.name + " is not set, and the line gives no default")
		}
		if !strings.HasPrefix(value, "/") && value != "~" && !strings.HasPrefix(value, "~/") {
			return "", line.Refuse("the variable " + v.name + " must hold a full path, and holds " + value)
		}
		if strings.ContainsAny(value, "*") || strings.Contains(value, "${") {
			return "", line.Refuse("the variable " + v.name + " must hold a path without * and ${, and holds " + value)
		}
		return value, nil
	})
}

// checkWithoutEnvironment refuses a line that breaks a rule whatever its variable holds.
func (line PathLine) checkWithoutEnvironment() error {
	_, err := line.resolve("/home", func(v variable) (string, error) {
		if v.hasFallback {
			return v.fallback, nil
		}
		return "/variable", nil
	})
	return err
}

// resolve returns the path the line names, with home for a leading ~ and what valueOf returns for the variable.
func (line PathLine) resolve(home string, valueOf func(variable) (string, error)) (Path, error) {
	text := line.Text
	if strings.HasPrefix(text, variableStart) {
		v, err := line.splitVariable()
		if err != nil {
			return Path{}, err
		}
		value, err := valueOf(v)
		if err != nil {
			return Path{}, err
		}
		text = value + v.rest
	}
	if text == "~" || strings.HasPrefix(text, "~/") {
		text = home + text[1:]
	} else if strings.HasPrefix(text, "~") {
		return Path{}, line.Refuse("a ~ stands only for your own home folder, as in ~/Code")
	}
	if err := line.checkWords(text); err != nil {
		return Path{}, err
	}
	return line.classify(text)
}

// splitVariable returns the variable that the line starts with.
func (line PathLine) splitVariable() (variable, error) {
	inside, rest, closed := strings.Cut(strings.TrimPrefix(line.Text, variableStart), "}")
	if !closed {
		return variable{}, line.Refuse("${env: has no } after it")
	}
	name, fallback, hasFallback := strings.Cut(inside, ":-")
	switch {
	case !variableNameForm.MatchString(name):
		return variable{}, line.Refuse(name + " cannot be the name of a variable")
	case hasFallback && fallback == "":
		return variable{}, line.Refuse("the default after :- is empty")
	case strings.Contains(fallback, "${"):
		return variable{}, line.Refuse("a default cannot hold another ${")
	case rest != "" && !strings.HasPrefix(rest, "/"):
		return variable{}, line.Refuse("a variable holds a full path, so only a / can follow it")
	}
	return variable{name: name, fallback: fallback, hasFallback: hasFallback, rest: rest}, nil
}

// checkWords refuses a ${ in text that a path cannot hold.
func (line PathLine) checkWords(text string) error {
	if strings.Contains(text, variableStart) {
		return line.Refuse("a variable holds a full path, so ${env:} can stand only once, first in the line")
	}
	if line.Key == "path" && strings.Contains(text, FolderAsName) {
		return line.Refuse("path cannot hold " + FolderAsName + ", since it is the same for every tent")
	}
	if strings.Contains(strings.ReplaceAll(text, FolderAsName, ""), "${") {
		return line.Refuse("the line holds a ${ that is neither ${env:NAME} nor " + FolderAsName)
	}
	return nil
}

// classify returns the path that text names, and refuses a form that the line's key does not take.
func (line PathLine) classify(text string) (Path, error) {
	if text == "" {
		return Path{}, line.Refuse(line.Key + " has an empty value")
	}
	parts := strings.Split(text, "/")
	form := Bare
	switch {
	case parts[0] == "":
		form = Full
	case parts[0] == "." || parts[0] == ".." && line.Key == "path":
		form = Relative
	}
	if line.Key != "path" && slices.Contains(parts, "..") {
		return Path{}, line.Refuse(text + " holds a ..: write the full path of a place outside the policy's path")
	}
	if form == Relative && line.inPack {
		return Path{}, line.Refuse(text + " is relative, and a pack takes only full paths")
	}

	folder := strings.HasSuffix(text, "/")
	var err error
	switch line.Key {
	case "path":
		if form == Bare || strings.Contains(text, "*") {
			err = line.Refuse("path takes one folder, as a full path or one that starts with . or .., and not " + text)
		}
		return Path{Form: form, Text: trimSlashes(text), Folder: folder}, err
	case "write":
		err = line.checkWrite(form, text, parts)
	case "files", "file":
		if folder || strings.Contains(text, "*") {
			err = line.Refuse(text + " must name one file")
		}
	}
	if err == nil && form == Bare {
		err = line.checkBare(text)
	}
	if err != nil {
		return Path{}, err
	}
	return Path{Form: form, Text: path.Clean(text), Folder: folder}, nil
}

// checkWrite refuses a path under write that names or leads into a name tenter protects.
func (line PathLine) checkWrite(form PathForm, text string, parts []string) error {
	if slices.Contains(parts, ".git") {
		return line.Refuse(text + " leads to a .git, and nothing opens a .git for writing")
	}
	if form == Relative && slices.ContainsFunc(parts, IsProtected) {
		return line.Refuse(text + " leads to a name that tenter protects, which only its bare name opens, as in write: [.vscode]")
	}
	return nil
}

// checkBare refuses a bare name where the line's key takes none.
func (line PathLine) checkBare(text string) error {
	name := strings.TrimRight(text, "/")
	switch {
	case strings.Contains(name, "/"):
		return line.Refuse(text + " must start with ./, / or ~/")
	case line.Key == "exclude":
		return nil
	case line.Key == "write" && IsProtected(name) && line.inPack:
		return line.Refuse(text + " is a name that tenter protects, and a pack cannot open it")
	case line.Key == "write" && IsProtected(name):
		return nil
	case line.inPack:
		return line.Refuse(text + " is a bare name, and a pack takes only full paths here")
	}
	return line.Refuse(text + " is a bare name, which " + line.Key + " does not take: write ./" + text)
}

// IsProtected reports whether name is one that only a bare name in the policy opens for writing.
// It is false for .git, which nothing opens.
func IsProtected(name string) bool {
	return slices.Contains(protectedNames, name)
}

// trimSlashes returns text without the slashes at its end, and / for the root folder.
func trimSlashes(text string) string {
	if trimmed := strings.TrimRight(text, "/"); trimmed != "" {
		return trimmed
	}
	return "/"
}

// pathLine returns the line that node holds under key.
func (r reader) pathLine(key string, node *yaml.Node) (PathLine, error) {
	if err := r.checkText(key, node); err != nil {
		return PathLine{}, err
	}
	line := PathLine{Position: r.at(node), Key: key, Text: node.Value, inPack: r.inPack}
	return line, line.checkWithoutEnvironment()
}

// pathLines returns the lines listed under key.
func (r reader) pathLines(key string, value *yaml.Node) ([]PathLine, error) {
	entries, err := r.entries(key, value)
	if err != nil {
		return nil, err
	}
	lines := make([]PathLine, 0, len(entries))
	for _, entry := range entries {
		line, err := r.pathLine(key, entry)
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// putInFiles returns the files a map puts in the tent.
func (r reader) putInFiles(value *yaml.Node) ([]PutInFile, error) {
	if value.Kind != yaml.MappingNode {
		return nil, r.refuse(value, "files takes a map, such as ~/.example/login.json: login.json")
	}
	var files []PutInFile
	for _, pair := range pairsOf(value) {
		place, err := r.pathLine("files", pair.key)
		if err != nil {
			return nil, err
		}
		if err := r.checkText("files", pair.value); err != nil {
			return nil, err
		}
		source := pair.value.Value
		if !filepath.IsLocal(source) || path.Clean(source) == "." || strings.Contains(source, "${") {
			return nil, r.refuse(pair.value, "%s must name a file in the folder of ready-made files", source)
		}
		files = append(files, PutInFile{Place: place, Source: path.Clean(source)})
	}
	return files, nil
}

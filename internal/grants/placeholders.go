// placeholders.go holds a grants file's placeholders: their declarations, the places a path may name one,
// and the filling and check of their values for a start.

package grants

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// The kinds a placeholder takes.
const (
	// PlaceholderKindDir is the kind of a placeholder whose value is a directory.
	PlaceholderKindDir = "dir"
	// PlaceholderKindFile is the kind of a placeholder whose value is a regular file.
	PlaceholderKindFile = "file"
)

// placeholderKinds lists the kinds a placeholder takes, for a refusal to name.
const placeholderKinds = "[" + PlaceholderKindDir + " " + PlaceholderKindFile + "]"

// PlaceholderDefaultStartRoot is the default that fills a placeholder given no value with the start root.
const PlaceholderDefaultStartRoot = "start-root"

// placeholderOpening opens a placeholder in a path, as in `${repo}/src`.
const placeholderOpening = "${"

// placeholderPlaces names the places a placeholder may stand, for a refusal to end with.
const placeholderPlaces = "a placeholder may open the path of a grant, a read-only path, a git_check entry " +
	"or a trusted route's credential or authorization_tokens file alone"

// placeholderNamePattern is what a placeholder's name must match.
var placeholderNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ErrUndeclaredPlaceholder is the failure of a value given for a placeholder the grants file does not declare.
var ErrUndeclaredPlaceholder = errors.New("which the grants file does not declare under placeholders")

// Placeholder is an entry of a grants file's placeholders section: a name a path may open with as `${<name>}`.
// Only the path of a grant, a read-only path or a git_check entry may name it,
// and so may a trusted route's credential or token file.
// Each start fills it with a value of its kind.
type Placeholder struct {
	// Kind is PlaceholderKindDir or PlaceholderKindFile.
	Kind string `yaml:"kind"`
	// Default is PlaceholderDefaultStartRoot, or empty for a placeholder each start must give a value.
	Default string `yaml:"default"`
}

// checkPlaceholders refuses a placeholder whose name does not match [a-z][a-z0-9_]*.
// It refuses one whose kind is neither dir nor file, or whose default is other than start-root.
func checkPlaceholders(declared map[string]Placeholder) error {
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		placeholder := declared[name]
		key := "placeholders." + name
		switch {
		case !placeholderNamePattern.MatchString(name):
			return fmt.Errorf("declares the placeholder %q; a placeholder's name matches %s", name, placeholderNamePattern)
		case placeholder.Kind == "":
			return fmt.Errorf("sets no %s.kind; must be one of %s", key, placeholderKinds)
		case placeholder.Kind != PlaceholderKindDir && placeholder.Kind != PlaceholderKindFile:
			return fmt.Errorf("sets %s.kind to %q; must be one of %s", key, placeholder.Kind, placeholderKinds)
		case placeholder.Default != "" && placeholder.Default != PlaceholderDefaultStartRoot:
			return fmt.Errorf("sets %s.default to %q; must be %s", key, placeholder.Default, PlaceholderDefaultStartRoot)
		}
	}
	return nil
}

// splitPlaceholder answers the name of the placeholder path opens with, and the rest of path after it.
// It answers no name for a path holding no `${`.
// It fails for a `${` anywhere but at path's opening, and for an opening `${` without a valid name and its `}`.
// It fails for a placeholder followed by anything but `/` and more path, and for a `.` or `..` element in that path.
func splitPlaceholder(path string) (string, string, error) {
	if !strings.Contains(path, placeholderOpening) {
		return "", path, nil
	}
	inner, opens := strings.CutPrefix(path, placeholderOpening)
	name, rest, closed := strings.Cut(inner, "}")
	switch {
	case !opens || strings.Contains(rest, placeholderOpening):
		return "", "", fmt.Errorf("holds the path %q, which holds ${ other than at its opening", path)
	case !closed || !placeholderNamePattern.MatchString(name):
		return "", "", fmt.Errorf("holds the path %q, which opens with ${ but with no placeholder ${<name>}", path)
	case rest != "" && !strings.HasPrefix(rest, "/"):
		return "", "", fmt.Errorf("holds the path %q, whose placeholder ${%s} is followed by other than /", path, name)
	case slices.ContainsFunc(strings.Split(rest, "/"), isDotElement):
		return "", "", fmt.Errorf("holds the path %q, whose placeholder ${%s} is followed by a . or .. element", path, name)
	}
	return name, rest, nil
}

// isDotElement reports whether element, an element of a path, is `.` or `..`.
func isDotElement(element string) bool {
	return element == "." || element == ".."
}

// checkPlaceholderPlaces refuses data, a grants file, holding `${` anywhere but in an entry's path.
// The entries are those of the grants, read_only and git_check sections.
// The file of a trusted route's credential or authorization_tokens entry may hold one as well.
// A key holding `${` is refused too.
// It refuses data whose aliases are recursive or excessive.
func checkPlaceholderPlaces(data []byte) error {
	// A decode into a plain value follows every alias, those of a read-only entry included,
	// so its alias limits hold before the walk follows one.
	var expanded any
	if err := yaml.Unmarshal(data, &expanded); err != nil {
		return fmt.Errorf("is not valid: %w", err)
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("is not valid: %w", err)
	}
	return checkPlaceholderPlacesIn(&document, nil)
}

// checkPlaceholderPlacesIn refuses node, which lies at keys in the file, as checkPlaceholderPlaces does.
func checkPlaceholderPlacesIn(node *yaml.Node, keys []string) error {
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			if err := checkPlaceholderPlacesIn(child, keys); err != nil {
				return err
			}
		}
	case yaml.AliasNode:
		return checkPlaceholderPlacesIn(node.Alias, keys)
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			keyNode, value := node.Content[i], node.Content[i+1]
			// The entries a merge key `<<` brings in lie at the keys of the merging mapping itself.
			if keyNode.ShortTag() == "!!merge" {
				merged := []*yaml.Node{value}
				if value.Kind == yaml.SequenceNode {
					merged = value.Content
				}
				for _, mapping := range merged {
					if err := checkPlaceholderPlacesIn(mapping, keys); err != nil {
						return err
					}
				}
				continue
			}
			if keyNode.Kind == yaml.AliasNode {
				keyNode = keyNode.Alias
			}
			key := keyNode.Value
			if strings.Contains(key, placeholderOpening) {
				return fmt.Errorf("holds the key %q, where no placeholder may stand; %s", key, placeholderPlaces)
			}
			if err := checkPlaceholderPlacesIn(value, append(slices.Clip(keys), key)); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, child := range node.Content {
			if err := checkPlaceholderPlacesIn(child, append(slices.Clip(keys), "["+strconv.Itoa(i)+"]")); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		pathOfAnEntry := len(keys) == 3 && slices.Contains([]string{"grants", "read_only", "git_check"}, keys[0]) &&
			keys[2] == "path"
		if strings.Contains(node.Value, placeholderOpening) && !pathOfAnEntry && !isRouteFileKey(keys) {
			return fmt.Errorf("sets %s to %q, where no placeholder may stand; %s",
				strings.ReplaceAll(strings.Join(keys, "."), ".[", "["), node.Value, placeholderPlaces)
		}
	}
	return nil
}

// isRouteFileKey reports whether keys, a scalar's keys in a grants file, are those of a trusted route's file:
// network.proxy.trusted.<route>.credential.file or network.proxy.trusted.<route>.authorization_tokens[<index>].file.
func isRouteFileKey(keys []string) bool {
	if len(keys) < 6 || keys[0] != "network" || keys[1] != "proxy" || keys[2] != "trusted" {
		return false
	}
	credentialFile := len(keys) == 6 && keys[4] == "credential" && keys[5] == "file"
	tokenFile := len(keys) == 7 && keys[4] == "authorization_tokens" && keys[6] == "file"
	return credentialFile || tokenFile
}

// FillPlaceholders answers the value of each placeholder declared declares for one start, by name.
// A placeholder takes its value from set, else startRoot under the default start-root;
// otherwise the start is refused naming the placeholder.
// It refuses a name set gives that declared does not declare, with an error matching ErrUndeclaredPlaceholder.
// A value is checked and answered cleaned, its links unresolved.
// It refuses a value that is not absolute, holds `${` or a line break, or is `/` or resolves to it.
// It refuses one holding `*`, `?`, `[` or `\`, which a path pattern reads.
// It refuses one that does not resolve through every link to an existing entry of the placeholder's kind.
func FillPlaceholders(declared map[string]Placeholder, set map[string]string, startRoot string) (map[string]string, error) {
	for _, name := range slices.Sorted(maps.Keys(set)) {
		if _, known := declared[name]; !known {
			return nil, fmt.Errorf("tenter: a value is given for the placeholder %s, %w", name, ErrUndeclaredPlaceholder)
		}
	}
	values := make(map[string]string, len(declared))
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		placeholder := declared[name]
		value, given := set[name]
		switch {
		case given:
		case placeholder.Default == PlaceholderDefaultStartRoot:
			value = startRoot
		default:
			return nil, fmt.Errorf("tenter: the placeholder %s has no value; give it one with --set %s=<path>", name, name)
		}
		// Cleaning drops `..` before any link is followed, so the check must see the path the start grants.
		cleaned := filepath.Clean(value)
		if err := checkPlaceholderValue(placeholder.Kind, cleaned); err != nil {
			return nil, fmt.Errorf("tenter: the placeholder %s takes %q, %w", name, value, err)
		}
		values[name] = cleaned
	}
	return values, nil
}

// checkPlaceholderValue refuses value, a cleaned path, for a placeholder of kind as FillPlaceholders does.
// The refusal reads as a clause on the value, such as `which is no absolute path`.
func checkPlaceholderValue(kind, value string) error {
	switch {
	case !filepath.IsAbs(value):
		return errors.New("which is no absolute path")
	case strings.Contains(value, placeholderOpening) || strings.ContainsAny(value, "\r\n"):
		return errors.New("which holds ${ or a line break")
	case strings.ContainsAny(value, `*?[\`):
		return errors.New("which holds a character a path pattern reads")
	case value == "/":
		return errors.New("which is /, and a placeholder never stands for the whole file system")
	}
	target, err := filepath.EvalSymlinks(value)
	if err != nil {
		return fmt.Errorf("which does not resolve to an existing entry: %w", err)
	}
	if target == "/" {
		return errors.New("which resolves to /, and a placeholder never stands for the whole file system")
	}
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("which does not resolve to an existing entry: %w", err)
	}
	if kind == PlaceholderKindDir && !info.IsDir() {
		return fmt.Errorf("which is no directory, the kind %s the placeholder declares", kind)
	}
	if kind == PlaceholderKindFile && !info.Mode().IsRegular() {
		return fmt.Errorf("which is no regular file, the kind %s the placeholder declares", kind)
	}
	return nil
}

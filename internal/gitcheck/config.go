// config.go reads a git directory's config files: a parser of git's config syntax,
// and a follower of the keys that name a path.
// Those are include.path, includeIf.<condition>.path, core.hooksPath and core.worktree.

package gitcheck

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
)

// optionalPrefix opens a pathname value git may read as optional.
const optionalPrefix = ":(optional)"

// installPrefix opens a pathname value that names a path under git's install prefix.
const installPrefix = "%(prefix)/"

// maxIncludeDepth is the longest chain of includes git follows from a git directory's config file.
const maxIncludeDepth = 10

// maxIncludeFollows bounds the includes one follow of a git directory's config files meets.
// A file counts each time it is named.
const maxIncludeFollows = 10000

// maxIncludeBytes bounds the bytes one follow of a git directory's config files reads of included files.
const maxIncludeBytes = 64 << 20

// maxPathLength is the length from which the kernel takes no string as a path.
const maxPathLength = 4096

// utf8BOM is the byte order mark git skips at the opening of a config file.
var utf8BOM = []byte("\xef\xbb\xbf")

// configEntry is one variable of a config file.
type configEntry struct {
	// section is the variable's section lower-cased, with a quoted subsection as written after a dot.
	// The variables of one section share it, so a long header costs its length once.
	section string
	// name is the variable's name, lower-cased.
	name string
	// value is the variable's value.
	value string
	// set is false for a bare name with no `=`, which git reads as true.
	set bool
}

// parseConfig answers the variables of content, a config file, in their order.
// It takes sections and subsections, the deprecated `[section.subsection]` header and a bare variable name.
// It also takes `#` and `;` comments, quoted values, the `\"`, `\\`, `\n`, `\t` and `\b` escapes and line continuation.
// It refuses anything else, naming the line, as git does; a variable before any section header among it.
func parseConfig(content []byte) ([]configEntry, error) {
	reader := &configReader{content: bytes.TrimPrefix(content, utf8BOM), nextLine: 1}
	var entries []configEntry
	section := ""
	comment := false
	for {
		c := reader.next()
		switch {
		case c == '\n':
			if reader.eof {
				return entries, nil
			}
			comment = false
		case comment || isConfigSpace(c):
		case c == '#' || c == ';':
			comment = true
		case c == '[':
			header, err := reader.sectionHeader()
			if err != nil {
				return nil, reader.fail(err)
			}
			section = header
		case isASCIILetter(c):
			if section == "" {
				return nil, reader.fail(errors.New("a variable lies before any section header"))
			}
			entry, err := reader.variable(c)
			if err != nil {
				return nil, reader.fail(err)
			}
			entry.section = section
			entries = append(entries, entry)
		default:
			return nil, reader.fail(fmt.Errorf("%q opens no section, variable or comment", c))
		}
	}
}

// configReader reads a config file's bytes as git does: a CRLF reads as a newline, and the end as a final newline.
type configReader struct {
	content []byte
	at      int
	// eof is set once the end of content was read.
	eof bool
	// nextLine is the line of the next byte, and line that of the byte last read.
	nextLine, line int
}

// next answers the next byte, a newline at the end of content.
func (reader *configReader) next() byte {
	reader.line = reader.nextLine
	if reader.at >= len(reader.content) {
		reader.eof = true
		return '\n'
	}
	c := reader.content[reader.at]
	reader.at++
	if c == '\r' && reader.at < len(reader.content) && reader.content[reader.at] == '\n' {
		reader.at++
		c = '\n'
	}
	if c == '\n' {
		reader.nextLine++
	}
	return c
}

// fail answers err with the line of the byte last read.
func (reader *configReader) fail(err error) error {
	return fmt.Errorf("line %d: %w", reader.line, err)
}

// sectionHeader reads a section header after its `[`, and answers its section lower-cased, with a quoted subsection.
func (reader *configReader) sectionHeader() (string, error) {
	var name []byte
	for {
		c := reader.next()
		switch {
		case reader.eof:
			return "", errors.New("a section header is not closed")
		case c == ']':
			if len(name) == 0 {
				return "", errors.New("a section header names no section")
			}
			return string(name), nil
		case isConfigSpace(c):
			return reader.subsection(name, c)
		case isKeyChar(c) || c == '.':
			name = append(name, lowerASCII(c))
		default:
			return "", fmt.Errorf("a section header holds %q", c)
		}
	}
}

// subsection reads the quoted subsection of a section header, from c, the space after the section's name.
// It answers the section and the subsection, joined by a dot.
func (reader *configReader) subsection(section []byte, c byte) (string, error) {
	errNotClosed := errors.New("a section header is not closed")
	for isConfigSpace(c) {
		if c == '\n' {
			return "", errNotClosed
		}
		c = reader.next()
	}
	if c != '"' {
		return "", errors.New("a subsection is not quoted")
	}
	var name []byte
	for {
		c := reader.next()
		if c == '\n' {
			return "", errNotClosed
		}
		if c == '"' {
			break
		}
		if c == '\\' {
			if c = reader.next(); c == '\n' {
				return "", errNotClosed
			}
		}
		name = append(name, c)
	}
	if reader.next() != ']' {
		return "", errors.New("a section header does not close after its subsection")
	}
	return string(section) + "." + string(name), nil
}

// variable reads a variable from first, the letter that opens its name, through the end of its line.
// It answers the variable with its name lower-cased and no section.
func (reader *configReader) variable(first byte) (configEntry, error) {
	name := []byte{lowerASCII(first)}
	c := reader.next()
	for ; !reader.eof && isKeyChar(c); c = reader.next() {
		name = append(name, lowerASCII(c))
	}
	for c == ' ' || c == '\t' {
		c = reader.next()
	}
	if c == '\n' {
		return configEntry{name: string(name)}, nil
	}
	if c != '=' {
		return configEntry{}, fmt.Errorf("the variable %s is followed by %q, not =", name, c)
	}
	value, err := reader.value()
	if err != nil {
		return configEntry{}, err
	}
	return configEntry{name: string(name), value: value, set: true}, nil
}

// value reads a variable's value after its `=`, through the end of its line or of the lines it continues on.
// Space outside quotes is dropped at either end of the value, and a comment outside quotes ends it.
func (reader *configReader) value() (string, error) {
	var value []byte
	quoted, comment := false, false
	// trim is the length the value takes without the space read last outside quotes, or -1 after anything else.
	trim := -1
	for {
		c := reader.next()
		if c == '\n' {
			if quoted {
				return "", errors.New("a quoted value is not closed")
			}
			if trim >= 0 {
				value = value[:trim]
			}
			return string(value), nil
		}
		if comment {
			continue
		}
		if isConfigSpace(c) && !quoted {
			if trim < 0 {
				trim = len(value)
			}
			if len(value) > 0 {
				value = append(value, c)
			}
			continue
		}
		if !quoted && (c == '#' || c == ';') {
			comment = true
			continue
		}
		trim = -1
		switch c {
		case '\\':
			c = reader.next()
			switch c {
			case '\n':
				continue
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'n':
				c = '\n'
			case '\\', '"':
			default:
				return "", fmt.Errorf("a value holds the unknown escape \\%c", c)
			}
		case '"':
			quoted = !quoted
			continue
		}
		value = append(value, c)
	}
}

// isConfigSpace reports whether c is space as C's isspace takes it, which git's config parser uses.
func isConfigSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// isASCIILetter reports whether c is an ASCII letter.
func isASCIILetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// isKeyChar reports whether c may stand in a section or variable name: an ASCII letter or digit, or `-`.
func isKeyChar(c byte) bool {
	return isASCIILetter(c) || '0' <= c && c <= '9' || c == '-'
}

// lowerASCII answers c lower-cased where it is an ASCII capital.
func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// homeDirectories expands the `~` that opens a pathname value.
type homeDirectories struct {
	// home is the directory `~/` stands for.
	home string
	// lookup answers the home directory of the named user, which `~<user>/` stands for.
	lookup func(name string) (string, error)
}

// hostHomeDirectories answers the home directories of this process: `$HOME`, and each user's in the user database.
func hostHomeDirectories() homeDirectories {
	return homeDirectories{home: os.Getenv("HOME"), lookup: func(name string) (string, error) {
		found, err := user.Lookup(name)
		if err != nil {
			return "", err
		}
		return found.HomeDir, nil
	}}
}

// expand answers value with an opening `~/` or `~<user>/` expanded, as git expands a pathname.
// skip is set for a value opening `%(prefix)/`, which names a path under git's install prefix.
// It fails for an unknown user, and for `~/` where no home is set.
func (homes homeDirectories) expand(value string) (path string, skip bool, err error) {
	if strings.HasPrefix(value, installPrefix) {
		return "", true, nil
	}
	rest, tilde := strings.CutPrefix(value, "~")
	if !tilde {
		return value, false, nil
	}
	name, _, _ := strings.Cut(rest, "/")
	home := homes.home
	if name != "" {
		if home, err = homes.lookup(name); err != nil {
			return "", false, err
		}
	} else if home == "" {
		return "", false, errors.New("HOME is not set")
	}
	return home + strings.TrimPrefix(rest, name), false, nil
}

// configPaths are the paths one config file's keys name.
type configPaths struct {
	// includes are the files include.path and includeIf.<condition>.path name, whatever the condition.
	// Each is resolved against the config file's directory.
	includes []string
	// hooksPaths are the values of core.hooksPath, expanded, with `:(optional)` stripped; a relative one stays relative.
	hooksPaths []string
}

// readConfigPaths parses content, a config file in dir, and answers the paths its keys name.
// An include path opening `:(optional)` names two files: the literal name, and the name with the prefix stripped.
// A value opening `%(prefix)/` names none, and an empty or bare one none either.
// Nor does one of 4096 bytes or more, since the kernel opens no path that long.
// It fails where parseConfig does, and where a value's `~` names an unknown user.
func readConfigPaths(content []byte, dir string, homes homeDirectories) (configPaths, error) {
	entries, err := parseConfig(content)
	if err != nil {
		return configPaths{}, err
	}
	var found configPaths
	for _, entry := range entries {
		if !entry.set || entry.value == "" {
			continue
		}
		var values []string
		isHooksPath := entry.section == "core" && entry.name == "hookspath"
		switch {
		case isHooksPath:
			values = []string{strings.TrimPrefix(entry.value, optionalPrefix)}
		case entry.isIncludePath():
			values = []string{entry.value}
			if stripped, optional := strings.CutPrefix(entry.value, optionalPrefix); optional {
				values = append(values, stripped)
			}
		default:
			continue
		}
		for _, value := range values {
			// Resolving a path costs the square of its length, so a long one is dropped before it is resolved.
			if value == "" || len(value) >= maxPathLength {
				continue
			}
			path, skip, err := homes.expand(value)
			if err != nil {
				return configPaths{}, fmt.Errorf("expand %s.%s = %s: %w", entry.section, entry.name, value, err)
			}
			if skip {
				continue
			}
			if isHooksPath {
				found.hooksPaths = append(found.hooksPaths, path)
				continue
			}
			found.includes = append(found.includes, joinRelative(dir, path))
		}
	}
	return found, nil
}

// isIncludePath reports whether entry is include.path or includeIf.<condition>.path.
func (entry configEntry) isIncludePath() bool {
	return entry.name == "path" && (entry.section == "include" || strings.HasPrefix(entry.section, "includeif."))
}

// worktreesNamedIn answers the work trees gitDir's own files name, each value resolved against gitDir.
// It takes the last core.worktree of config and the last of config.worktree.
// git expands nothing in the value and takes none from an included file.
// A file that cannot be read or parsed, or is larger than 16 MiB, names none.
func worktreesNamedIn(gitDir string) []string {
	var worktrees []string
	for _, file := range []string{"config", "config.worktree"} {
		content, err := readThroughLink(filepath.Join(gitDir, file))
		if err != nil || len(content) > maxHashedSize {
			continue
		}
		entries, err := parseConfig(content)
		if err != nil {
			continue
		}
		last := ""
		for _, entry := range entries {
			if entry.section == "core" && entry.name == "worktree" && entry.value != "" {
				last = entry.value
			}
		}
		if last != "" {
			worktrees = append(worktrees, joinRelative(gitDir, last))
		}
	}
	return worktrees
}

// follower follows a git directory's config files to the paths their keys name.
type follower struct {
	homes homeDirectories
	// strict makes the follow fail at a config file that cannot be read or parsed or is larger than 16 MiB.
	// It also makes an include chain that loops or runs deeper than maxIncludeDepth fail it, and an unknown user.
	// Otherwise each passes over the file it is met in.
	// A follow past maxIncludeFollows or maxIncludeBytes fails whether strict or not.
	strict bool
}

// namedPaths are the redirect paths a git directory's config files name.
type namedPaths struct {
	// files are the included files, each once.
	files []string
	// hookDirectories are the directories core.hooksPath names, each once.
	hookDirectories []string
}

// namedPaths follows gitDir's config and config.worktree, and each file they include in turn, missing ones passed over.
// bases are the directories a relative core.hooksPath resolves against.
// A failure names a file, and comes with the paths found up to it.
func (f follower) namedPaths(gitDir string, bases []string) (namedPaths, error) {
	walk := &includeWalk{
		follower: f, config: filepath.Join(gitDir, "config"), followed: map[followedFile]bool{}, listed: map[string]bool{},
	}
	var failure error
	for _, name := range []string{"config", "config.worktree"} {
		if failure = walk.follow(filepath.Join(gitDir, name), nil); failure != nil {
			break
		}
	}
	found := namedPaths{files: walk.files}
	for _, hooksPath := range walk.hooksPaths {
		if filepath.IsAbs(hooksPath) {
			found.hookDirectories = append(found.hookDirectories, filepath.Clean(hooksPath))
			continue
		}
		for _, base := range bases {
			found.hookDirectories = append(found.hookDirectories, joinRelative(base, hooksPath))
		}
	}
	slices.Sort(found.hookDirectories)
	found.hookDirectories = slices.Compact(found.hookDirectories)
	return found, failure
}

// followedFile is a file followed at one depth, the length of the include chain that led to it.
type followedFile struct {
	name  string
	depth int
}

// includeWalk is one follow of a git directory's config files.
type includeWalk struct {
	follower
	// config is the git directory's config file, which a failure at a bound names.
	config string
	// follows counts the includes met, and read the bytes read of included files.
	follows, read int
	// followed holds each file already followed, at each depth it was followed at:
	// the same file met deeper may carry its includes past maxIncludeDepth.
	followed map[followedFile]bool
	// listed holds each path in files.
	listed     map[string]bool
	files      []string
	hooksPaths []string
}

// follow parses file, included through chain, and follows each file it includes.
// A file is told apart by its name in its directory with that directory's links resolved.
// So links to a directory neither hide a loop nor multiply the files followed.
// A file's relative includes resolve against that resolved directory.
// So what they name does not depend on which spelling of the file was followed.
func (walk *includeWalk) follow(file string, chain []string) error {
	// Links to one file give it any number of names, so the work is bounded by count and size, not by the files there are.
	included := len(chain) > 0
	if included {
		walk.follows++
	}
	if walk.follows > maxIncludeFollows {
		return fmt.Errorf("the includes of %s name more than %d files", walk.config, maxIncludeFollows)
	}
	dir := filepath.Dir(file)
	// A directory that does not resolve stays as spelled, and the read below judges the file.
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	name := filepath.Join(dir, filepath.Base(file))
	if slices.Contains(chain, name) {
		if walk.strict {
			return fmt.Errorf("the includes of %s loop back to it", file)
		}
		return nil
	}
	at := followedFile{name: name, depth: len(chain)}
	if walk.followed[at] {
		return nil
	}
	walk.followed[at] = true
	content, err := readThroughLink(file)
	if isMissing(err) || err == errNotRegular {
		return nil
	}
	if included {
		walk.read += len(content)
	}
	if walk.read > maxIncludeBytes {
		return fmt.Errorf("the includes of %s hold more than %d MiB", walk.config, maxIncludeBytes>>20)
	}
	if err == nil && len(chain) > maxIncludeDepth {
		if walk.strict {
			return fmt.Errorf("%s lies more than %d includes deep", file, maxIncludeDepth)
		}
		return nil
	}
	if err == nil && len(content) > maxHashedSize {
		err = errors.New("is larger than 16 MiB")
	}
	var paths configPaths
	if err == nil {
		paths, err = readConfigPaths(content, dir, walk.homes)
	}
	if err != nil {
		if walk.strict {
			return fmt.Errorf("parse %s: %w", file, err)
		}
		return nil
	}
	walk.hooksPaths = append(walk.hooksPaths, paths.hooksPaths...)
	chain = append(slices.Clip(chain), name)
	for _, include := range paths.includes {
		if !walk.listed[include] {
			walk.listed[include] = true
			walk.files = append(walk.files, include)
		}
		if err := walk.follow(include, chain); err != nil {
			return err
		}
	}
	return nil
}

// pathspecs.go reads the paths of a request as git does, with the signs that give a path another meaning.

package door

import (
	"path/filepath"
	"strings"
)

// wildcards holds the signs that make git match a path as a pattern.
const wildcards = `*?[\`

// everything is the path that stands for the whole checkout.
const everything = ":/"

// pathspec is a path as git takes it on its command line.
type pathspec struct {
	// written is the path as the agent wrote it.
	written string
	// text is what follows the signs or words that begin with a colon.
	text string
	// excludes is true for a path that leaves out what it matches.
	excludes bool
	// isFromTop is true for a path that starts in the top folder, and not in the working folder.
	isFromTop bool
	// isLiteral is true when a wildcard in the text stands for itself.
	isLiteral bool
	// isOdd is true when a word gives the path a meaning that its text alone does not tell.
	isOdd bool
}

// readPathspec returns the path that written stands for.
func readPathspec(written string) pathspec {
	read := pathspec{written: written, text: written}
	magic, isMagic := strings.CutPrefix(written, ":")
	if !isMagic {
		return read
	}
	if long, isLong := strings.CutPrefix(magic, "("); isLong {
		words, text, _ := strings.Cut(long, ")")
		read.text = text
		for word := range strings.SplitSeq(words, ",") {
			switch word {
			case "exclude":
				read.excludes = true
			case "top":
				read.isFromTop = true
			case "literal":
				read.isLiteral = true
			case "glob", "":
			default:
				read.isOdd = true
			}
		}
		return read
	}
	rest := strings.TrimLeft(magic, "/!^")
	signs := magic[:len(magic)-len(rest)]
	read.text = strings.TrimPrefix(rest, ":")
	read.excludes = strings.ContainsAny(signs, "!^")
	read.isFromTop = strings.Contains(signs, "/")
	return read
}

// fixedPart returns the full path of the last folder before the first wildcard, for a path seen from the folder given.
// Without a wildcard it returns the full path of all of it, and isWhole is true.
func (spec pathspec) fixedPart(folder string) (path string, isWhole bool) {
	part, isWhole := spec.text, true
	if at := strings.IndexAny(part, wildcards); at >= 0 && !spec.isLiteral {
		part, isWhole = part[:strings.LastIndexByte(part[:at], '/')+1], false
	}
	if filepath.IsAbs(part) {
		return filepath.Clean(part), isWhole
	}
	return filepath.Join(folder, part), isWhole
}

// writtenOf returns the paths as the agent wrote them.
func writtenOf(specs []pathspec) []string {
	written := make([]string, len(specs))
	for i, spec := range specs {
		written[i] = spec.written
	}
	return written
}

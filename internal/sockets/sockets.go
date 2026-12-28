// Package sockets finds the sockets of programs outside that lie in what a tent shows, and that no line opens.
// It asks the kernel which sockets there are, and never searches a folder.
package sockets

import (
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// listFile holds the kernel's list of the sockets in this process's own network.
const listFile = "/proc/net/unix"

// longestPath is the most bytes that the path of a socket has.
const longestPath = 108

// Covered returns the looked-up paths of the sockets that a tent with list must cover, sorted.
// They are those that lie there now, in a folder that the list opens, and that no line under sockets opens.
// A socket that the kernel lists by a relative path, or by a name it no longer has, is not among them.
func Covered(list place.List) ([]string, error) {
	content, err := os.ReadFile(listFile)
	if err != nil {
		return nil, err
	}
	var covered []string
	for _, path := range slices.Concat(boundPaths(string(content)), joinedPaths(string(content))) {
		found, err := safepath.LookUp(path)
		// A socket that is listed by a path that leads nowhere for this user can still lie in an open folder.
		// Nothing tells where it lies.
		if err != nil || !found.Exists || !shows(list, found.Path) || list.OpensSockets(found.Path) {
			continue
		}
		if info, err := os.Lstat(found.Path); err == nil && info.Mode()&fs.ModeSocket != 0 {
			covered = append(covered, found.Path)
		}
	}
	slices.Sort(covered)
	return slices.Compact(covered), nil
}

// boundPaths returns each full path in the kernel's list once.
func boundPaths(content string) []string {
	var paths []string
	starts := entryStarts(content)
	for i, start := range starts {
		end := len(content)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		// The kernel writes a path as it is, so it can go over several lines.
		if path := strings.TrimSuffix(content[start[1]:end], "\n"); strings.HasPrefix(path, "/") {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// joinedPaths returns each full path that the kernel's list holds when some of its entries are part of a path.
// The name of a folder can hold a line of an entry's shape, and nothing tells such a line from a real entry.
func joinedPaths(content string) []string {
	var paths []string
	starts := entryStarts(content)
	for i, start := range starts {
		for next := i + 2; next <= len(starts); next++ {
			end := len(content)
			if next < len(starts) {
				end = starts[next][0]
			}
			path := strings.TrimSuffix(content[start[1]:end], "\n")
			if !strings.HasPrefix(path, "/") || len(path) > longestPath {
				break
			}
			paths = append(paths, path)
		}
	}
	return paths
}

// entryStarts returns the start of each line that opens an entry of the kernel's list.
// With each start it returns the offset where that entry's path begins.
// A later line of the same shape opens an entry of its own, even where it stands inside a path.
func entryStarts(content string) [][2]int {
	var starts [][2]int
	for offset := 0; offset < len(content); {
		line := content[offset:]
		if newline := strings.IndexByte(line, '\n'); newline >= 0 {
			line = line[:newline]
		}
		if path, opens := entryPrefix(line); opens {
			starts = append(starts, [2]int{offset, offset + path})
		}
		offset += len(line) + 1
	}
	return starts
}

// entryPrefix reports whether line opens an entry of the kernel's list, and returns where its path begins.
// A line opens an entry when it holds the fields that stand before a path in the kernel's list:
// a lowercase-hex number and a colon, then four hexadecimal fields, a one-byte field and the inode.
// The path begins after the space that follows the inode, or at the line's end when the inode ends the line.
func entryPrefix(line string) (int, bool) {
	i := 0
	for i < len(line) && isLowerHex(line[i]) {
		i++
	}
	if i == 0 || !strings.HasPrefix(line[i:], ": ") {
		return 0, false
	}
	i += len(": ")
	for _, width := range [...]int{8, 8, 8, 4} {
		if !isUpperHexRun(line[i:], width) {
			return 0, false
		}
		i += width
		if i >= len(line) || line[i] != ' ' {
			return 0, false
		}
		i++
	}
	if !isUpperHexRun(line[i:], 2) {
		return 0, false
	}
	i += 2
	beforeSpaces := i
	for i < len(line) && line[i] == ' ' {
		i++
	}
	if i == beforeSpaces {
		return 0, false
	}
	beforeInode := i
	for i < len(line) && '0' <= line[i] && line[i] <= '9' {
		i++
	}
	if i == beforeInode {
		return 0, false
	}
	if i == len(line) {
		return i, true
	}
	if line[i] == ' ' {
		return i + 1, true
	}
	return 0, false
}

// isUpperHexRun reports whether the first n bytes of s are each a digit 0 to 9 or an uppercase letter A to F.
func isUpperHexRun(s string, n int) bool {
	if len(s) < n {
		return false
	}
	for i := range n {
		if c := s[i]; !('0' <= c && c <= '9') && !('A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// isLowerHex reports whether b is a digit 0 to 9 or a lowercase letter a to f.
func isLowerHex(b byte) bool {
	return '0' <= b && b <= '9' || 'a' <= b && b <= 'f'
}

// shows reports whether a tent with list holds the real file at a looked-up path.
func shows(list place.List, path string) bool {
	around, isDecided := list.Decide(path)
	return isDecided && (around.Kind == place.Read || around.Kind == place.Write || around.Kind == place.Locked)
}

// Package sockets finds the sockets of programs outside that lie in what a tent shows, and that no line opens.
// It asks the kernel which sockets there are, and never searches a folder.
package sockets

import (
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// listFile holds the kernel's list of the sockets in this process's own network.
const listFile = "/proc/net/unix"

// entryStart matches what stands before the path in an entry of the list.
var entryStart = regexp.MustCompile(`(?m)^[0-9a-f]+: [0-9A-F]{8} [0-9A-F]{8} [0-9A-F]{8} [0-9A-F]{4} [0-9A-F]{2} +[0-9]+(?: |$)`)

// Covered returns the looked-up paths of the sockets that a tent with list must cover, sorted.
// They are those that lie there now, in a folder that the list opens, and that no line under sockets opens.
// A socket that the kernel lists by a relative path, or by a name it no longer has, is not among them.
func Covered(list place.List) ([]string, error) {
	content, err := os.ReadFile(listFile)
	if err != nil {
		return nil, err
	}
	var covered []string
	for _, path := range boundPaths(string(content)) {
		found, err := safepath.LookUp(path)
		// What this user cannot look up, no program in a tent can reach either.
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
	entries := entryStart.FindAllStringIndex(content, -1)
	for i, entry := range entries {
		end := len(content)
		if i+1 < len(entries) {
			end = entries[i+1][0]
		}
		// The kernel writes a path as it is, so it can go over several lines.
		if path := strings.TrimSuffix(content[entry[1]:end], "\n"); strings.HasPrefix(path, "/") {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// shows reports whether a tent with list holds the real file at a looked-up path.
func shows(list place.List, path string) bool {
	around, isDecided := list.Decide(path)
	return isDecided && (around.Kind == place.Read || around.Kind == place.Write || around.Kind == place.Locked)
}

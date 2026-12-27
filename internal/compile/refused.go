// refused.go holds the places that no line can open or close.
// It also refuses the lines under write that lead to a protected name.

package compile

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// refusedPaths holds the places that tenter makes for every tent. A line can still name what lies in the folders.
var refusedPaths = []string{"/", "/etc", "/run", "/run/user", "/tmp", "/etc/passwd", "/etc/group", "/etc/hosts", "/etc/gitconfig"}

// refusedTrees holds the places that no line can name, nor anything in them.
var refusedTrees = []string{"/proc", "/dev", "/run/tenter", "/etc/tenter"}

// writtenPath is where the names that a line under write writes out lead.
type writtenPath struct {
	line policy.PathLine
	// path is looked up. For a line with a * it is the folder that the names before the first * lead to.
	path string
}

// refusedPlace returns the place of tenter's own that path is or lies in, and nothing when lines can name path.
func (c *compiler) refusedPlace(path string) string {
	if slices.Contains(refusedPaths, path) {
		return path
	}
	for _, tree := range append([]string{c.runtimeFolder}, refusedTrees...) {
		if place.Covers(tree, path) {
			return tree
		}
	}
	names := namesOf(path)
	if len(names) < 3 || names[0] != "run" || names[1] != "user" || strings.Trim(names[2], "0123456789") != "" {
		return ""
	}
	if len(names) == 3 {
		return path
	}
	if names[3] == "tenter" {
		return "/" + strings.Join(names[:4], "/")
	}
	return ""
}

// refusedReason says why no line can name path, which lies in refused.
func refusedReason(path, refused string) string {
	if path == refused {
		return path + " is a place that tenter makes for every tent, so no line can name it"
	}
	return path + " lies in " + refused + ", which tenter makes for every tent, so no line can name it"
}

// checkProtectedWrites refuses a line under write that leads into a .git, wherever that lies.
// It also refuses one that leads to a protected name in a folder the policy opens.
func (c *compiler) checkProtectedWrites() error {
	for _, written := range c.written {
		if slices.Contains(namesOf(written.path), gitName) {
			return written.line.Refuse(written.path + " lies in a " + gitName + ", which nothing opens for writing")
		}
		folder := "/"
		for _, name := range namesOf(written.path) {
			if policy.IsProtected(name) && !c.isOpened(name) && c.isOpenedByPolicy(folder) {
				return written.line.Refuse(written.path + " leads to " + name +
					", a name that tenter protects, which only its bare name opens, as in write: [.vscode]")
			}
			folder = filepath.Join(folder, name)
		}
	}
	return nil
}

// isOpenedByPolicy reports whether the policy itself opens path, or a folder around it that nothing closes on the way.
func (c *compiler) isOpenedByPolicy(path string) bool {
	for {
		isOpen, byPolicy := c.opens(path)
		if isOpen && byPolicy {
			return true
		}
		if !isOpen && len(c.rules[path]) > 0 || path == "/" {
			return false
		}
		path = filepath.Dir(path)
	}
}

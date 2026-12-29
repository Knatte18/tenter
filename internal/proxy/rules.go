// rules.go holds what a request is judged by that a policy is checked against too:
// the form of a host name, the default port, and which parts of a path are ambiguous.

package proxy

import (
	"regexp"
	"slices"
	"strings"
)

// usualPort is the port of a line under network that names none, which is that of encrypted web pages.
const usualPort = 443

var hostForm = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]*[a-z0-9_])?\.)+[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?$`)

// isHost reports whether a line under network can hold host, which must be in small letters and without a port.
func isHost(text string) bool {
	last := text[strings.LastIndexByte(text, '.')+1:]
	return hostForm.MatchString(text) && strings.Trim(last, "0123456789") != ""
}

// hasAmbiguousPart reports whether a part of path is . or .., or has one of these or nothing before its first ;.
// Some servers drop a ; and what follows it in a part, and then take such a path for another.
func hasAmbiguousPart(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool {
		name, _, hasParameters := strings.Cut(part, ";")
		return name == "." || name == ".." || name == "" && hasParameters
	})
}

// own.go names what every tent has of its own, and refuses a list that would hide it.

package place

import (
	"fmt"
	"slices"
)

// SocketFolder is where the sockets that lead out of the tent lie in it.
const SocketFolder = "/run/tenter/sockets"

// ExplanationFile tells the agent about the tent, and shows tenter itself that it runs in one.
const ExplanationFile = "/etc/tenter"

// ownFile is where the file of the tent's first program lies in the tent.
const ownFile = "/run/tenter/tenter"

// CheckOwnPlaces refuses a list that opens what every tent must have its own of.
func CheckOwnPlaces(list List) error {
	for _, one := range list.Places {
		if !one.Kind.IsReadable() {
			continue
		}
		covers := func(own string) bool { return Covers(one.Path, own) }
		own := []string{"/proc", "/dev", ExplanationFile, ownFile, SocketFolder, CertificatesFile}
		if slices.ContainsFunc(own, covers) || Covers("/proc", one.Path) {
			return fmt.Errorf("%s:%d: the line opens %s, where each tent has files of its own: open only what you need in it",
				one.Decider.File, one.Decider.Line, one.Path)
		}
	}
	return nil
}

// input.go turns what tenter knows about a tent, its user and the machine into the list that the tent is made from.

package handover

import (
	"slices"

	"github.com/Knatte18/tenter/internal/place"
)

// User is the user who owns the tent.
type User struct {
	Name string
	// Number and Group are those the user has outside.
	Number int
	Group  int
	// Home is the full path of the home folder.
	Home string
}

// Input is what a tent is made from.
type Input struct {
	// Bwrap is the full path of bwrap, which must lie where no agent can write.
	Bwrap string
	// Filter is the system call filter, in the kernel's own format.
	Filter []byte
	List   place.List
	// IsReadOnly leaves nothing in the tent that can be written in, its own /tmp, /dev and home folder included.
	// List must then open nothing for writing, and hold no PutIn in a folder that it opens.
	IsReadOnly bool
	// SystemLinks holds the paths that are links in every tent when they are links outside.
	SystemLinks []string
	User        User
	// Explanation is the content of /etc/tenter, for the agent to read.
	Explanation string
	// Certificates is the content of place.CertificatesFile. When it is empty, the tent has no such file.
	Certificates []byte
	// Git is the looked-up path of the file that the name git leads to in the tent.
	// The git shim lies there in the tent, and the real git elsewhere. When it is empty, the tent has no git.
	Git string
	// GitConfig is the content of /etc/gitconfig. When it is empty, the tent has no such file.
	GitConfig string
	// Program is nil when the tent is made, checked and ended, or takes orders.
	Program *Program
	// ReplacesFirst makes the program take the place of the tent's first one. The program's path must then be full.
	ReplacesFirst bool
	// SocketFolder is the looked-up path of the folder with the sockets that lead out of the tent.
	// When it is empty, the tent has no way out.
	SocketFolder string
	// Relays lead from ports in the tent to sockets, each of which is named as it is in SocketFolder.
	Relays []Relay
}

// ListOf returns the list of the tent that input describes, with no files to tell about it and no command for its end.
// The links outside are read as they are now.
func ListOf(input Input) (List, error) {
	if err := place.CheckOwnPlaces(input.List); err != nil {
		return List{}, err
	}
	ground, err := input.ground()
	if err != nil {
		return List{}, err
	}
	return List{
		Bwrap:         input.Bwrap,
		Filter:        input.Filter,
		Places:        slices.Concat(input.List.Places, ground.Links),
		Home:          ground.Home,
		Files:         ground.Files,
		Environment:   input.List.Environment,
		SearchPath:    input.List.SearchPath,
		StartFolder:   input.List.StartFolder,
		Program:       input.Program,
		SocketFolder:  input.SocketFolder,
		Relays:        input.Relays,
		Git:           input.Git,
		ReplacesFirst: input.ReplacesFirst,
		IsReadOnly:    input.IsReadOnly,
	}, nil
}

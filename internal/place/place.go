// Package place holds the finished list: everything one tent opens, closes and is started with.
// It also gives the list its form in a file, where every name is kept byte for byte.
package place

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"slices"
	"strings"
)

// fileVersion is the version of the list's form in a file, and changes whenever a field gets another meaning.
const fileVersion = 1

// Kind says what a tent does with a place.
type Kind int

// The kinds of a place.
const (
	// Read is a file or folder that can be read.
	Read Kind = iota + 1
	// Write is a file or folder that can be read and changed.
	Write
	ClosedFolder
	ClosedFile
	// Locked is a name that tenter protects, which can be read whatever lies around it, and not changed.
	Locked
	// Link is a symbolic link that is made in the tent as it is outside.
	Link
	// PutIn is a ready-made file, of which each tent has a copy of its own.
	PutIn
)

// IsReadable reports whether what lies in a place of the kind can be read.
func (kind Kind) IsReadable() bool {
	return kind == Read || kind == Write || kind == Locked || kind == PutIn
}

// Position is a line of a policy or a pack.
// The zero value stands for a rule of tenter's own.
type Position struct {
	File string
	// Line counts from 1, and is 0 when only the file is known.
	Line int
}

// Place is a path that differs from what lies around it.
// It decides for everything below it, down to the next place.
type Place struct {
	// Path is looked up, so no part of it is a link, but for the last part of a Link.
	Path string
	Kind Kind
	// Decider is the line that decided the kind.
	Decider Position
	// Target is what a Link holds, as it stands on the disk.
	Target string
	// Content is what a PutIn holds.
	Content []byte
}

// Skipped is a line, or a name in one, that opens and closes nothing.
type Skipped struct {
	Position
	// InPolicy is true for a line of the policy itself, and false for one of a pack.
	InPolicy bool
	// Key is the key the line stands under, such as read.
	Key string
	// Text is the line as written.
	Text   string
	Reason string
}

// Folder is a folder that must be made before the tent is.
// The folders above it may be missing too.
type Folder struct {
	Path    string
	Decider Position
}

// Repository is a git repository, or a worktree or submodule of one, that was found in the open folders.
type Repository struct {
	// Folder is the top folder of the checked-out files, and empty when there are none.
	Folder string
	// GitFolder is the git folder of this checkout. For a worktree it lies in CommonFolder.
	GitFolder string
	// CommonFolder is the git folder that holds the history, and equals GitFolder but for a worktree.
	CommonFolder string
}

// Variable is an environment variable of the tent.
type Variable struct {
	Name  string
	Value string
}

// Program is a program that a line lists by name, and that the tent holds.
type Program struct {
	Name string
	// Path is where the name was found, before any link is followed.
	Path string
}

// ProxyPort is the port of the tent's own address 127.0.0.1 that leads to the proxy.
// It lies below the range that the kernel takes ports from by itself.
const ProxyPort = 28128

// Address is an open network address, which covers the names below it too.
type Address struct {
	// Host is in small letters.
	Host    string
	Port    int
	Decider Position
}

// List is the finished list of one tent.
type List struct {
	// Places are sorted by path, and no two have the same.
	Places        []Place
	Skipped       []Skipped
	FoldersToMake []Folder
	Repositories  []Repository
	// Notes are told to the user when the tent is started, each as one line.
	Notes []string
	// Environment holds every variable of the tent but PATH.
	Environment []Variable
	// SearchPath holds the folders of PATH in the tent.
	SearchPath []string
	Programs   []Program
	// StartFolder is the looked-up path of the folder the program starts in. The tent need not open it.
	StartFolder string
	// ProtectedNames holds the path of each protected name that was found in what the list opens, locked or not.
	ProtectedNames []string
	// PolicyFolders holds the path of everything that the policy itself opens, and not only a pack.
	// What lies in such a folder is not named by itself.
	PolicyFolders []string
	// Network holds the open addresses, and no two have the same host and port.
	Network []Address
	// EveryAddress is true when every address on the internet is open, whatever Network holds.
	EveryAddress bool
}

// OpensAddress reports whether the list opens a port of host, which must be in small letters.
func (list List) OpensAddress(host string, port int) bool {
	return list.EveryAddress || slices.ContainsFunc(list.Network, func(open Address) bool {
		return port == open.Port && (host == open.Host || strings.HasSuffix(host, "."+open.Host))
	})
}

// Decide returns the place that decides for path, and false when nothing opens or closes it.
// The path must be looked up.
func (list List) Decide(path string) (Place, bool) {
	var nearest Place
	for _, place := range list.Places {
		if len(place.Path) > len(nearest.Path) && Covers(place.Path, path) {
			nearest = place
		}
	}
	return nearest, nearest.Path != ""
}

// HasLink reports whether the link at path is there in the tent.
// The folder the link lies in must be looked up.
func (list List) HasLink(path string) bool {
	place, found := list.Decide(path)
	return found && (place.Kind.IsReadable() || place.Kind == Link && place.Path == path)
}

// HasOpenPlaceBelow reports whether something that is not closed lies below folder.
func (list List) HasOpenPlaceBelow(folder string) bool {
	for _, place := range list.Places {
		if place.Path != folder && place.Kind != ClosedFolder && place.Kind != ClosedFile && Covers(folder, place.Path) {
			return true
		}
	}
	return false
}

// Covers reports whether inner is outer or lies in it.
// Both must be full paths without a slash at the end.
func Covers(outer, inner string) bool {
	return inner == outer || strings.HasPrefix(inner, strings.TrimSuffix(outer, "/")+"/")
}

// file is the list's form in a file.
type file struct {
	Version int
	List    List
}

// Encode returns the list in its form in a file.
func (list List) Encode() ([]byte, error) {
	var content bytes.Buffer
	err := gob.NewEncoder(&content).Encode(file{Version: fileVersion, List: list})
	return content.Bytes(), err
}

// Decode returns the list that content holds in its form in a file.
func Decode(content []byte) (List, error) {
	var read file
	if err := gob.NewDecoder(bytes.NewReader(content)).Decode(&read); err != nil {
		return List{}, fmt.Errorf("the finished list cannot be read: %w", err)
	}
	if read.Version != fileVersion {
		return List{}, fmt.Errorf("the finished list was written by another version of tenter, in form %d and not %d",
			read.Version, fileVersion)
	}
	return read.List, nil
}

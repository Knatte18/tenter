// Package place holds the finished list: everything one tent opens, closes and is started with.
// It also gives the list its form in a file, where every name is kept byte for byte.
package place

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// The versions of the list's form in a file.
const (
	// fileVersion is the one that is written.
	// It changes when a field gets another meaning, and when a reader that does not know a new field would open too much.
	fileVersion = 6
	// oldestVersion is the oldest one that can still be read.
	// Form 1 had no Entries, and form 2 had no Trust, no Expires and no Logins.
	// Form 3 had no Renew, no Home, no OutsidePath and no Widest, and form 4 had no NarrowedByWrite.
	// Form 5 had no Sockets.
	oldestVersion = 1
)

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
	// EmptyFolder is an empty folder that can be read, in the place of the real one. No line gives this kind.
	EmptyFolder
	// Sockets is a folder that can be read, and whose sockets can be used.
	Sockets
)

// IsReadable reports whether what lies in a place of the kind can be read.
func (kind Kind) IsReadable() bool {
	return kind == Read || kind == Write || kind == Locked || kind == PutIn || kind == EmptyFolder || kind == Sockets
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
	// NarrowedByWrite is true when the lines open Folder for writing, and --write is why the list does not.
	NarrowedByWrite bool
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

// CertificatesFile is where the certificates that a variable under trust leads to lie in the tent.
// They are those of the machine and that of the camp.
const CertificatesFile = "/run/tenter/certificates.pem"

// Address is an open network address, which covers the names below it too.
type Address struct {
	// Host is in small letters.
	Host    string
	Port    int
	Decider Position
}

// Entry is an address with rules, which hold for that address and port alone, and not for the names below it.
// They win over every Address, and over a list that opens every address.
type Entry struct {
	// Host is in small letters.
	Host    string
	Port    int
	Decider Position
	// Variable is the variable of the tent that holds the LocalAddress. It is empty for an entry with Trust.
	Variable string
	// LocalPort is the port of the tent's own address 127.0.0.1 that leads to the proxy for this entry alone.
	// It is 0 for an entry with Trust.
	LocalPort int
	// Trust is the variable of the tent that holds the path of the CertificatesFile.
	// When it is set, programs connect to the address itself through the proxy, which ends the encryption.
	Trust string
	// Allow holds the only requests that are let through.
	Allow []Request
	// Login is nil when no login is put in.
	Login *Login
}

// LocalAddress returns the address that programs in the tent send their requests to.
func (entry Entry) LocalAddress() string {
	return fmt.Sprintf("http://127.0.0.1:%d", entry.LocalPort)
}

// Request is a kind of request that is let through.
type Request struct {
	Method string
	// Path begins with a slash. A part of it that is * stands for any one part that is not empty.
	Path string
}

// Login says where a real login lies outside the tent, and where it goes in a request.
type Login struct {
	// File is the looked-up path of the login file, which need not exist.
	File string
	// Key leads to the key in the file, one name for each level.
	Key []string
	// Header gets the key, and is written as in "X-Api-Key".
	Header string
	Adds   []AddedHeader
	// Expires leads to the end of the key in the file, one name for each level. When it is nil, the key has no known end.
	Expires []string
	// Renew is the command that renews the file outside the tents, one text for each word. It is nil when there is none.
	Renew []string
	// RenewEnvironment holds the variables that Renew gets beside HOME and PATH.
	RenewEnvironment []Variable
}

// AddedHeader is a header that gets a text from the login file.
type AddedHeader struct {
	// Name is written as in "X-Api-Key".
	Name string
	// Field leads to the text in the file, one name for each level.
	Field []string
}

// List is the finished list of one tent.
type List struct {
	// Places are sorted by path, and no two have the same.
	Places        []Place
	Skipped       []Skipped
	FoldersToMake []Folder
	Repositories  []Repository
	// Warnings are told to the user when the tent is started, each as one line. They are what the user should look at.
	Warnings []string
	// Notes are told in the same way, and are about what is as it should be.
	Notes []string
	// Environment holds every variable of the tent but PATH.
	Environment []Variable
	// SearchPath holds the folders of PATH in the tent.
	SearchPath []string
	Programs   []Program
	// StartFolder is the looked-up path of the folder the program starts in. The tent need not open it.
	StartFolder string
	// ProjectFolder is the looked-up path of the folder that the camp covers. It is empty in a list of form 1 or 2.
	ProjectFolder string
	// ProtectedNames holds the path of each protected name that was found in what the list opens, locked or not.
	ProtectedNames []string
	// PolicyFolders holds the path of everything that the policy itself opens, and not only a pack.
	// What lies in such a folder is not named by itself.
	PolicyFolders []string
	// Network holds the open addresses, and no two have the same host and port.
	Network []Address
	// EveryAddress is true when every address on the internet is open, whatever Network holds.
	EveryAddress bool
	// Entries holds the addresses with rules. No two have the same host and port.
	// No two without Trust have the same Variable or the same LocalPort.
	Entries []Entry
	// Logins holds each entry with a login as it is written, once for every file that has it.
	Logins WrittenLogins
	// FalseKey is what the tent has in place of every real key. It is empty when no entry has a Login.
	FalseKey string
	// Home is the full path of the home folder outside.
	Home string
	// OutsidePath is the value that PATH had outside when the tent was started.
	OutsidePath string
	// Widest holds what the lines open and close when --write narrows nothing. It holds no Link and no Content.
	// It has at least one place, but is empty in a list of an older form.
	Widest []Place
}

// EntryFor returns the entry for a port of host, which must be in small letters, and false when there is none.
func (list List) EntryFor(host string, port int) (Entry, bool) {
	at := slices.IndexFunc(list.Entries, func(entry Entry) bool { return entry.Host == host && entry.Port == port })
	if at < 0 {
		return Entry{}, false
	}
	return list.Entries[at], true
}

// OpensAddress reports whether the list opens a port of host without rules. The host must be in small letters.
// An entry for that host and port goes before what it says.
func (list List) OpensAddress(host string, port int) bool {
	return list.EveryAddress || slices.ContainsFunc(list.Network, func(open Address) bool {
		return port == open.Port && (host == open.Host || strings.HasSuffix(host, "."+open.Host))
	})
}

// Decide returns the place that decides for path, and false when nothing opens or closes it.
// The path must be looked up.
func (list List) Decide(path string) (Place, bool) {
	return nearestOf(list.Places, path)
}

// OpenForWriting returns the place that lets an agent write at path when --write narrows nothing.
// It reports false when none does. The path must be looked up, and need not exist.
func (list List) OpenForWriting(path string) (Place, bool) {
	nearest, isDecided := nearestOf(list.Widest, path)
	return nearest, isDecided && nearest.Kind == Write
}

// nearestOf returns the one of places that decides for path, and false when none does.
func nearestOf(places []Place, path string) (Place, bool) {
	var nearest Place
	for _, place := range places {
		if len(place.Path) > len(nearest.Path) && Covers(place.Path, path) {
			nearest = place
		}
	}
	return nearest, nearest.Path != ""
}

// OpensSockets reports whether path lies in a Sockets place, with nothing closed and nothing open for writing on the way.
// The path must be looked up.
func (list List) OpensSockets(path string) bool {
	for {
		around, isDecided := list.Decide(path)
		switch {
		case !isDecided || !around.Kind.IsReadable() || around.Kind == Write:
			return false
		case around.Kind == Sockets:
			return true
		case around.Path == "/":
			return false
		}
		path = filepath.Dir(around.Path)
	}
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
	if read.Version < oldestVersion || read.Version > fileVersion {
		return List{}, fmt.Errorf("the finished list was written by another version of tenter, in form %d and not %d",
			read.Version, fileVersion)
	}
	return read.List, nil
}

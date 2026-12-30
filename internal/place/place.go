// Package place holds what the finished list of a tent says about the network: the addresses that the tent opens.
// It also reads the form that this part of the list has, where every name is kept byte for byte.
package place

import (
	"slices"
	"strings"
)

// Position is a line of a policy or a pack.
// The zero value stands for a rule of tenter's own.
type Position struct {
	File string
	// Line counts from 1, and is 0 when only the file is known.
	Line int
}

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
	// Variable is the variable of the tent that holds the address http://127.0.0.1 with the LocalPort.
	// Programs send their requests to that address.
	// It is empty for an entry with Trust.
	Variable string
	// LocalPort is the port of the tent's own address 127.0.0.1 that leads to the proxy for this entry alone.
	// It is 0 for an entry with Trust.
	LocalPort int
	// Trust is the variable of the tent that holds the path of the certificates that programs trust there.
	// When it is set, programs connect to the address itself through the proxy, which ends the encryption.
	Trust string
	// Allow holds the only requests that are let through.
	Allow []Request
	// Login is nil when no login is put in.
	Login *Login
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
}

// AddedHeader is a header that gets a text from the login file.
type AddedHeader struct {
	// Name is written as in "X-Api-Key".
	Name string
	// Field leads to the text in the file, one name for each level.
	Field []string
}

// List is what the finished list of one tent says about the network.
type List struct {
	// StartFolder is the looked-up path of the folder the program starts in.
	StartFolder string
	// ProjectFolder is the looked-up path of the folder that the camp covers.
	ProjectFolder string
	// Network holds the open addresses, and no two have the same host and port.
	Network []Address
	// EveryAddress is true when every address on the internet is open, whatever Network holds.
	EveryAddress bool
	// Entries holds the addresses with rules. No two have the same host and port.
	// No two without Trust have the same Variable or the same LocalPort.
	Entries []Entry
	// FalseKey is what the tent has in place of every real key. It is empty when no entry has a Login.
	FalseKey string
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

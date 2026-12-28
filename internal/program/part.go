// part.go says what a part of the camp daemon is, and what it gets.

package program

import (
	"context"
	"net"

	"github.com/Knatte18/tenter/internal/place"
)

// Part serves the tents of a camp in one way, such as by carrying their traffic.
type Part interface {
	// SocketNames returns the names of the part's sockets in the socket folder of the tent that list is the finished list of.
	// No two sockets of a tent have the same, whichever parts they belong to.
	SocketNames(list place.List) []string
	// Start is called once, before any tent is served. After an error, the daemon does not serve.
	Start(given Given) error
	// Serve serves a tent, and has a goroutine of its own.
	// There is a listener for each of the part's sockets, in the order of their names.
	// Every connection to one comes from that tent.
	// When the tent ends, or the daemon is asked to end, ended is done and the listeners are closed.
	// The same tent is served again, with other listeners, by the camp's next daemon.
	// It must return soon after ended is done.
	Serve(ended context.Context, tent Tent, listeners []net.Listener)
	// Stop is called once after a Start without error, when no tent is served any longer.
	// It is called also when the daemon does not come to serve. The daemon waits for it before it ends.
	Stop()
}

// Tent is a live tent that a part serves.
type Tent struct {
	// List is the tent's finished list.
	List place.List
	// Bwrap and Git are the full paths of those programs outside, which no line of the policy lets an agent change.
	// Git is empty when the machine has none.
	Bwrap, Git string
	// Maker is the full path of the program that made the tent in the place of tenter, and empty when tenter did.
	Maker string
}

// Given is what a part gets from the daemon.
type Given struct {
	// Environment holds the variables that the camp was started with, each as NAME=value.
	// They are data: the daemon itself has none of them.
	Environment []string
	// CampFolder is the full path of the camp's folder, which no tent can reach and which goes with the camp.
	CampFolder string
	// Records is the .tenter folder of the camp's project.
	Records RecordsFolder
	// WaitForLogin waits until the expired key in the file of a login that has a Renew is renewed.
	// It returns nil when the file is worth reading again, and otherwise an error that says whether it can help to wait.
	WaitForLogin func(ctx context.Context, login *place.Login) error
	// Report writes a text in the camp's file of faults.
	// The text must hold no key, no header and no output of a program.
	Report func(text string)
}

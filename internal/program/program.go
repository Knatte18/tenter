// Package program holds what the proxy, which helps the camp daemon, shares with it:
// the messages between the two, how the proxy becomes a helper, and how files in .tenter are opened.
// Each camp has one daemon in the background for as long as the camp is started. The daemon is a program in Rust.
package program

// Place says which camp a daemon belongs to.
type Place struct {
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// Records is the full path of the .tenter folder of the camp's project.
	Records string
}

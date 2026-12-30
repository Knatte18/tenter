// Package program asks the camp daemon to serve a new tent.
// Each camp has one in the background for as long as the camp is started. The daemon itself is a program in Rust.
// The package also holds what the proxy, which helps the daemon, shares with it:
// the messages between the two, how the proxy becomes a helper, and how files in .tenter are opened.
package program

// Place says which camp a daemon belongs to.
type Place struct {
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// Records is the full path of the .tenter folder of the camp's project.
	Records string
}

// answer is what the daemon says to each request to serve a tent.
type answer struct {
	Serves bool `json:"serves"`
	// Reason says why the daemon does not serve, and is empty when it does.
	Reason string `json:"reason"`
}

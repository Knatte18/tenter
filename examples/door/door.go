// Package door holds what the two programs of the example agree on: where the socket lies, and what is said through it.
// One message and one answer go through each connection, both as JSON.
package door

const (
	// DirVariable names the variable that holds the folder of the agent's own socket.
	DirVariable = "EXAMPLE_DOOR_DIR"
	// SocketName is the name of the socket in that folder.
	SocketName = "door.sock"
	// Refused is the exit code of a request that was refused, or that never reached the server.
	Refused = 125
)

// Request is what an agent asks for. It has no field for who asks, since the server knows that already.
type Request struct {
	Command   string   `json:"command"`
	Arguments []string `json:"arguments"`
}

// Answer is what came of a request, as a program would have written it and ended.
type Answer struct {
	Output string `json:"output"`
	Errors string `json:"errors"`
	Code   int    `json:"code"`
}

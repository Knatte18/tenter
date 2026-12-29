// ask.go asks the camp daemon to serve a tent, through the camp's socket. The socket is never mounted in a tent.

package program

import (
	"encoding/json"
	"net"
	"path/filepath"
	"time"
)

const (
	// campSocket is the name of the camp's socket in the camp's folder.
	campSocket = "socket"
	// requestVersion is the form of a request.
	// It changes with the form of the answer too.
	// It also changes when an older daemon does not give what a new tent needs, such as the camp's certificate in a file.
	requestVersion = 5
	// longestAsk is how long one request and its answer may take.
	longestAsk = 30 * time.Second
)

// request asks the daemon to serve a tent.
type request struct {
	Version int `json:"version"`
	// Tent is the name that the tent has in its camp.
	Tent string `json:"tent"`
}

// NotServedError means that the camp daemon refuses to serve the tent.
type NotServedError struct {
	Reason string
}

// Error implements error.
func (e *NotServedError) Error() string {
	return "the camp daemon does not serve the tent: " + e.Reason
}

// AskToServe asks the daemon of the camp in campFolder to serve the tent called name, and returns when it does.
// A tent that is served already stays so.
// Any error but a NotServedError means that the daemon gave no answer, as when it is being replaced.
func AskToServe(campFolder, name string) error {
	connection, err := net.DialTimeout("unix", filepath.Join(campFolder, campSocket), longestAsk)
	if err != nil {
		return err
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(longestAsk)); err != nil {
		return err
	}
	if err := json.NewEncoder(connection).Encode(request{Version: requestVersion, Tent: name}); err != nil {
		return err
	}
	var said answer
	if err := json.NewDecoder(connection).Decode(&said); err != nil {
		return err
	}
	if !said.Serves {
		return &NotServedError{Reason: said.Reason}
	}
	return nil
}

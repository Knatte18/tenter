// ask.go holds the camp's socket, where a tenter run asks the program to serve its tent.
// The socket is never mounted in a tent.

package program

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	// campSocket is the name of the camp's socket in the camp's folder.
	campSocket = "socket"
	// requestVersion is the form of a request, and changes with the form of the answer too.
	requestVersion = 1
	// longestRequest is more bytes than a request has.
	longestRequest = 4096
	// longestAsk is how long one request and its answer may take.
	longestAsk = 30 * time.Second
)

// request asks the program to serve a tent.
type request struct {
	Version int `json:"version"`
	// Tent is the name that the tent has in its camp.
	Tent string `json:"tent"`
}

// NotServedError means that the program of the camp refuses to serve the tent.
type NotServedError struct {
	Reason string
}

// Error implements error.
func (e *NotServedError) Error() string {
	return "the camp's program does not serve the tent: " + e.Reason
}

// AskToServe asks the program of the camp in campFolder to serve the tent called name, and returns when it does.
// A tent that is served already stays so.
// Any error but a NotServedError means that the program gave no answer, as when it is being replaced.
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

// answerRequests answers each request to listener until it is closed.
func (all *served) answerRequests(listener net.Listener) {
	const pause = 100 * time.Millisecond
	for {
		connection, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		} else if err != nil {
			// The program can be short of open files for a while.
			time.Sleep(pause)
			continue
		}
		go all.guard(func() { all.answerRequest(connection) })
	}
}

// answerRequest answers the one request that connection holds.
func (all *served) answerRequest(connection net.Conn) {
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(longestAsk)); err != nil {
		return
	}
	var asked request
	if err := json.NewDecoder(io.LimitReader(connection, longestRequest)).Decode(&asked); err != nil {
		return
	}
	said := answer{Serves: true}
	if err := all.serveAsked(asked); errors.Is(err, errEnding) {
		// No answer means that this program cannot tell, since another one may take its place.
		return
	} else if err != nil {
		said = answer{Reason: err.Error()}
	}
	// When this fails, the one who asked is gone, and its tent ends too.
	_ = json.NewEncoder(connection).Encode(said)
}

// serveAsked serves the tent that a request names.
func (all *served) serveAsked(asked request) error {
	if asked.Version != requestVersion {
		return errors.New("it is of another version of tenter, so run tenter up")
	}
	if asked.Tent == "" || asked.Tent == "." || asked.Tent == ".." || filepath.Base(asked.Tent) != asked.Tent {
		return errors.New("the request names no tent")
	}
	return all.camps.HoldTent(all.campFolder, asked.Tent, all.serve)
}

// listenAt listens on a socket at path, in the place of one that an earlier program left there.
func listenAt(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Another program can have taken the path over by the time this one closes its socket.
	listener.SetUnlinkOnClose(false)
	return listener, nil
}

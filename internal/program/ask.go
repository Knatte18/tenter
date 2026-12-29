// ask.go holds the camp's socket, where a tenter run asks the camp daemon to serve its tent.
// The socket is never mounted in a tent.

package program

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
)

const (
	// campSocket is the name of the camp's socket in the camp's folder.
	campSocket = "socket"
	// requestVersion is the form of a request.
	// It changes with the form of the answer too.
	// It also changes when an older daemon does not give what a new tent needs, such as the camp's certificate in a file.
	requestVersion = 4
	// longestRequest is more bytes than a request has.
	longestRequest = 4096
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

// answerRequests answers each request to listener until it is closed. ctx is done when the daemon is asked to end.
func (all *served) answerRequests(ctx context.Context, listener net.Listener) {
	const pause = 100 * time.Millisecond
	for {
		connection, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		} else if err != nil {
			// The daemon can be short of open files for a while.
			time.Sleep(pause)
			continue
		}
		go all.guard(func() { all.answerRequest(ctx, connection) })
	}
}

// answerRequest answers the one request that connection holds.
func (all *served) answerRequest(ctx context.Context, connection net.Conn) {
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(longestAsk)); err != nil {
		return
	}
	var asked request
	if err := json.NewDecoder(io.LimitReader(connection, longestRequest)).Decode(&asked); err != nil {
		return
	}
	said := answer{Serves: true}
	if err := all.serveAsked(ctx, asked); errors.Is(err, errEnding) {
		// No answer means that this daemon cannot tell, since another one may take its place.
		return
	} else if err != nil {
		said = answer{Reason: err.Error()}
	}
	// When this fails, the one who asked is gone, and its tent ends too.
	_ = json.NewEncoder(connection).Encode(said)
	// Reading a list leaves more garbage than the daemon holds, and Go would keep most of it for as long as the camp lives.
	debug.FreeOSMemory()
}

// serveAsked serves the tent that a request names.
func (all *served) serveAsked(ctx context.Context, asked request) error {
	if asked.Version != requestVersion {
		return errors.New("it is of another version of tenter, so run tenter up")
	}
	if asked.Tent == "" || asked.Tent == "." || asked.Tent == ".." || filepath.Base(asked.Tent) != asked.Tent {
		return errors.New("the request names no tent")
	}
	var tent *servedTent
	err := all.camps.HoldTent(all.campFolder, asked.Tent, func(held *camp.HeldTent) (err error) {
		tent, err = all.beginTent(held)
		return err
	})
	if err != nil {
		return err
	}
	return all.serve(ctx, tent)
}

// ListenAt listens on a socket at path, in the place of one that an earlier process left there.
// Closing the listener leaves the socket on the disk.
func ListenAt(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Another process can have taken the path over by the time this one closes its socket.
	listener.SetUnlinkOnClose(false)
	return listener, nil
}

// relay.go carries connections from ports in the tent to sockets that lead out of it.
// It judges nothing: whoever listens at a socket must do that.

package inside

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/carry"
)

// Relay is a port on 127.0.0.1 in the tent, and the socket that its connections are carried to.
type Relay struct {
	Port int
	// Socket is the full path of the socket in the tent. It need not exist, and can be replaced at any time.
	Socket string
}

// MostConnections is how many connections of one tent the first program has open files for.
const MostConnections = 256

// relayFiles is the limit on open files that MostConnections takes, with two for each and some to spare.
const relayFiles = 2*MostConnections + 64

const (
	// notServedText is what a program in the tent gets when nothing answers at the socket.
	notServedText = "tenter's program outside this tent does not answer, so the tent has no network. " +
		"Someone outside the tent must run tenter up.\n"
	// tooManyText is what it gets when the socket cannot be reached for another reason.
	tooManyText = "tenter cannot carry this connection, since this tent has too many open at once. " +
		"Try again when some of them are closed.\n"
)

// startRelays listens at the port of each relay, and carries connections from then on.
func startRelays(relays []Relay) error {
	for _, relay := range relays {
		config := net.ListenConfig{}
		config.SetMultipathTCP(false)
		listener, err := config.Listen(context.Background(), "tcp4", fmt.Sprintf("127.0.0.1:%d", relay.Port))
		if err != nil {
			return err
		}
		go relay.accept(listener)
	}
	return nil
}

// accept carries each connection to listener.
func (relay Relay) accept(listener net.Listener) {
	const pause = 10 * time.Millisecond
	for {
		connection, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		} else if err != nil {
			// The agent can have opened more connections than there are open files for.
			time.Sleep(pause)
			continue
		}
		go relay.carry(connection.(*net.TCPConn))
	}
}

// carry carries one connection to the socket and back, or answers why it cannot.
func (relay Relay) carry(connection *net.TCPConn) {
	out, err := net.Dial("unix", relay.Socket)
	switch {
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ECONNREFUSED):
		answerUnavailable(connection, notServedText)
	case err != nil:
		answerUnavailable(connection, tooManyText)
	default:
		carry.Both(connection, out.(*net.UnixConn))
	}
}

// answerUnavailable answers a request with 503 and text, and closes the connection.
// A connection that sends nothing for a while is closed without an answer.
func answerUnavailable(connection *net.TCPConn, text string) {
	const longestDrain = 5 * time.Second
	defer connection.Close()
	if connection.SetReadDeadline(time.Now().Add(longestDrain)) != nil {
		return
	}
	// Some programs drop an answer that comes before they have sent anything.
	if _, err := io.ReadFull(connection, make([]byte, 1)); err != nil {
		return
	}
	_, err := fmt.Fprintf(connection, "HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/plain; charset=utf-8\r\n"+
		"Content-Length: %d\r\nConnection: close\r\n\r\n%s", len(text), text)
	if err != nil || connection.CloseWrite() != nil {
		return
	}
	// The kernel would throw the answer away if the connection were closed with a part of the request unread.
	_, _ = io.Copy(io.Discard, connection)
}

// raiseOpenFiles gives this process the open files that the relays need. Programs that run already keep their limit.
func raiseOpenFiles() error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	limit.Cur = min(max(limit.Cur, relayFiles), limit.Max)
	return syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)
}

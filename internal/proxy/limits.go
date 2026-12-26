// limits.go keeps one tent from taking so much that the others get nothing.

package proxy

import (
	"net"
	"sync"
	"time"

	"github.com/Knatte18/tenter/internal/carry"
)

const (
	// mostConnections is how many connections one tent can have at once, over all its sockets.
	mostConnections = 256
	// mostRefusals is how many connections beyond those are told so at once. The rest are closed without an answer.
	mostRefusals = 16
	// longestHeaders is how many bytes the headers of a request, or of an answer, can take.
	longestHeaders = 64 << 10
	// longestHeaderWait is how long a program in a tent may take to send the headers of a request.
	longestHeaderWait = 10 * time.Second
	// longestConnect is how long the proxy tries to connect to a server.
	longestConnect = 10 * time.Second
	// longestHandshake is how long either side may take to begin the encryption.
	longestHandshake = 10 * time.Second
)

// tooManyText is the answer on a connection that a tent has no room for.
const tooManyText = "tenter's proxy does not take this connection, since this tent has too many open at once. " +
	"Try again when some of them are closed.\n"

// connectionLimit counts the open connections of one tent. It is safe for use by several goroutines at once.
type connectionLimit struct {
	// open and refusals hold a value for each connection that is open, and for each that is being refused.
	open, refusals chan struct{}
	// refused is called for each connection that is refused.
	refused func()
}

// newConnectionLimit returns a limit for a tent without connections.
func newConnectionLimit(refused func()) *connectionLimit {
	return &connectionLimit{open: make(chan struct{}, mostConnections), refusals: make(chan struct{}, mostRefusals), refused: refused}
}

// limitedListener gives only the connections that the limit has room for, and refuses the others.
type limitedListener struct {
	net.Listener
	limit *connectionLimit
}

// Accept implements net.Listener.
func (listener limitedListener) Accept() (net.Conn, error) {
	limit := listener.limit
	for {
		accepted, err := listener.Listener.Accept()
		if err != nil {
			return nil, err
		}
		connection := accepted.(carry.Connection)
		select {
		case limit.open <- struct{}{}:
			return &countedConnection{Connection: connection, release: sync.OnceFunc(func() { <-limit.open })}, nil
		default:
			limit.refuse(connection)
		}
	}
}

// refuse says on the connection that there are too many, and closes it. It does not wait for that.
func (limit *connectionLimit) refuse(connection carry.Connection) {
	limit.refused()
	select {
	case limit.refusals <- struct{}{}:
		go func() {
			defer func() { <-limit.refusals }()
			carry.AnswerUnavailable(connection, tooManyText)
		}()
	default:
		connection.Close()
	}
}

// countedConnection is a connection that counts until it is closed.
type countedConnection struct {
	carry.Connection
	release func()
}

// Close implements net.Conn.
func (connection *countedConnection) Close() error {
	defer connection.release()
	return connection.Connection.Close()
}

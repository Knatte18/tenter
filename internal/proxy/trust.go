// trust.go ends the encryption of a connection to an address with rules, so that each request in it can be judged.

package proxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Knatte18/tenter/internal/netlog"
)

// endEncryption opens a tunnel to the proxy itself, which takes the part of the server at asked.
// The connection then goes to whoever answers the requests to that address.
// It returns once the connection is closed, and logs one that ended before anything came on it.
func (tent *tentHandler) endEncryption(to http.ResponseWriter, asked address) {
	connection, err := openTunnel(tent.ended, to)
	if err != nil {
		return
	}
	outcome := netlog.RefusedHandshake
	encrypted := tls.Server(connection, &tls.Config{
		NextProtos: []string{"http/1.1"},
		// A session that is taken up again would not be asked for its name.
		SessionTicketsDisabled: true,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if hello.ServerName != "" && !strings.EqualFold(hello.ServerName, asked.host) {
				outcome = netlog.RefusedOtherName
				// The library then tells the program that the name is unknown.
				return nil, nil
			}
			return tent.proxy.authority.certificateFor(asked.host)
		},
	})
	begun, cancel := context.WithTimeout(tent.ended, longestHandshake)
	defer cancel()
	if err := encrypted.HandshakeContext(begun); err != nil {
		tent.log.Add(netlog.Request{Address: asked.logged(), Outcome: outcome})
		connection.Close()
		return
	}
	// Closing the encrypted connection instead would first try to send the program a last message.
	stop := context.AfterFunc(tent.ended, func() { connection.Close() })
	defer stop()
	watched := &watchedConnection{Conn: encrypted, closed: make(chan struct{})}
	tent.trusted[asked.String()].hand(watched)
	<-watched.closed
	// Some programs look at the certificate only now, and close the connection when they do not trust it.
	if !watched.hasGiven.Load() {
		tent.log.Add(netlog.Request{Address: asked.logged(), Outcome: netlog.RefusedNoRequest})
	}
}

// watchedConnection is an encrypted connection that tells when it is closed, and whether anything came on it.
type watchedConnection struct {
	*tls.Conn
	// hasGiven is true once a read has given something.
	hasGiven atomic.Bool
	closing  sync.Once
	// closed is closed after the connection is.
	closed chan struct{}
}

// Read implements io.Reader.
func (watched *watchedConnection) Read(data []byte) (int, error) {
	count, err := watched.Conn.Read(data)
	if count > 0 {
		watched.hasGiven.Store(true)
	}
	return count, err
}

// Close implements net.Conn.
func (watched *watchedConnection) Close() error {
	err := watched.Conn.Close()
	watched.closing.Do(func() { close(watched.closed) })
	return err
}

// handedListener is a listener for connections that are opened already.
type handedListener struct {
	// ended is done when no more connections are taken.
	ended  context.Context
	handed chan net.Conn
}

// hand gives the listener a connection, or closes it when no more are taken.
func (listener *handedListener) hand(connection net.Conn) {
	select {
	case listener.handed <- connection:
	case <-listener.ended.Done():
		connection.Close()
	}
}

// Accept implements net.Listener.
func (listener *handedListener) Accept() (net.Conn, error) {
	select {
	case connection := <-listener.handed:
		return connection, nil
	case <-listener.ended.Done():
		return nil, net.ErrClosed
	}
}

// Close implements net.Listener. The listener has nothing of its own to close.
func (*handedListener) Close() error {
	return nil
}

// Addr implements net.Listener.
func (*handedListener) Addr() net.Addr {
	return &net.UnixAddr{Net: "unix"}
}

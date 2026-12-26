// trust.go ends the encryption of a connection to an address with rules, so that each request in it can be judged.

package proxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"

	"github.com/Knatte18/tenter/internal/netlog"
)

// endEncryption opens a tunnel to the proxy itself, which takes the part of the server at asked.
// The connection then goes to whoever answers the requests to that address.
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
	tent.trusted[asked.String()].hand(encrypted)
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

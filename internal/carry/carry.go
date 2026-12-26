// Package carry carries bytes between two connections, in both directions at once.
// It also answers a connection that cannot be carried anywhere.
package carry

import (
	"io"
	"net"
	"sync"
)

// Connection is a connection whose writing side can be closed by itself.
type Connection interface {
	net.Conn
	// CloseWrite tells the other side that nothing more comes, and leaves the reading side open.
	CloseWrite() error
}

// Both carries what each connection gives to the other, until both have ended or one of them fails.
// Both connections are closed when it returns. It opens no file of its own.
func Both(a, b Connection) {
	closeBoth := func() {
		a.Close()
		b.Close()
	}
	defer closeBoth()
	carry := func(to, from Connection) {
		// The wrapping hides methods that would open two pipes for each connection.
		_, err := io.Copy(struct{ io.Writer }{to}, struct{ io.Reader }{from})
		if err == nil {
			err = to.CloseWrite()
		}
		if err != nil {
			closeBoth()
		}
	}
	var other sync.WaitGroup
	other.Go(func() { carry(a, b) })
	carry(b, a)
	other.Wait()
}

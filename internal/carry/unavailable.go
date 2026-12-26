// unavailable.go answers a connection that is carried nowhere.

package carry

import (
	"fmt"
	"io"
	"time"
)

// AnswerUnavailable answers a request with 503 and text, and closes the connection.
// A connection that sends nothing for a while is closed without an answer.
func AnswerUnavailable(connection Connection, text string) {
	const longestDrain = 5 * time.Second
	defer connection.Close()
	if connection.SetDeadline(time.Now().Add(longestDrain)) != nil {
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

// unavailable.go answers a connection that is carried nowhere.

package carry

import (
	"fmt"
	"io"
	"time"
)

// longestAnswer is how long a connection may take to get its answer and to end.
const longestAnswer = 5 * time.Second

// AnswerUnavailable answers a request with 503 and text, and closes the connection.
// A connection that sends nothing for a while is closed without an answer.
func AnswerUnavailable(connection Connection, text string) {
	defer connection.Close()
	if connection.SetDeadline(time.Now().Add(longestAnswer)) != nil {
		return
	}
	// Some programs drop an answer that comes before they have sent anything.
	if _, err := io.ReadFull(connection, make([]byte, 1)); err != nil {
		return
	}
	writeAnswer(connection, "503 Service Unavailable", text)
}

// AnswerAndClose answers a request that is read already, and closes the connection.
// status is the code and the reason, and must be one line of visible ASCII and spaces. text is the body.
func AnswerAndClose(connection Connection, status, text string) {
	defer connection.Close()
	if connection.SetDeadline(time.Now().Add(longestAnswer)) != nil {
		return
	}
	writeAnswer(connection, status, text)
}

// writeAnswer writes an answer with the status and the text given.
// It returns when the other side has nothing more to say.
// The connection must have a deadline.
func writeAnswer(connection Connection, status, text string) {
	_, err := fmt.Fprintf(connection, "HTTP/1.1 %s\r\nContent-Type: text/plain; charset=utf-8\r\n"+
		"Content-Length: %d\r\nConnection: close\r\n\r\n%s", status, len(text), text)
	if err != nil || connection.CloseWrite() != nil {
		return
	}
	// The kernel would throw the answer away if the connection were closed with a part of the request unread.
	_, _ = io.Copy(io.Discard, connection)
}

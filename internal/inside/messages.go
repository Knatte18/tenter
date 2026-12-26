// messages.go holds what the first program in a tent and the one who made the tent say to each other.

package inside

import (
	"encoding/binary"
	"encoding/gob"
	"io"
)

// Kind says what a message from the tent means.
type Kind uint8

// The kinds of message from the tent, in the order they can come.
const (
	// Ready means that the tent is made, and that the first program waits for the start message.
	Ready Kind = iota + 1
	Started
	// NotFound means that no folder of PATH in the tent has the program.
	NotFound
	// NotStarted has the number of the error that the kernel gave.
	NotStarted
	// Ended has the exit code of the program, or 128 and the number of the signal that ended it.
	Ended
)

// Message is what the first program says.
// It holds only numbers, since an agent that takes the first program over can send any message.
type Message struct {
	Kind   Kind
	Number uint32
}

// ReadMessage returns the next message from the tent.
// The error is io.EOF when the first program has ended.
func ReadMessage(from io.Reader) (Message, error) {
	var message Message
	err := binary.Read(from, binary.LittleEndian, &message)
	return message, err
}

// send writes the message to the one who made the tent.
func (message Message) send(to io.Writer) error {
	return binary.Write(to, binary.LittleEndian, message)
}

// Start is the start message, which says what the first program starts.
type Start struct {
	// Path is where the program lies in the tent. When it is empty, the program is looked up by its name.
	Path string
	// SearchPath holds the folders where a program without a Path is looked up.
	SearchPath []string
	// Arguments begin with the name of the program.
	Arguments []string
	// Environment holds each variable as NAME=value.
	Environment []string
	// Folder is where the program starts.
	Folder string
	// OpenFiles is the soft limit on open files that the program gets.
	OpenFiles uint64
}

// Send writes the start message to the first program.
func (start Start) Send(to io.Writer) error {
	return gob.NewEncoder(to).Encode(start)
}

// readStart waits for the start message.
func readStart(from io.Reader) (Start, error) {
	var start Start
	err := gob.NewDecoder(from).Decode(&start)
	return start, err
}

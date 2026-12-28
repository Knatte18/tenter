// messages.go holds what the first program in a tent and the one who made the tent say to each other.

package inside

import (
	"encoding/binary"
	"encoding/gob"
	"io"
	"syscall"
)

// Kind says what a message means.
type Kind uint8

// The kinds of message. All but Signal come from the tent.
const (
	// Ready means that the tent is made, and that the first program waits for the start message.
	Ready Kind = iota + 1
	Started
	// NotFound means that no folder of PATH in the tent has the program.
	NotFound
	// NotStarted has the number of the error that the kernel gave.
	NotStarted
	// Stopped and Continued come each time that the program has stopped or gone on.
	Stopped
	Continued
	// Ended has the exit code of the program, or 128 and the number of the signal that ended it.
	Ended
	// Signal goes to the tent after the start message, and has the number of a signal for the program's process group.
	Signal
)

// Message is what the first program says, and what it is told once the program runs.
// It holds only numbers, since an agent that takes the first program over can send any message.
type Message struct {
	Kind   Kind
	Number uint32
}

// ReadMessage returns the next message.
// The error is io.EOF when the other side has ended.
func ReadMessage(from io.Reader) (Message, error) {
	var message Message
	err := binary.Read(from, binary.LittleEndian, &message)
	return message, err
}

// send writes the message to the other side.
func (message Message) send(to io.Writer) error {
	return binary.Write(to, binary.LittleEndian, message)
}

// SendSignal asks the first program to signal the program's process group. The program must have been started.
func SendSignal(to io.Writer, signal syscall.Signal) error {
	return Message{Kind: Signal, Number: uint32(signal)}.send(to)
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
	// Relays lead out of the tent, and listen before the program starts. No two have the same port.
	Relays []Relay
	// SocketFolders hold the only sockets from outside the tent that a program can use, where the kernel can limit that.
	// A socket can come and go in each, and a folder that is gone is passed over.
	SocketFolders []string
	// Becomes makes the first program become the program at Path, which must be set, and not start it beside itself.
	// Relays is then ignored, and the only message that can follow is NotStarted.
	Becomes bool
	// Serves makes the first program start nothing yet, and do each Order that follows.
	// Only OpenFiles and SocketFolders then count, and the answer is Started.
	Serves bool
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

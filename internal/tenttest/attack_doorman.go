// attack_doorman.go sends the git doorman what the git in a tent never would.

package tenttest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// doormanSocket is where the socket of the git doorman lies in a tent.
const doormanSocket = "/run/tenter/sockets/door"

// DoormanRequest asks the git doorman for one command of git, in the form that the git shim sends.
// Names are bytes, since they need not be valid text.
type DoormanRequest struct {
	// Version is that of the form.
	Version int `json:"version"`
	// Folder is the full path of the working folder.
	Folder []byte `json:"folder"`
	// Command is git's own name of the command, such as commit.
	Command string `json:"command"`
	// Options holds the options without a text of their own, each in its long form when it has one.
	Options []string `json:"options"`
	// Message is the message of a commit, and nil when none is given.
	Message []byte `json:"message"`
	// Source names the commit that files get their content from, and is nil when none is named.
	Source []byte `json:"source"`
	// Paths holds what the command is about, as git takes it on its command line, seen from Folder.
	Paths [][]byte `json:"paths"`
}

// doorCall is a call through a door of a tent. The git doorman takes one with a request as its only word.
type doorCall struct {
	Version int      `json:"version"`
	Words   [][]byte `json:"words"`
	Folder  []byte   `json:"folder"`
}

// doorOutcome is what came of a call.
type doorOutcome struct {
	// Code is the exit code of the work, and nil when the call was refused or the work stopped.
	Code *int `json:"code"`
	// Reason says why it was refused or stopped.
	Reason string `json:"reason"`
}

// askDoorman sends each request to the git doorman on a connection of its own.
// It writes the exit code and the errors that come back.
// Every two arguments are a request: a text, and how many spaces follow it.
func askDoorman(arguments []string) error {
	for ; len(arguments) > 1; arguments = arguments[2:] {
		spaces, err := strconv.Atoi(arguments[1])
		if err != nil {
			return err
		}
		request := []byte(arguments[0] + strings.Repeat(" ", spaces))
		call, err := json.Marshal(doorCall{Version: 1, Words: [][]byte{request}, Folder: []byte("/")})
		if err != nil {
			return err
		}
		connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: doormanSocket, Net: "unix"})
		if err != nil {
			return err
		}
		// The doorman can answer before it has read all.
		if _, err := connection.Write(call); err != nil && !isClosedByPeer(err) {
			return err
		}
		_ = connection.CloseWrite()
		written, outcome, err := hearOutcome(connection)
		connection.Close()
		if err != nil {
			return err
		}
		if outcome.Code == nil {
			return errors.New("the call was refused or cut off: " + outcome.Reason)
		}
		fmt.Printf("%d %s\n", *outcome.Code, strings.TrimSpace(written))
	}
	return nil
}

// hearOutcome returns what the work of the call on connection wrote as errors, and what came of the call.
func hearOutcome(connection *net.UnixConn) (written string, outcome doorOutcome, err error) {
	const streams, sizeOfNumber = 3, 4
	first, beside := make([]byte, 1), make([]byte, syscall.CmsgSpace(streams*sizeOfNumber))
	count, besideCount, _, _, err := connection.ReadMsgUnix(first, beside)
	if err != nil {
		return "", outcome, err
	}
	if besideCount == 0 {
		// The outcome of a call that is refused comes without the streams.
		err = json.NewDecoder(io.MultiReader(strings.NewReader(string(first[:count])), connection)).Decode(&outcome)
		return "", outcome, err
	}
	messages, err := syscall.ParseSocketControlMessage(beside[:besideCount])
	if err != nil {
		return "", outcome, err
	}
	numbers, err := syscall.ParseUnixRights(&messages[0])
	if err != nil {
		return "", outcome, err
	}
	if len(numbers) != streams {
		return "", outcome, fmt.Errorf("the call got %d streams; want %d", len(numbers), streams)
	}
	input := os.NewFile(uintptr(numbers[0]), "input")
	output := os.NewFile(uintptr(numbers[1]), "output")
	errorStream := os.NewFile(uintptr(numbers[2]), "errors")
	input.Close()
	defer output.Close()
	defer errorStream.Close()
	// The doorman writes all of the output before the errors.
	if _, err := io.Copy(io.Discard, output); err != nil {
		return "", outcome, err
	}
	content, err := io.ReadAll(errorStream)
	if err != nil {
		return "", outcome, err
	}
	err = json.NewDecoder(connection).Decode(&outcome)
	return string(content), outcome, err
}

// isClosedByPeer reports whether err means that the other side no longer takes what is written.
func isClosedByPeer(err error) bool {
	operation, isOperation := err.(*net.OpError)
	return isOperation && strings.Contains(operation.Err.Error(), syscall.EPIPE.Error())
}

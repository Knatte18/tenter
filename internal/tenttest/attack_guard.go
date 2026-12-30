// attack_guard.go sends the git guard what the git in a tent never would.

package tenttest

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
)

// guardSocket is where the socket of the git guard lies in a tent.
const guardSocket = "/run/tenter/sockets/door"

// GuardRequest asks the git guard for one command of git, in the form that the git shim sends.
// Names are bytes, since they need not be valid text.
type GuardRequest struct {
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

// guardAnswer is what came of a request to the git guard.
type guardAnswer struct {
	Version int `json:"version"`
	// Output and Errors hold what the command wrote.
	Output []byte `json:"output"`
	Errors []byte `json:"errors"`
	// Code is the exit code of the command.
	Code int `json:"code"`
}

// askGuard sends each request to the git guard on a connection of its own.
// It writes the exit code and the errors that come back.
// Every two arguments are a request: a text, and how many spaces follow it.
func askGuard(arguments []string) error {
	for ; len(arguments) > 1; arguments = arguments[2:] {
		spaces, err := strconv.Atoi(arguments[1])
		if err != nil {
			return err
		}
		connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: guardSocket, Net: "unix"})
		if err != nil {
			return err
		}
		// The guard can answer before it has read all.
		if _, err := connection.Write([]byte(arguments[0] + strings.Repeat(" ", spaces))); err != nil && !isClosedByPeer(err) {
			return err
		}
		_ = connection.CloseWrite()
		var answer guardAnswer
		err = json.NewDecoder(connection).Decode(&answer)
		connection.Close()
		if err != nil {
			return err
		}
		fmt.Printf("%d %s\n", answer.Code, strings.TrimSpace(string(answer.Errors)))
	}
	return nil
}

// isClosedByPeer reports whether err means that the other side no longer takes what is written.
func isClosedByPeer(err error) bool {
	operation, isOperation := err.(*net.OpError)
	return isOperation && strings.Contains(operation.Err.Error(), syscall.EPIPE.Error())
}

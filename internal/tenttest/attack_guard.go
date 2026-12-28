// attack_guard.go sends the git guard what the git in a tent never would.

package tenttest

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/place"
)

// askGuard sends each request to the git guard on a connection of its own.
// It writes the exit code and the errors that come back.
// Every two arguments are a request: a text, and how many spaces follow it.
func askGuard(arguments []string) error {
	for ; len(arguments) > 1; arguments = arguments[2:] {
		spaces, err := strconv.Atoi(arguments[1])
		if err != nil {
			return err
		}
		connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: place.SocketFolder + "/door", Net: "unix"})
		if err != nil {
			return err
		}
		// The guard can answer before it has read all.
		if _, err := connection.Write([]byte(arguments[0] + strings.Repeat(" ", spaces))); err != nil && !isClosedByPeer(err) {
			return err
		}
		_ = connection.CloseWrite()
		var answer door.Answer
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

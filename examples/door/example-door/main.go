// Command example-door runs in a tent, and asks the server outside for one of its commands, as in
//
//	example-door lines notes.txt
//
// It decides nothing: an agent can speak to the socket without it, so every check is the server's.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/Knatte18/tenter/examples/door"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: example-door <command> [arguments]")
		os.Exit(door.Refused)
	}
	answer, err := ask(door.Request{Command: os.Args[1], Arguments: os.Args[2:]})
	if err != nil {
		fmt.Fprintln(os.Stderr, "example-door:", err)
		os.Exit(door.Refused)
	}
	fmt.Fprint(os.Stdout, answer.Output)
	fmt.Fprint(os.Stderr, answer.Errors)
	os.Exit(answer.Code)
}

// ask sends the request to the server, and returns its answer.
func ask(request door.Request) (door.Answer, error) {
	var answer door.Answer
	folder := os.Getenv(door.DirVariable)
	if folder == "" {
		return answer, fmt.Errorf("%s is not set, so this tent has no door", door.DirVariable)
	}
	connection, err := net.Dial("unix", filepath.Join(folder, door.SocketName))
	if err != nil {
		return answer, err
	}
	defer connection.Close()
	// The server can refuse before it has read everything, so its answer is read also when the sending failed.
	sendErr := json.NewEncoder(connection).Encode(request)
	err = json.NewDecoder(connection).Decode(&answer)
	if err != nil && sendErr != nil {
		return answer, sendErr
	}
	return answer, err
}

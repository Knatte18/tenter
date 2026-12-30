// attack_ask.go sends the camp what tenter ask never would.

package tenttest

import (
	"encoding/json"
	"fmt"
	"net"
)

// askSocket is where the socket for proposals lies in a tent.
const askSocket = "/run/tenter/sockets/ask"

// askCamp sends each request to the camp on a connection of its own.
// It writes the number of the proposal that came of it, or why it was refused.
func askCamp(requests []string) error {
	for _, request := range requests {
		connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: askSocket, Net: "unix"})
		if err != nil {
			return err
		}
		// The camp can answer before it has read all.
		if _, err := connection.Write([]byte(request)); err != nil && !isClosedByPeer(err) {
			return err
		}
		_ = connection.CloseWrite()
		var answer struct {
			Number  *uint64 `json:"number"`
			Refusal string  `json:"refusal"`
		}
		err = json.NewDecoder(connection).Decode(&answer)
		connection.Close()
		if err != nil {
			return err
		}
		if answer.Number != nil {
			fmt.Printf("proposal %d\n", *answer.Number)
		} else {
			fmt.Printf("refused: %s\n", answer.Refusal)
		}
	}
	return nil
}

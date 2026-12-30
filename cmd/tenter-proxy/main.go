// Command tenter-proxy carries the network traffic of the tents of one camp.
// Only tenter itself starts it, with the paths of the camp's folder and of .tenter as arguments.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
)

// main runs the proxy on the real network.
func main() {
	const all, exitRefused = 3, 125
	refuse := func(err error) {
		fmt.Fprintf(os.Stderr, "tenter: error: the proxy did not start: %v\n", err)
		os.Exit(exitRefused)
	}
	if len(os.Args) != all {
		refuse(errors.New("tenter up starts it, and it does nothing by itself"))
	}
	socket, err := program.BecomeHelper()
	if err != nil {
		refuse(err)
	}
	place := program.Place{CampFolder: os.Args[1], Records: os.Args[2]}
	os.Exit(proxy.Run(socket, place, proxy.Real(), program.Commit()))
}

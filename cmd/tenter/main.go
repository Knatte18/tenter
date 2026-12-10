// Command tenter runs the `tenter` command that the package cli exports.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/tenter/cli"
)

func main() {
	command := cli.Command()
	command.SetArgs(os.Args[1:])
	err := command.Execute()
	var exit *cli.ExitError
	// The command has printed the line of an *ExitError itself.
	if err != nil && !errors.As(err, &exit) {
		fmt.Fprintf(os.Stderr, "tenter: %s\n", err)
	}
	os.Exit(cli.ExitStatus(err))
}

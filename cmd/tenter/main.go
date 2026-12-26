// Command tenter runs a program on Linux in a tent, where it sees only what a policy opens.
package main

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/Knatte18/tenter/internal/cli"
)

// main runs the command line with the folders of the real machine.
func main() {
	userNumber := os.Geteuid()
	os.Exit(cli.Run(cli.Settings{
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join("/run/user", strconv.Itoa(userNumber), "tenter"),
		TentMark:      "/etc/tenter",
		LingerFolder:  "/var/lib/systemd/linger",
	}, os.Args[1:], os.Stdout, os.Stderr))
}

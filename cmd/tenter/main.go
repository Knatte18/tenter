// Command tenter runs a program on Linux in a tent, where it sees only what a policy opens.
package main

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/Knatte18/tenter/internal/cli"
	"github.com/Knatte18/tenter/internal/inside"
)

// main runs the command line with the folders of the real machine, or the first program when it is started in a tent.
func main() {
	if len(os.Args) == 2 && os.Args[1] == inside.Argument {
		os.Exit(inside.Run())
	}
	userNumber := os.Geteuid()
	os.Exit(cli.Run(cli.Settings{
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join("/run/user", strconv.Itoa(userNumber), "tenter"),
		TentMark:      "/etc/tenter",
		LingerFolder:  "/var/lib/systemd/linger",
		Opened:        func() {},
	}, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

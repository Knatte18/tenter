// Command tenter runs a program on Linux in a tent, where it sees only what a policy opens.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/tenter/internal/cli"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
)

// The names of the programs that lie beside this one.
const (
	// makerName is the program that makes the tents, renews logins, is the git guard,
	// and does the commands that are not done here.
	makerName = "tenter-tent"
	// proxyName is the program that carries the network traffic of the tents.
	proxyName = "tenter-proxy"
)

// main runs the command line with the folders of the real machine, or what it was started for in a camp.
func main() {
	own, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "tenter: error: tenter cannot tell where its own file lies: %v\n", err)
		os.Exit(125)
	}
	maker := filepath.Join(filepath.Dir(own), makerName)
	proxy := filepath.Join(filepath.Dir(own), proxyName)
	program.RunWhenAsked(os.Args, program.Settings{
		Renewer: maker,
		Guard:   []string{maker, "guard-git"},
		Proxy:   []string{proxy},
		Waits:   program.Waits{Answer: 20 * time.Second, End: 8 * time.Second},
	})
	userNumber := os.Geteuid()
	os.Exit(cli.Run(cli.Settings{
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join("/run/user", strconv.Itoa(userNumber), "tenter"),
		TentMark:      place.ExplanationFile,
		LingerFolder:  "/var/lib/systemd/linger",
		AskedWait:     10 * time.Second,
		KilledWait:    10 * time.Second,
		TentMaker:     cli.TentMaker{Path: maker, Tenter: []string{own}},
		Proxy:         proxy,
		CommandLine:   []string{maker},
	}, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

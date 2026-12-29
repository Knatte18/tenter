// Command tenter runs a program on Linux in a tent, where it sees only what a policy opens.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/tenter/internal/cli"
	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
)

// makerName is the name of the program that makes the tents, renews logins and does the commands that are not done here.
// It lies beside this one.
const makerName = "tenter-tent"

// main runs the command line with the folders of the real machine, or what it was started for in a camp.
func main() {
	own, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "tenter: error: tenter cannot tell where its own file lies: %v\n", err)
		os.Exit(125)
	}
	maker := filepath.Join(filepath.Dir(own), makerName)
	program.RunWhenAsked(os.Args, maker, proxy.New(proxy.Real()),
		door.New(door.Settings{Limits: door.Limits{Command: time.Minute, Settings: 5 * time.Second}, RoomMaker: maker}))
	userNumber := os.Geteuid()
	os.Exit(cli.Run(cli.Settings{
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join("/run/user", strconv.Itoa(userNumber), "tenter"),
		TentMark:      place.ExplanationFile,
		LingerFolder:  "/var/lib/systemd/linger",
		AskedWait:     10 * time.Second,
		KilledWait:    10 * time.Second,
		TentMaker:     cli.TentMaker{Path: maker, Tenter: []string{own}},
		CommandLine:   []string{maker},
	}, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

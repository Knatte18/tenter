// Command tenter runs a program on Linux in a tent, where it sees only what a policy opens.
package main

import (
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/tenter/internal/cli"
	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
	"github.com/Knatte18/tenter/internal/standin"
	_ "github.com/Knatte18/tenter/internal/static"
)

// main runs the command line with the folders of the real machine, or what it was started for in a tent or a camp.
func main() {
	standin.RunWhenAsked(os.Args)
	inside.RunWhenAsked(os.Args)
	program.RunWhenAsked(os.Args, login.Limits{AskedAfter: 5 * time.Minute, KilledAfter: 10 * time.Second}, proxy.New(proxy.Real()),
		door.New(door.Limits{Command: time.Minute, Settings: 5 * time.Second}))
	userNumber := os.Geteuid()
	os.Exit(cli.Run(cli.Settings{
		UserNumber:    userNumber,
		RuntimeFolder: filepath.Join("/run/user", strconv.Itoa(userNumber), "tenter"),
		TentMark:      "/etc/tenter",
		LingerFolder:  "/var/lib/systemd/linger",
		Opened:        func() {},
		AskedWait:     10 * time.Second,
		KilledWait:    10 * time.Second,
	}, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

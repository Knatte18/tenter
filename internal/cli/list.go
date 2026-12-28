// list.go holds tenter list, which prints the live tents of the camp.

package cli

import (
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
)

// newList returns the command tenter list.
func (p program) newList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "list the running tents of this camp",
		Long: `Lists the running tents of this camp.
The camp is the one that covers the folder you stand in.
Each line has the program, its folder, when it started, and the process number of its tenter run.`,
		Example: "  tenter list",
		Args:    takeNothing,
		RunE:    func(*cobra.Command, []string) error { return p.list() },
	}
}

// list prints the live tents of the camp that covers the current folder, oldest first.
// It says so when the camp has crashed, since its tents then have no network.
func (p program) list() error {
	_, found, err := p.currentCamp(": tenter up starts one")
	if err != nil {
		return err
	}
	if found.State == camp.Crashed {
		p.warn("%v, so its tents have no network: run tenter up to start it again", &camp.CrashedError{Camp: found})
	}
	tents, err := p.camps.LiveTents(found.TenterFolder)
	if err != nil {
		return err
	}
	if len(tents) == 0 {
		p.tell("the camp has no live tents")
	}
	var rows [][]string
	for _, tent := range tents {
		folder := tent.StartFolder
		if folder != "" {
			folder = folderInCamp(found.Path, folder)
		}
		rows = append(rows, []string{orUnknown(tent.Program), orUnknown(folder), startedText(tent.Started), strconv.Itoa(tent.ProcessID)})
	}
	return printTable(p.output, []string{"PROGRAM", "FOLDER", "STARTED", "PROCESS"}, rows)
}

// startedText returns a time in seconds since 1970 as it is printed. It is 0 when it is unknown.
func startedText(seconds int64) string {
	if seconds == 0 {
		return orUnknown("")
	}
	return time.Unix(seconds, 0).Format(timeForm)
}

// orUnknown returns text, or a word in its place when it is empty.
func orUnknown(text string) string {
	if text == "" {
		return "unknown"
	}
	return text
}

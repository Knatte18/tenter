// log.go holds tenter log, which prints what the tents of the camp have asked the network for.

package cli

import (
	"bufio"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/netlog"
)

// timeForm is how a time is printed, in the time zone of the user.
const timeForm = time.DateTime

// newLog returns the command tenter log.
func (p program) newLog() *cobra.Command {
	var onlyRefused bool
	command := &cobra.Command{
		Use:   "log",
		Short: "show what the tents asked the network for",
		Long: `Shows what the tents asked the network for.
The tents are those of the camp that covers the folder you stand in.`,
		Example: `  tenter log
  tenter log --refused`,
		Args: takeNothing,
		RunE: func(*cobra.Command, []string) error { return p.showLog(onlyRefused) },
	}
	command.Flags().BoolVar(&onlyRefused, "refused", false, "show only the refused addresses, each once")
	return command
}

// showLog prints the log of the camp that covers the current folder, oldest first.
// When onlyRefused is true, it prints only the addresses that were refused, each once.
func (p program) showLog(onlyRefused bool) error {
	_, found, err := p.currentCamp(": tenter up starts one")
	if err != nil {
		return err
	}
	if onlyRefused {
		return p.showRefused(found)
	}
	return p.showLines(found)
}

// showLines prints every line of the log of the camp found, and says so when there is none.
func (p program) showLines(found camp.Camp) error {
	records := camp.RecordsFolder(found.TenterFolder)
	output := bufio.NewWriter(p.output)
	shown := newTable(output, "TIME", "FOLDER", "ADDRESS", "RESULT")
	// The log can be too large for the memory, so it is read once for the widths and once more to be printed.
	for line, err := range netlog.Lines(records) {
		if err == nil {
			shown.fit(logCells(line, found.Path))
		}
	}
	isWhole := true
	for line, err := range netlog.Lines(records) {
		if err != nil {
			isWhole = false
			p.warn("a part of the log is left out: %v", err)
			continue
		}
		if err := shown.print(logCells(line, found.Path)); err != nil {
			return err
		}
	}
	if !shown.hasRows && isWhole {
		p.tell("nothing is logged")
	}
	return output.Flush()
}

// showRefused prints each refused address in the log of the camp found, and says so when there is none.
func (p program) showRefused(found camp.Camp) error {
	refused := refusals{outcomes: map[string][]netlog.Outcome{}}
	isWhole := true
	for line, err := range netlog.Lines(camp.RecordsFolder(found.TenterFolder)) {
		if err != nil {
			isWhole = false
			p.warn("a part of the log is left out: %v", err)
			continue
		}
		refused.add(line)
	}
	rows := refused.rows()
	if len(rows) == 0 && isWhole {
		p.tell("nothing is logged as refused")
	}
	return printTable(p.output, []string{"ADDRESS", "RESULT"}, rows)
}

// logCells returns the time, folder, address and result of a line of the log, for a camp that covers campPath.
func logCells(line netlog.Line, campPath string) []string {
	moment, folder := line.Time.Local().Format(timeForm), noValue
	if line.Folder != "" {
		folder = folderInCamp(campPath, line.Folder)
	}
	switch {
	case line.IsFull:
		return []string{moment, folder, noValue, "the log of this day is full, so the rest of the day is only counted"}
	case line.Counts != nil:
		var counts []string
		for _, outcome := range slices.Sorted(maps.Keys(line.Counts)) {
			counts = append(counts, fmt.Sprintf("%d %s", line.Counts[outcome], outcome))
		}
		return []string{moment, folder, noValue, "without a line of their own: " + strings.Join(counts, "; ")}
	}
	var details []string
	if line.Method != "" {
		details = append(details, strings.TrimSpace(line.Method+" "+line.Path))
	}
	if line.Count > 0 {
		details = append(details, fmt.Sprintf("%d more in that minute", line.Count))
	}
	result := string(line.Outcome)
	if len(details) > 0 {
		result += " (" + strings.Join(details, "; ") + ")"
	}
	return []string{moment, folder, addressText(line.Address), result}
}

// folderInCamp returns folder as it is printed for a camp that covers campPath: from the name of that path on.
// folder is seen from campPath or is a full path. One that lies elsewhere is returned as it is.
func folderInCamp(campPath, folder string) string {
	if filepath.IsAbs(folder) {
		seen, err := filepath.Rel(campPath, folder)
		if err != nil || !filepath.IsLocal(seen) {
			return folder
		}
		folder = seen
	}
	return filepath.Join(filepath.Base(campPath), folder)
}

// addressText returns the address of a request as it is printed.
func addressText(address string) string {
	if address == "" {
		return "no address"
	}
	return address
}

// refusals gathers the addresses that were refused.
type refusals struct {
	// addresses holds each address once, in the order they were first refused.
	addresses []string
	// outcomes holds each different refusal of an address once.
	outcomes map[string][]netlog.Outcome
	// unnamed counts the refusals that the log has no address for.
	unnamed int
}

// add takes in a line of the log.
func (refused *refusals) add(line netlog.Line) {
	for outcome, count := range line.Counts {
		if outcome.IsRefused() {
			refused.unnamed += count
		}
	}
	if !line.Outcome.IsRefused() {
		return
	}
	known, isKnown := refused.outcomes[line.Address]
	if !isKnown {
		refused.addresses = append(refused.addresses, line.Address)
	}
	if !slices.Contains(known, line.Outcome) {
		refused.outcomes[line.Address] = append(known, line.Outcome)
	}
}

// rows returns the address and result of each refused address, and a last row for the refusals without one.
func (refused *refusals) rows() [][]string {
	var rows [][]string
	for _, address := range refused.addresses {
		var texts []string
		for _, outcome := range refused.outcomes[address] {
			texts = append(texts, string(outcome))
		}
		rows = append(rows, []string{addressText(address), strings.Join(texts, "; ")})
	}
	if refused.unnamed > 0 {
		rows = append(rows, []string{noValue, fmt.Sprintf("%d more refusals have no address in the log", refused.unnamed)})
	}
	return rows
}

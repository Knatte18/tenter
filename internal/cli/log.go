// log.go holds tenter log, which prints what the tents of the camp have asked the network for.

package cli

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/netlog"
)

// timeForm is how a time is printed, in the time zone of the user.
const timeForm = time.DateTime

// showLog prints the log of the camp that covers the current folder, oldest first.
// With --refused it prints only the addresses that were refused, each once.
func (p program) showLog(arguments []string) error {
	const refusedOption = "--refused"
	onlyRefused := slices.Equal(arguments, []string{refusedOption})
	if len(arguments) > 0 && !onlyRefused {
		return fmt.Errorf("tenter log takes nothing but %s, and got %s", refusedOption, strings.Join(arguments, " "))
	}
	_, found, err := p.currentCamp(": tenter up starts one")
	if err != nil {
		return err
	}
	output := bufio.NewWriter(p.output)
	refused := refusals{outcomes: map[string][]netlog.Outcome{}}
	for line, err := range netlog.Lines(camp.RecordsFolder(found.TenterFolder)) {
		switch {
		case err != nil:
			p.warn("a part of the log is left out: %v", err)
		case onlyRefused:
			refused.add(line)
		default:
			fmt.Fprintln(output, escape(describeLine(line)))
		}
	}
	refused.print(output)
	return output.Flush()
}

// describeLine returns a line of the log as it is printed.
func describeLine(line netlog.Line) string {
	parts := []string{line.Time.Local().Format(timeForm)}
	if line.Folder != "" {
		parts = append(parts, line.Folder)
	}
	switch {
	case line.IsFull:
		return strings.Join(append(parts, "the log of this day is full, so the rest of the day is only counted"), "  ")
	case line.Counts != nil:
		var counts []string
		for _, outcome := range slices.Sorted(maps.Keys(line.Counts)) {
			counts = append(counts, fmt.Sprintf("%d %s", line.Counts[outcome], outcome))
		}
		return strings.Join(append(parts, "without a line of their own: "+strings.Join(counts, "; ")), "  ")
	}
	parts = append(parts, addressText(line.Address))
	if line.Method != "" {
		parts = append(parts, strings.TrimSpace(line.Method+" "+line.Path))
	}
	parts = append(parts, string(line.Outcome))
	if line.Count > 0 {
		parts = append(parts, fmt.Sprintf("%d more in that minute", line.Count))
	}
	return strings.Join(parts, "  ")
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

// print writes one line for each address, and one for the refusals without an address when there are any.
func (refused *refusals) print(output io.Writer) {
	for _, address := range refused.addresses {
		var texts []string
		for _, outcome := range refused.outcomes[address] {
			texts = append(texts, string(outcome))
		}
		fmt.Fprintln(output, escape(addressText(address)+"  "+strings.Join(texts, "; ")))
	}
	if refused.unnamed > 0 {
		fmt.Fprintf(output, "%d more refusals have no address in the log\n", refused.unnamed)
	}
}

// camps.go holds tenter camps, which prints every camp of the user, as a table or as JSON.

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/escape"
)

// listCamps prints every camp, sorted by the path it covers. The current folder makes no difference.
// With --json it prints them for a program to read.
func (p program) listCamps(arguments []string) error {
	const jsonOption = "--json"
	isForProgram := slices.Equal(arguments, []string{jsonOption})
	if len(arguments) > 0 && !isForProgram {
		return fmt.Errorf("tenter camps takes nothing but %s, and got %s", jsonOption, strings.Join(arguments, " "))
	}
	listed, err := p.camps.List()
	if err != nil {
		return err
	}
	if len(listed) == 0 {
		p.tell("there is no camp")
	}
	for _, one := range listed {
		if one.Fault != nil {
			p.warn("%s", faultText(one.Fault))
		}
	}
	if isForProgram {
		return printCampsAsJSON(p.output, listed)
	}
	var rows [][]string
	for _, one := range listed {
		rows = append(rows, []string{orUnknown(one.Path), stateText(one.State), strconv.Itoa(one.LiveTents), startedText(one.Started),
			orUnknown(one.TenterFolder)})
	}
	return printTable(p.output, []string{"PATH", "STATE", "TENTS", "STARTED", "POLICY"}, rows)
}

// faultText returns the warning about a camp of which fault kept something from being read.
func faultText(fault error) string {
	return fmt.Sprintf("not all is known about a camp: %v", fault)
}

// stateText returns the word for a state of a camp. A camp that is getting a new program counts as running.
func stateText(state camp.State) string {
	switch state {
	case camp.Stopping, camp.Crashed:
		return string(state)
	}
	return "running"
}

// campForProgram is a camp as a program reads it. A field is nil when its value is unknown.
type campForProgram struct {
	Path  *string `json:"path"`
	State *string `json:"state"`
	Tents *int    `json:"tents"`
	// Started is in the form of RFC 3339, in UTC.
	Started *string `json:"started"`
	Policy  *string `json:"policy"`
	// Fault is the text of the warning about the camp, and is left out when there is none.
	Fault string `json:"fault,omitempty"`
}

// printCampsAsJSON prints camps as one JSON array, in the order given.
func printCampsAsJSON(output io.Writer, camps []camp.ListedCamp) error {
	printed := []campForProgram{}
	for _, one := range camps {
		described := campForProgram{
			Path:    whenKnown(one.Path, one.Path != ""),
			State:   whenKnown(stateText(one.State), one.IsStateKnown),
			Tents:   whenKnown(one.LiveTents, one.AreTentsCounted),
			Started: whenKnown(time.Unix(one.Started, 0).UTC().Format(time.RFC3339), one.Started != 0),
			Policy:  whenKnown(one.TenterFolder, one.TenterFolder != ""),
		}
		if one.Fault != nil {
			described.Fault = escape.Text(faultText(one.Fault))
		}
		printed = append(printed, described)
	}
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(printed)
}

// whenKnown returns a pointer to value, or nil when isKnown is false.
func whenKnown[T any](value T, isKnown bool) *T {
	if !isKnown {
		return nil
	}
	return &value
}

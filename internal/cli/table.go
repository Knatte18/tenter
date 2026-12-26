// table.go prints rows in columns that line up under headings.

package cli

import (
	"bufio"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/tenter/internal/escape"
)

// noValue stands in a cell that has nothing to show.
const noValue = "-"

// table prints rows as they come. Each row has as many cells as there are headings.
// The headings are printed before the first row, and never without one.
type table struct {
	output   io.Writer
	headings []string
	// widths holds how many characters each column takes.
	widths  []int
	hasRows bool
}

// newTable returns a table that is wide enough for its headings.
func newTable(output io.Writer, headings ...string) *table {
	made := &table{output: output, headings: headings, widths: make([]int, len(headings))}
	made.fit(headings)
	return made
}

// fit makes the columns wide enough for a row. Rows that are printed after it line up.
func (t *table) fit(cells []string) {
	for i, cell := range cells {
		t.widths[i] = max(t.widths[i], utf8.RuneCountInString(escape.Text(cell)))
	}
}

// print prints a row.
func (t *table) print(cells []string) error {
	if !t.hasRows {
		t.hasRows = true
		if err := t.printLine(t.headings); err != nil {
			return err
		}
	}
	return t.printLine(cells)
}

// printLine prints cells as one line, with nothing after the last.
func (t *table) printLine(cells []string) error {
	var line strings.Builder
	for i, cell := range cells {
		text := escape.Text(cell)
		line.WriteString(text)
		if i < len(cells)-1 {
			line.WriteString(strings.Repeat(" ", t.widths[i]-min(t.widths[i], utf8.RuneCountInString(text))+2))
		}
	}
	_, err := io.WriteString(t.output, line.String()+"\n")
	return err
}

// printTable prints rows under headings, and nothing when there are no rows.
func printTable(output io.Writer, headings []string, rows [][]string) error {
	buffered := bufio.NewWriter(output)
	made := newTable(buffered, headings...)
	for _, row := range rows {
		made.fit(row)
	}
	for _, row := range rows {
		if err := made.print(row); err != nil {
			return err
		}
	}
	return buffered.Flush()
}

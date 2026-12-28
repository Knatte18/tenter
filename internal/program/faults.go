// faults.go writes the file in .tenter that says what went wrong in a camp daemon.

package program

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/escape"
)

// faultsName is the name of the file of faults in .tenter.
const faultsName = "faults"

// faultFile is the file of faults of one camp.
type faultFile struct {
	records RecordsFolder
}

// write adds text to the file, with the time. Only the first line of a fault begins at the edge.
// text must hold no key, no header and no output of a program, and must not be escaped.
// When something else than an ordinary file has the name, nothing is written.
func (faults faultFile) write(text string) {
	file, err := faults.records.OpenToAdd(faultsName)
	if err != nil {
		// There is no other place to say it, and the daemon goes on without the file.
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339), escapeLines(text))
}

// escapeLines returns text escaped for a terminal, with its line breaks kept and each line after the first indented.
// Tabs at the start of a line become spaces.
func escapeLines(text string) string {
	const indent = "    "
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, line := range lines {
		content := strings.TrimLeft(line, "\t")
		lines[i] = strings.Repeat(indent, len(line)-len(content)) + escape.Text(content)
	}
	return strings.Join(lines, "\n"+indent)
}

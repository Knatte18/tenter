// faults.go writes the file in .tenter that says what went wrong in the program of a camp.

package program

import (
	"fmt"
	"time"
)

// faultsName is the name of the file of faults in .tenter.
const faultsName = "faults"

// faultFile is the file of faults of one camp.
type faultFile struct {
	records RecordsFolder
}

// write adds text to the file, with the time.
// text must hold no key, no header and no output of a program.
// When something else than an ordinary file has the name, nothing is written.
func (faults faultFile) write(text string) {
	file, err := faults.records.OpenToAdd(faultsName)
	if err != nil {
		// There is no other place to say it, and the program goes on without the file.
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339), text)
}

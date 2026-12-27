// leftout.go holds what a command leaves out, and tells the agent about it.

package door

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/escape"
	"github.com/Knatte18/tenter/internal/place"
)

// mostNamed is how many files the answer names for each reason.
const mostNamed = 50

// inRepository is why a file of another repository is left out.
const inRepository = "in another repository"

// leftOut holds the files that a command leaves out, by the reason.
type leftOut map[string]map[string]bool

// add records that file is left out for reason.
func (left leftOut) add(reason, file string) {
	if left[reason] == nil {
		left[reason] = map[string]bool{}
	}
	left[reason][file] = true
}

// text returns one line for each reason, which names the files.
func (left leftOut) text() []byte {
	var text strings.Builder
	for _, reason := range slices.Sorted(maps.Keys(left)) {
		files, rest := slices.Sorted(maps.Keys(left[reason])), ""
		if len(files) > mostNamed {
			rest = fmt.Sprintf(" and %d more", len(files)-mostNamed)
			files = files[:mostNamed]
		}
		text.WriteString("tenter: left out, " + escape.Text(reason) + ": ")
		for i, file := range files {
			if i > 0 {
				text.WriteString(", ")
			}
			text.WriteString(escape.Text(file))
		}
		text.WriteString(rest + "\n")
	}
	return []byte(text.String())
}

// closedBy says which line closes what lies in a closed place.
func closedBy(closed place.Place) string {
	return "closed in this tent by " + deciderText(closed)
}

// needsFilter says that a file needs the filter called name.
func needsFilter(name string) string {
	return "in need of the filter " + name + ", a program that the git guard does not start"
}

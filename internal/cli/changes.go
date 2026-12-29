// changes.go tells which lines of the policy, the packs and the files put in a tent have changed since the last one.

package cli

import (
	"bytes"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/tenter/internal/camp"
)

// maxFileSize is the most bytes a file put in a tent can hold for its changed lines to be printed.
// A policy or a pack can hold as much.
const maxFileSize = 1 << 20

// noteChanges prints the lines that differ from those of the files of the last tent.
// It then keeps files as those of the last tent. They are named by their paths in tenterFolder.
func (p program) noteChanges(tenterFolder string, files map[string][]byte) error {
	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		return err
	}
	defer records.Release()
	before, isThere, err := records.Last()
	if err != nil {
		return err
	}
	if isThere && maps.EqualFunc(before, files, bytes.Equal) {
		return nil
	}
	if isThere {
		p.printChanges(tenterFolder, before, files)
	}
	return records.ReplaceLast(files)
}

// printChanges names each file that differs between before and after, with the lines that do.
func (p program) printChanges(tenterFolder string, before, after map[string][]byte) {
	names := slices.Concat(slices.Collect(maps.Keys(before)), slices.Collect(maps.Keys(after)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if bytes.Equal(before[name], after[name]) {
			continue
		}
		file := filepath.Join(tenterFolder, name)
		isReadyMade := name != policyName && filepath.Dir(name) != packsName
		if isReadyMade && !(canBeShown(before[name]) && canBeShown(after[name])) {
			// A ready-made file can hold anything, and need not have lines that can be shown.
			p.tell("since the last tent, the file %s, which is put in the tent, has changed", file)
			continue
		}
		p.tell("since the last tent, these lines of %s have changed:", file)
		for _, line := range changedLines(linesOf(before[name]), linesOf(after[name])) {
			p.tell("  %s%d: %s", line.mark, line.number, strings.TrimSuffix(line.text, "\n"))
		}
	}
}

// canBeShown reports whether content is text in UTF-8 that is short enough to print the lines of.
func canBeShown(content []byte) bool {
	return utf8.Valid(content) && len(content) <= maxFileSize
}

// linesOf returns the lines of content, each with its line break.
func linesOf(content []byte) []string {
	return slices.Collect(strings.Lines(string(content)))
}

// changedLine is a line that only one of two files has.
type changedLine struct {
	// mark is - for a line that is gone, and + for a new one.
	mark string
	// number is that of the line in the file that has it, counted from 1.
	number int
	text   string
}

// changedLines returns the lines to take from before, and to add, to get after.
// A line that has moved is both.
func changedLines(before, after []string) []changedLine {
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	oldEnd, newEnd := len(before), len(after)
	for oldEnd > start && newEnd > start && before[oldEnd-1] == after[newEnd-1] {
		oldEnd--
		newEnd--
	}
	common := commonAfter(before[start:oldEnd], after[start:newEnd])
	var changed []changedLine
	for i, j := start, start; i < oldEnd || j < newEnd; {
		switch {
		case common != nil && i < oldEnd && j < newEnd && before[i] == after[j]:
			i++
			j++
		case j == newEnd || i < oldEnd && (common == nil || common[i-start+1][j-start] >= common[i-start][j-start+1]):
			changed = append(changed, changedLine{"-", i + 1, before[i]})
			i++
		default:
			changed = append(changed, changedLine{"+", j + 1, after[j]})
			j++
		}
	}
	return changed
}

// commonAfter returns a table of how many lines, at most, before and after have in common in the same order.
// The entry at i and j counts from line i of before and line j of after to their ends.
// It returns nil for files that are too long to compare that way.
func commonAfter(before, after []string) [][]int32 {
	const most = 4 << 20
	if len(before)*len(after) > most {
		return nil
	}
	common := make([][]int32, len(before)+1)
	for i := range common {
		common[i] = make([]int32, len(after)+1)
	}
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			if before[i] == after[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	return common
}

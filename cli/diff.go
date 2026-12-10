// diff.go writes the unified diff of two sets of files, safe to show on a terminal.

package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// diffContext is the number of unchanged lines a hunk shows on each side of a change.
const diffContext = 3

// diffLine is one line of a file's diff: kept, removed or added.
type diffLine struct {
	// mark is ' ', '-' or '+'.
	mark byte
	// text is the line with its newline, which a file's last line may lack.
	text string
}

// unifiedDiff answers the unified diff from the files old to the files new, each a map of name to content.
// Files come in name order, and an equal file is left out.
// A file that is binary on either side shows both sides' hashes in place of hunks.
// Every name and line goes through escapeForTerminal.
func unifiedDiff(old, new map[string][]byte) string {
	names := slices.Collect(maps.Keys(old))
	names = slices.AppendSeq(names, maps.Keys(new))
	slices.Sort(names)

	var diff strings.Builder
	for _, name := range slices.Compact(names) {
		before, wasThere := old[name]
		after, isThere := new[name]
		if wasThere && isThere && bytes.Equal(before, after) {
			continue
		}
		escaped := escapeForTerminal(name, false)
		from, to := "/dev/null", "/dev/null"
		if wasThere {
			from = "a/" + escaped
		}
		if isThere {
			to = "b/" + escaped
		}
		fmt.Fprintf(&diff, "--- %s\n+++ %s\n", from, to)
		if isBinary(before) || isBinary(after) {
			fmt.Fprintf(&diff, "binary file %s: %s -> %s\n",
				escaped, hashOfSide(before, wasThere), hashOfSide(after, isThere))
			continue
		}
		writeHunks(&diff, compareLines(splitLines(before), splitLines(after)))
	}
	return diff.String()
}

func isBinary(content []byte) bool {
	return bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content)
}

func hashOfSide(content []byte, present bool) string {
	if !present {
		return "/dev/null"
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// splitLines answers content's lines, each with its newline.
func splitLines(content []byte) []string {
	lines := strings.SplitAfter(string(content), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// maxTableCells bounds the table compareMiddle builds, whose size is the product of the two line counts.
const maxTableCells = 16_000_000

// compareLines answers the diff from before to after.
// It keeps the lines the two open and end with alike, and between those a longest common subsequence.
// Where the counts of the lines between multiply past maxTableCells, none of those is kept.
// Where lines are replaced, the removed ones come first.
func compareLines(before, after []string) []diffLine {
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before)-prefix && suffix < len(after)-prefix &&
		before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	lines := markLines(' ', before[:prefix])
	lines = append(lines, compareMiddle(before[prefix:len(before)-suffix], after[prefix:len(after)-suffix])...)
	return append(lines, markLines(' ', before[len(before)-suffix:])...)
}

// markLines answers each of lines as a diff line with mark.
func markLines(mark byte, lines []string) []diffLine {
	marked := make([]diffLine, 0, len(lines))
	for _, text := range lines {
		marked = append(marked, diffLine{mark, text})
	}
	return marked
}

// compareMiddle answers the diff from before to after that keeps a longest common subsequence of their lines.
// Past maxTableCells it removes every line of before and then adds every line of after.
func compareMiddle(before, after []string) []diffLine {
	if len(before)*len(after) > maxTableCells {
		return append(markLines('-', before), markLines('+', after)...)
	}
	// common[i][j] is the length of a longest common subsequence of before[i:] and after[j:].
	common := make([][]int, len(before)+1)
	for i := range common {
		common[i] = make([]int, len(after)+1)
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

	var lines []diffLine
	i, j := 0, 0
	for i < len(before) || j < len(after) {
		switch {
		case i < len(before) && j < len(after) && before[i] == after[j]:
			lines = append(lines, diffLine{' ', before[i]})
			i, j = i+1, j+1
		case i < len(before) && (j == len(after) || common[i+1][j] >= common[i][j+1]):
			lines = append(lines, diffLine{'-', before[i]})
			i++
		default:
			lines = append(lines, diffLine{'+', after[j]})
			j++
		}
	}
	return lines
}

// writeHunks writes the hunks of lines to diff.
// Changes whose contexts meet share one hunk.
func writeHunks(diff *strings.Builder, lines []diffLine) {
	var changes []int
	for i, line := range lines {
		if line.mark != ' ' {
			changes = append(changes, i)
		}
	}
	// oldBefore and newBefore count the lines of each side that precede lines[counted].
	oldBefore, newBefore, counted := 0, 0, 0
	for first := 0; first < len(changes); {
		last := first
		for last+1 < len(changes) && changes[last+1]-changes[last] <= 2*diffContext+1 {
			last++
		}
		start := max(changes[first]-diffContext, 0)
		end := min(changes[last]+diffContext+1, len(lines))
		first = last + 1

		skippedOld, skippedNew := countSides(lines[counted:start])
		oldBefore, newBefore, counted = oldBefore+skippedOld, newBefore+skippedNew, start
		oldCount, newCount := countSides(lines[start:end])
		fmt.Fprintf(diff, "@@ -%d,%d +%d,%d @@\n",
			hunkStart(oldBefore, oldCount), oldCount, hunkStart(newBefore, newCount), newCount)
		for _, line := range lines[start:end] {
			text, terminated := strings.CutSuffix(line.text, "\n")
			fmt.Fprintf(diff, "%c%s\n", line.mark, escapeForTerminal(text, true))
			if !terminated {
				diff.WriteString("\\ No newline at end of file\n")
			}
		}
	}
}

// countSides answers how many of lines the old side holds, and how many the new side.
func countSides(lines []diffLine) (old, new int) {
	for _, line := range lines {
		if line.mark != '+' {
			old++
		}
		if line.mark != '-' {
			new++
		}
	}
	return old, new
}

// hunkStart answers the line number a hunk header gives for a side with before lines ahead of the hunk.
// A side with no line in the hunk is numbered by the line before it.
func hunkStart(before, count int) int {
	if count == 0 {
		return before
	}
	return before + 1
}

// made.go finds out whether a commit was made when git ended as if it was not.

package door

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// longestCheck is how long git may take to say what the last commit is, after a commit that failed or was stopped.
const longestCheck = 5 * time.Second

// signedOff begins the line that git adds to a message for the option --signoff.
const signedOff = "Signed-off-by:"

// head returns the name of the last commit, and nothing when there is none yet.
func (small *smallTent) head(ctx context.Context) (string, error) {
	const noneFound = 1
	did, err := small.ask(ctx, run{arguments: []string{"rev-parse", "--verify", "--quiet", "HEAD"}}, noneFound)
	return strings.TrimSpace(string(did.output)), err
}

// hasCommitted reports whether the last commit is one with message, made right after the commit before.
// before is empty when there was none. It reports false when nobody waits for the answer any longer.
func (small *smallTent) hasCommitted(ctx context.Context, before string, message []byte) bool {
	if errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	// The time of the command itself may be over.
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), longestCheck)
	defer cancel()
	did, err := small.ask(limited, run{arguments: []string{"cat-file", "commit", "HEAD"}})
	if err != nil {
		return false
	}
	headers, written, _ := strings.Cut(string(did.output), "\n\n")
	parent := ""
	for line := range strings.SplitSeq(headers, "\n") {
		if name, isParent := strings.CutPrefix(line, "parent "); isParent {
			parent = name
			break
		}
	}
	return parent == before && slices.Equal(linesOf(written), linesOf(string(message)))
}

// linesOf returns the lines of a commit message that git leaves as they are: those that hold text and sign nothing off.
// Git may remove the spaces that end a line, so they are left out.
func linesOf(message string) []string {
	var lines []string
	for line := range strings.SplitSeq(message, "\n") {
		if line = strings.TrimRight(line, " \t\r\v\f"); line != "" && !strings.HasPrefix(line, signedOff) {
			lines = append(lines, line)
		}
	}
	return lines
}

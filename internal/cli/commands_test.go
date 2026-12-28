// commands_test.go walks the tree of commands. It lies in the package itself, since only the package can reach the tree.

package cli

import (
	"io"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

func TestEveryCommandHasAShortLineAndALongerText(t *testing.T) {
	t.Parallel()
	walked := map[string]bool{}
	var walk func(command *cobra.Command)
	walk = func(command *cobra.Command) {
		path, short := command.CommandPath(), command.Short
		walked[path] = true
		first, _ := utf8.DecodeRuneInString(short)
		if !unicode.IsLower(first) || strings.Contains(short, "\n") || strings.HasSuffix(short, ".") {
			t.Errorf("%s has the Short %q; want one line with a lower-case first letter and no final period", path, short)
		}
		// The root and the help command say all there is to say in one line.
		oneLineIsEnough := !command.HasParent() || command.Name() == "help"
		long := strings.TrimSpace(command.Long)
		if long == "" || long == short || !oneLineIsEnough && !strings.Contains(long, "\n") {
			t.Errorf("%s has the Long %q; want a line beyond the summary", path, command.Long)
		}
		for _, below := range command.Commands() {
			walk(below)
		}
	}
	walk(newRoot(program{}, nil, io.Discard, new(int)))
	for _, path := range []string{"tenter run", "tenter help", "tenter completion bash"} {
		if !walked[path] {
			t.Errorf("the walk did not reach %s", path)
		}
	}
}

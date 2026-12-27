// words_test.go tests which command lines the door takes, and what it reads in them.

package door_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/door"
)

func TestOnlyListedOptionsAreTaken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		// line is split at its spaces. The first word is the command.
		line string
		want door.Words
		// refused is a part of the error, and is empty when the line is taken.
		refused string
	}{
		{line: "add -fv a --chmod=+x -- -b", want: door.Words{Command: "add",
			Options: []string{"--force", "--verbose", "--chmod=+x"}, Paths: []string{"a", "-b"}}},
		{line: "stage --all --chmod -x -n", want: door.Words{Command: "add", Options: []string{"--all", "--chmod=-x", "--dry-run"}}},
		{line: "add -AuN --force --verbose", want: door.Words{Command: "add",
			Options: []string{"--all", "--update", "--intent-to-add", "--force", "--verbose"}}},
		{line: "add --update --intent-to-add --dry-run", want: door.Words{Command: "add",
			Options: []string{"--update", "--intent-to-add", "--dry-run"}}},
		{line: "commit --all --quiet --signoff --no-verify --no-gpg-sign --dry-run --file x", want: door.Words{Command: "commit",
			Options:     []string{"--all", "--quiet", "--signoff", "--no-verify", "--no-gpg-sign", "--dry-run"},
			MessageFile: "x"}},
		{line: "commit --include --only", want: door.Words{Command: "commit", Options: []string{"--include", "--only"}}},
		{line: "add --pathspec-from-file=- --pathspec-file-nul", want: door.Words{Command: "add", PathFile: "-", HasZeroBytes: true}},
		{line: "commit -qm first -msecond --message=a=b --message fourth -s", want: door.Words{Command: "commit",
			Options: []string{"--quiet", "--signoff"}, Messages: []string{"first", "second", "a=b", "fourth"}}},
		{line: "commit -nF - --allow-empty", want: door.Words{Command: "commit",
			Options: []string{"--no-verify", "--allow-empty"}, MessageFile: "-"}},
		{line: "commit -am text", want: door.Words{Command: "commit", Options: []string{"--all"}, Messages: []string{"text"}}},
		{line: "commit -im x a -- -b", want: door.Words{Command: "commit", Options: []string{"--include"}, Messages: []string{"x"},
			Paths: []string{"a", "-b"}}},
		{line: "commit -o -mx --pathspec-from-file list", want: door.Words{Command: "commit", Options: []string{"--only"},
			Messages: []string{"x"}, PathFile: "list"}},

		{line: "add --upd", refused: "--upd"},
		{line: "add -vp", refused: "add whole files"},
		{line: "add --chmod=+w a", refused: "+x or -x"},
		{line: "add --all=x", refused: "no value"},
		{line: "add --pathspec-from-file=x a", refused: "together"},
		{line: "add --pathspec-file-nul", refused: "--pathspec-from-file"},
		{line: "commit --mess x", refused: "--mess"},
		{line: "commit --amend", refused: "make a new commit"},
		{line: "commit --author=x -m x", refused: "leave it out"},
		{line: "commit -m x -F y", refused: "together"},
		{line: "commit -m", refused: "needs a value"},
	}
	for _, tt := range tests {
		words := strings.Fields(tt.line)
		got, err := door.ReadWords(words[0], words[1:])
		if tt.refused != "" {
			if err == nil || !strings.Contains(err.Error(), tt.refused) {
				t.Errorf("%s: the error is %v; want it to hold %q", tt.line, err, tt.refused)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: ReadWords = %+v, %v; want %+v", tt.line, got, err, tt.want)
		}
	}
}

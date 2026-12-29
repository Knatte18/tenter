// commands_test.go walks the tree of commands. It lies in the package itself, since only the package can reach the tree.

package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// describedOption is an option as the example for both languages describes it.
type describedOption struct {
	Name        string `json:"name"`
	Line        string `json:"line"`
	TakesFolder bool   `json:"takes_folder"`
}

// describedCommand is a command as the example for both languages describes it.
type describedCommand struct {
	Name    string            `json:"name"`
	Line    string            `json:"line"`
	Options []describedOption `json:"options"`
}

func TestCommandsAreThoseOfTheExampleAndHaveALongerText(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(filepath.Join("..", "..", "examples", "commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want []describedCommand
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatal(err)
	}
	got := map[string]describedCommand{}
	for _, command := range newRoot(program{}, nil, io.Discard).Commands() {
		described := describedCommand{Name: command.Name(), Line: command.Short}
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			_, usage := pflag.UnquoteUsage(flag)
			described.Options = append(described.Options,
				describedOption{Name: flag.Name, Line: usage, TakesFolder: flag.Value.Type() != "bool"})
		})
		got[described.Name] = described
		if !strings.Contains(strings.TrimSpace(command.Long), "\n") {
			t.Errorf("tenter %s has the Long %q; want a line beyond the summary", described.Name, command.Long)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the tree holds %d commands; want %d", len(got), len(want))
	}
	for _, one := range want {
		if !reflect.DeepEqual(got[one.Name], one) {
			t.Errorf("the tree has the command %+v; want %+v", got[one.Name], one)
		}
	}
}

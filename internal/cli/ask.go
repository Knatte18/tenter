// ask.go asks the user a question in the terminal.

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Knatte18/tenter/internal/terminal"
)

// The option that answers yes to the question of a command.
const (
	sureName   = "yes"
	sureOption = "--" + sureName
)

// canAsk reports whether there is a terminal to ask in.
func (p program) canAsk() bool {
	return terminal.IsTerminal(p.input) && terminal.IsTerminal(p.errors)
}

// ask asks question, and reports whether the answer is a yes. There must be a terminal to ask in.
func (p program) ask(question string) (bool, error) {
	fmt.Fprintf(p.errors, "tenter: %s [y/N] ", question)
	answer, err := bufio.NewReader(p.input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes", nil
}

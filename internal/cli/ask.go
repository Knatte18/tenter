// ask.go asks the user a question in the terminal.

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// The option that answers yes to the question of a command.
const (
	sureName   = "yes"
	sureOption = "--" + sureName
)

// canAsk reports whether there is a terminal to ask in.
func (p program) canAsk() bool {
	return isTerminal(p.input) && isTerminal(p.errors)
}

// isTerminal reports whether stream is an open terminal.
func isTerminal(stream any) bool {
	file, isFile := stream.(*os.File)
	return isFile && term.IsTerminal(int(file.Fd()))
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

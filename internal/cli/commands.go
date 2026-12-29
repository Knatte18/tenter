// commands.go gathers the commands that are done here in one tree.
// It says what is wrong with such a command that is not written right.

package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// newRoot returns the command tenter, with every command that is done here below it.
// Each gives refusal before it does anything but print its help, unless refusal is nil.
// The help is written to printed.
func newRoot(p program, refusal error, printed io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:  "tenter",
		Args: cobra.ArbitraryArgs,
		RunE: refuseName,

		SilenceErrors:         true,
		SilenceUsage:          true,
		DisableFlagsInUseLine: true,
		CompletionOptions:     cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetOut(printed)
	root.SetErr(io.Discard)
	root.SetFlagErrorFunc(explainOption)
	own := []*cobra.Command{p.newUp(), p.newRun(), p.newShow(), p.newDown()}
	for _, one := range own {
		one.PreRunE = func(*cobra.Command, []string) error { return refusal }
	}
	root.AddCommand(own...)
	root.InitDefaultHelpFlag()
	return root
}

// argumentsHere returns the arguments that have root do what a user asks for with the arguments given.
// It reports false when they name no command below root.
func argumentsHere(root *cobra.Command, arguments []string) ([]string, bool) {
	isDoneHere := func(name string) bool {
		return slices.ContainsFunc(root.Commands(), func(one *cobra.Command) bool { return one.Name() == name })
	}
	if len(arguments) > 1 && arguments[0] == "help" {
		return argumentsForHelp(arguments, isDoneHere)
	}
	at := slices.IndexFunc(arguments, func(word string) bool { return !isOption(word) })
	return arguments, at >= 0 && isDoneHere(arguments[at])
}

// argumentsForHelp returns the arguments that print the help that arguments, which begin with help, ask for.
// It returns arguments as they are and reports false when the first word after help is not one isDoneHere accepts.
// It does the same when an option stands before any --, since that is an option of help itself.
func argumentsForHelp(arguments []string, isDoneHere func(string) bool) ([]string, bool) {
	words := slices.Clone(arguments[1:])
	end := slices.Index(words, "--")
	if end < 0 {
		end = len(words)
	}
	if slices.ContainsFunc(words[:end], isOption) {
		return arguments, false
	}
	if end < len(words) {
		words = slices.Delete(words, end, end+1)
	}
	if len(words) == 0 || !isDoneHere(words[0]) {
		return arguments, false
	}
	return []string{words[0], "--help"}, true
}

// isOption reports whether word begins with a dash and is more than that dash.
func isOption(word string) bool {
	return word != "-" && strings.HasPrefix(word, "-")
}

// execute runs the command of root that arguments name.
// It refuses arguments that hold, before that name, an option or a word that does not belong there.
func execute(root *cobra.Command, arguments []string) error {
	// Execute takes an option that stands before the command's name for one of that command.
	// It can also pass over words that stand there, and Traverse does neither.
	asked, rest, err := root.Traverse(arguments)
	if err != nil {
		return explainOption(root, err)
	}
	found, _, _ := root.Find(arguments)
	// A command with others below it does nothing of its own, so it can be left to say what is wrong.
	if found == asked || found.HasSubCommands() {
		return root.Execute()
	}
	if err := asked.ParseFlags(rest); err != nil {
		return explainOption(asked, err)
	}
	return refuseName(asked, asked.Flags().Args())
}

// refuseName returns the refusal of arguments that name no command below command, or that are empty.
// The first of them may be an empty word.
func refuseName(command *cobra.Command, arguments []string) error {
	advice := command.CommandPath() + " --help lists the commands"
	if len(arguments) == 0 || arguments[0] == "" {
		return errors.New("name a command: " + advice)
	}
	return fmt.Errorf("unknown command %s: %s", arguments[0], advice)
}

// explainOption returns err, which reading the options of command gave, in tenter's own words when it has some.
func explainOption(command *cobra.Command, err error) error {
	var unknown *pflag.NotExistError
	var missing *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	var malformed *pflag.InvalidSyntaxError
	switch {
	case errors.As(err, &malformed):
		return fmt.Errorf("%s has no option %s", command.CommandPath(), malformed.GetSpecifiedFlag())
	case errors.As(err, &unknown):
		option := "--" + unknown.GetSpecifiedName()
		// The name of a short option is its first byte alone, so the letters are taken as they were written.
		if letters := unknown.GetSpecifiedShortnames(); letters != "" {
			option = "-" + letters
		}
		return fmt.Errorf("%s has no option %s", command.CommandPath(), option)
	case errors.As(err, &missing):
		// --write is the only option that needs a value.
		return errNoWriteFolder
	case errors.As(err, &invalid):
		// Every option that can get a wrong value is a switch.
		return fmt.Errorf("the option --%s takes true or false, and got %s", invalid.GetFlag().Name, invalid.GetValue())
	}
	return err
}

// takeNothing refuses every argument that is not an option.
func takeNothing(command *cobra.Command, arguments []string) error {
	if len(arguments) > 0 {
		return fmt.Errorf("%s takes no arguments, and got %s", command.CommandPath(), strings.Join(arguments, " "))
	}
	return nil
}

// takeOnePath refuses more than one argument, and an empty one.
func takeOnePath(command *cobra.Command, arguments []string) error {
	if len(arguments) > 1 {
		return fmt.Errorf("%s takes one path, and got %d arguments", command.CommandPath(), len(arguments))
	}
	if len(arguments) == 1 && arguments[0] == "" {
		return fmt.Errorf("%s got an empty path", command.CommandPath())
	}
	return nil
}

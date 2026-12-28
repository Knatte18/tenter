// commands.go gathers tenter's commands in one tree, and says what is wrong with a command that is not written right.

package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// suggestionDistance is the most letters that a misspelt command may differ in from one that is suggested for it.
const suggestionDistance = 2

// newRoot returns the command tenter, with every other command below it.
// Each that is not a help or a completion gives refusal before it does anything, unless refusal is nil.
// The help and the completion scripts are written to printed, and the exit code of a program in a tent to code.
func newRoot(p program, refusal error, printed io.Writer, code *int) *cobra.Command {
	root := &cobra.Command{
		Use:   "tenter",
		Short: "run a program in a tent, where it sees only what a policy opens",
		Long:  "tenter runs a program on Linux in a tent, where it sees only what a policy opens.",
		Args:  cobra.ArbitraryArgs,
		RunE:  refuseName,

		SilenceErrors:              true,
		SilenceUsage:               true,
		DisableFlagsInUseLine:      true,
		SuggestionsMinimumDistance: suggestionDistance,
	}
	root.SetOut(printed)
	// Cobra writes only notes on completion there, which are not in tenter's form.
	root.SetErr(io.Discard)
	root.SetFlagErrorFunc(explainOption)
	own := []*cobra.Command{p.newInit(), p.newUp(), p.newRun(code), p.newShow(), p.newList(), p.newCamps(), p.newLog(), p.newDown()}
	for _, one := range own {
		one.PreRunE = func(*cobra.Command, []string) error { return refusal }
	}
	root.AddCommand(own...)
	root.SetHelpCommand(newHelp())
	root.InitDefaultHelpCmd()
	root.InitDefaultHelpFlag()
	addCompletion(root)
	return root
}

// newHelp returns the command that prints the help of another command.
func newHelp() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "print the help of tenter or of one command",
		Long:  "Prints the help of the command, or that of tenter as a whole without one.",
		Example: `  tenter help
  tenter help run`,
		ValidArgsFunction: completeCommandName,
		RunE: func(command *cobra.Command, arguments []string) error {
			asked, rest, err := command.Root().Find(arguments)
			if err != nil {
				return err
			}
			if asked.HasSubCommands() && len(rest) > 0 {
				return refuseName(asked, rest)
			}
			asked.InitDefaultHelpFlag()
			return asked.Help()
		},
	}
}

// completeCommandName returns the commands below the one that arguments name whose names begin with typed.
// Each comes with its Short, and the shell is told to offer no files.
func completeCommandName(command *cobra.Command, arguments []string, typed string) ([]cobra.Completion, cobra.ShellCompDirective) {
	asked, rest, err := command.Root().Find(arguments)
	if err != nil || len(rest) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var names []cobra.Completion
	for _, below := range asked.Commands() {
		if below.IsAvailableCommand() && strings.HasPrefix(below.Name(), typed) {
			names = append(names, cobra.CompletionWithDesc(below.Name(), below.Short))
		}
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

// addCompletion adds the command that prints completion scripts, for the shells that Linux users have.
func addCompletion(root *cobra.Command) {
	root.InitDefaultCompletionCmd()
	completion, _, err := root.Find([]string{"completion"})
	if err != nil {
		panic(err)
	}
	completion.Short = "print a script that completes tenter's commands in a shell"
	completion.Args = cobra.ArbitraryArgs
	completion.RunE = refuseName
	completion.DisableFlagsInUseLine = true
	completion.SuggestionsMinimumDistance = suggestionDistance
	// The options before a shell's name are read before Cobra adds the help option itself.
	completion.InitDefaultHelpFlag()
	for _, shell := range completion.Commands() {
		if shell.Name() == "powershell" {
			completion.RemoveCommand(shell)
		}
		shell.Short = "print the completion script for " + shell.Name()
		shell.Args = takeNothing
	}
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
	if near := command.SuggestionsFor(arguments[0]); len(near) > 0 {
		return fmt.Errorf("unknown command %s: did you mean %s? %s", arguments[0], strings.Join(near, " or "), advice)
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

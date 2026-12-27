// commands.go holds the list of tenter's commands with their help texts, and finds the help that a user asks for.

package cli

import (
	"fmt"
	"slices"
	"strings"
)

// runName is the name of the command whose last arguments belong to another program.
const runName = "run"

// command is one command of tenter.
type command struct {
	name string
	// form is what can follow the name, and is empty when nothing can.
	form string
	// summary is one line on what the command does.
	summary string
	// details is the rest of the help: what else the user should know, each option, and examples.
	details string
	// run runs the command with the arguments after its name, and returns the exit code.
	run func(p program, arguments []string) (int, error)
}

// commands holds every command, in the order they are shown.
var commands = []command{
	{
		name:    "init",
		form:    "[folder]",
		summary: "Makes a first policy in the folder",
		details: `The policy is the file _tenter/policy.yaml, which says what the tents of the project open.
Without a folder, it is made in the one you stand in.
A folder that already has a _tenter is left as it is.
`,
		run: endingWithDone(program.init),
	},
	{
		name:    "up",
		form:    "[--yes] [folder]",
		summary: "Starts the camp of the project in the folder",
		details: `The folder is a _tenter folder, or one that holds a _tenter folder.
Without a folder, it is the one that the variable TENTER_CONFIG_DIR names, or else the one you stand in.
A camp that is already started gets a new camp daemon, and its tents live on.
It also copies the shipped packs in use to _tenter/packs, and replaces an older copy that nobody has changed.
tenter up asks before it lets the tents use a login that is new or changed.

Options:
  --yes  Agrees to the logins it shows, without asking
`,
		run: endingWithDone(program.up),
	},
	{
		name:    runName,
		form:    "[--write <folder>]... <program> [argument]...",
		summary: "Runs the program in a new tent",
		details: `The program starts in the folder you stand in, which the camp must cover.
tenter run first copies a shipped pack in use that is missing in _tenter/packs.
Everything after the program's name goes to the program, also --help.
The exit code is the program's own, or 128 and the signal's number when a signal ended it.
It is 125 when tenter could not start the program.

Options:
  --write <folder>  Lets the program change only this folder of the project. Can be given several times

Examples:
  tenter run bash
  tenter run --write ./docs claude --resume
`,
		run: program.runProgram,
	},
	{
		name:    "show",
		form:    "[path]",
		summary: "Shows all that a tent started here would open, or whether one path is open and why",
		details: `It makes no tent and changes nothing.

Examples:
  tenter show
  tenter show .env
`,
		run: endingWithDone(program.show),
	},
	{
		name:    "list",
		summary: "Lists the running tents of this camp",
		details: `The camp is the one that covers the folder you stand in.
Each line has the program, its folder, when it started, and the process number of its tenter run.
`,
		run: endingWithDone(program.list),
	},
	{
		name:    "camps",
		form:    "[--json]",
		summary: "Lists all your camps",
		details: `It lists the same camps from any folder.

Options:
  --json  Prints the camps as JSON, for a program to read
`,
		run: endingWithDone(program.listCamps),
	},
	{
		name:    "log",
		form:    "[--refused]",
		summary: "Shows what the tents asked the network for",
		details: `The tents are those of the camp that covers the folder you stand in.

Options:
  --refused  Shows only the refused addresses, each once
`,
		run: endingWithDone(program.showLog),
	},
	{
		name:    "down",
		form:    "[--yes]",
		summary: "Stops the camp and its tents",
		details: `The camp is the one that covers the folder you stand in.
tenter down asks before it stops running tents.

Options:
  --yes  Stops running tents without asking
`,
		run: endingWithDone(program.down),
	},
}

// endingWithDone returns run as a command that ends with the exit code for done unless it fails.
func endingWithDone(run func(p program, arguments []string) error) func(p program, arguments []string) (int, error) {
	return func(p program, arguments []string) (int, error) {
		return exitDone, run(p, arguments)
	}
}

// findCommand returns the command called name, and whether there is one.
func findCommand(name string) (found command, isKnown bool) {
	i := slices.IndexFunc(commands, func(one command) bool { return one.name == name })
	if i < 0 {
		return command{}, false
	}
	return commands[i], true
}

// commandsText names every command in one line, which ends by naming the help.
func commandsText() string {
	var names []string
	for _, one := range commands {
		names = append(names, one.name)
	}
	last := len(names) - 1
	return "the commands are " + strings.Join(names[:last], ", ") + " and " + names[last] + ": see tenter --help"
}

// askedHelp returns the help that the arguments of tenter ask for, and whether they ask for any.
func askedHelp(arguments []string) (text string, isAsked bool) {
	if len(arguments) == 0 {
		return "", false
	}
	name, rest := arguments[0], arguments[1:]
	if name == "help" || isHelpOption(name) {
		return overview(), true
	}
	asked, isKnown := findCommand(name)
	if name == runName {
		rest = beforeProgram(rest)
	}
	if !isKnown || !slices.ContainsFunc(rest, isHelpOption) {
		return "", false
	}
	return asked.help(), true
}

// isHelpOption reports whether argument is an option that asks for help.
func isHelpOption(argument string) bool {
	return argument == "--help" || argument == "-h"
}

// overview returns the help of tenter as a whole, with a line for each command.
func overview() string {
	var text strings.Builder
	text.WriteString("tenter runs a program on Linux in a tent, where it sees only what a policy opens.\n\nCommands:\n")
	for _, one := range commands {
		fmt.Fprintf(&text, "  tenter %-5s  %s\n", one.name, one.summary)
	}
	text.WriteString("\ntenter <command> --help says more about a command.\n")
	return text.String()
}

// help returns the help of the command: how it is written, what it does, and its options.
func (c command) help() string {
	return strings.TrimSpace("tenter "+c.name+" "+c.form) + "\n\n" + c.summary + ".\n" + c.details
}

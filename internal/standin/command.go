// command.go reads what git was asked for, and finds out whether the lock can be why it failed.

package standin

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// commandPrefix is what a name of git begins with when the rest of it is the command.
const commandPrefix = "git-"

// valueOptions holds git's own options that take the next argument as their value.
var valueOptions = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--attr-source",
	"--super-prefix", "--shallow-file"}

// askingWords holds the commands that change nothing in a git folder. The empty one is git without a command.
var askingWords = []string{"", "status", "diff", "log", "show", "grep", "blame", "ls-files", "ls-tree", "cat-file", "rev-parse",
	"rev-list", "merge-base", "describe", "shortlog", "show-ref", "for-each-ref", "check-ignore", "check-attr", "help", "version"}

// folderVariables holds the variables that lead git to other folders or files than those it finds itself.
var folderVariables = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"}

// What the agent reads when a command failed and the git folder is locked.
const (
	lockedText = "tenter: .git is locked in the tent, so what changes it fails there. "
	commitText = "A commit is made outside the tent: ask for it there."
	// insteadText is for every command but those that make a commit.
	insteadText = "Undo a change with git show HEAD:<file> > <file>, use rm or mv in place of git rm or git mv, " +
		"and ask for anything else to be run outside the tent."
	aliasText = " Git has no command of this name: if it is an alias, write add or commit out."
)

// command is what git was asked for.
type command struct {
	// options are those of git itself, which stand before the word.
	options []string
	// word is the name of the command, and empty when there is none.
	word string
	// namesFolders is true when an option or a variable leads git to other folders than those it finds itself.
	namesFolders bool
}

// readCommand returns the command in arguments, which begin with the name that git was started by.
func readCommand(arguments []string) command {
	isSet := func(variable string) bool { _, isSet := os.LookupEnv(variable); return isSet }
	asked := command{namesFolders: slices.ContainsFunc(folderVariables, isSet)}
	if word, isCommand := strings.CutPrefix(filepath.Base(arguments[0]), commandPrefix); isCommand {
		asked.word = word
		return asked
	}
	rest := arguments[1:]
	for i := 0; i < len(rest); i++ {
		option := rest[i]
		if !strings.HasPrefix(option, "-") {
			asked.options, asked.word = rest[:i], option
			return asked
		}
		switch name, _, _ := strings.Cut(option, "="); name {
		case "-h", "--help", "-v", "--version":
			return asked
		case "--git-dir", "--work-tree":
			asked.namesFolders = true
		}
		if slices.Contains(valueOptions, option) {
			i++
		}
	}
	return asked
}

// onlyAsks reports whether the command is known to change nothing in a git folder.
func (asked command) onlyAsks() bool {
	return slices.Contains(askingWords, asked.word)
}

// isForCommit reports whether the command is one of those that a commit is made with.
func (asked command) isForCommit() bool {
	return slices.Contains([]string{"add", "stage", "commit"}, asked.word)
}

// hasFailed reports whether code, which the command ended with, means that it failed.
func (asked command) hasFailed(code int) bool {
	const isNotSet = 1
	return code != 0 && !(asked.word == "config" && code == isNotSet)
}

// isLocked reports whether the command works in a repository whose git folder cannot be written.
func (asked command) isLocked() bool {
	const writable = 2 // W_OK
	folder, err := ask(append(slices.Clone(asked.options), "rev-parse", "--path-format=absolute", "--git-dir")...)
	return err == nil && syscall.Access(strings.TrimSuffix(folder, "\n"), writable) != nil
}

// advice returns the line about why the command failed and what to do instead.
func (asked command) advice() string {
	if asked.isForCommit() {
		return lockedText + commitText
	}
	text := lockedText + insteadText
	known, err := ask("--list-cmds=main,others")
	if err == nil && !slices.Contains(strings.Fields(known), asked.word) {
		text += aliasText
	}
	return text
}

// ask returns what the real git writes when it is started with arguments.
func ask(arguments ...string) (string, error) {
	output, err := exec.Command(RealGit, arguments...).Output()
	return string(output), err
}

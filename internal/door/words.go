// words.go reads the words that stand after add or commit on a command line, and knows which options the door takes.

package door

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// use says what an option is for.
type use int

// The uses of an option.
const (
	// passedOn is an option that git gets as it is.
	passedOn use = iota
	// takesMode is one that git gets with +x or -x.
	takesMode
	// takesMessage is one whose value is a paragraph of the message.
	takesMessage
	// takesMessageFile is one whose value is a file with the message.
	takesMessageFile
	// takesPathFile is one whose value is a file with paths.
	takesPathFile
	// endsPathsWithZero says that a zero byte ends each path in that file.
	endsPathsWithZero
)

// takenOption is an option that the door takes.
type takenOption struct {
	// short is the letter of its short form, and 0 when it has none.
	short byte
	// long is its long form, with the dashes.
	long string
	use  use
}

// pathOptions holds the options for a file with paths, which both commands have.
var pathOptions = []takenOption{{long: "--pathspec-from-file", use: takesPathFile}, {long: "--pathspec-file-nul", use: endsPathsWithZero}}

// takenOptions holds the options that the door takes, by command.
var takenOptions = map[string][]takenOption{
	addCommand: append([]takenOption{
		{short: 'A', long: "--all"}, {short: 'u', long: "--update"}, {short: 'f', long: "--force"}, {short: 'n', long: "--dry-run"},
		{short: 'v', long: "--verbose"}, {short: 'N', long: "--intent-to-add"}, {long: "--chmod", use: takesMode},
	}, pathOptions...),
	commitCommand: append([]takenOption{
		{short: 'm', long: "--message", use: takesMessage}, {short: 'F', long: "--file", use: takesMessageFile},
		{short: 'q', long: "--quiet"}, {short: 's', long: "--signoff"}, {short: 'n', long: "--no-verify"},
		{long: "--no-gpg-sign"}, {long: "--allow-empty"}, {long: "--dry-run"},
	}, pathOptions...),
}

// stagedAdvice says how files get into a commit.
const stagedAdvice = "add the files with git add first, and commit what is staged"

// errCommitPaths means that a commit names paths.
var errCommitPaths = errors.New("the git door takes no paths for git commit yet: " + stagedAdvice)

// insteadOf says what to do instead of some options that the door does not take, by command and option.
var insteadOf = map[string]map[string]string{
	addCommand: {
		"-p": "add whole files", "--patch": "add whole files", "-e": "add whole files", "--edit": "add whole files",
		"-i": "name the files", "--interactive": "name the files",
	},
	commitCommand: {
		"-a": stagedAdvice, "--all": stagedAdvice, "-i": stagedAdvice, "--include": stagedAdvice, "-o": stagedAdvice, "--only": stagedAdvice,
		"-p": stagedAdvice, "--patch": stagedAdvice,
		"--amend":   "make a new commit, since the door changes none that is there",
		"--no-edit": "leave it out, and give the message with -m",
		"-e":        "give the whole message with -m", "--edit": "give the whole message with -m",
		"--author":  "leave it out, since a commit has the name in the git settings outside the tent",
		"--trailer": "write it as the last line of the message",
	},
}

// Words is what the words after a command ask for.
type Words struct {
	// Command is add or commit.
	Command string
	// Options holds the options without a text of their own, each in its long form.
	Options []string
	// Messages holds the paragraphs of the message.
	Messages []string
	// MessageFile is the file with the message, where - is standard input. It is empty when there is none.
	MessageFile string
	// Paths is empty when there is a PathFile.
	Paths []string
	// PathFile is the file with the paths, where - is standard input. It is empty when there is none.
	PathFile string
	// HasZeroBytes is true when a zero byte ends each path in PathFile, and false when a line break does.
	HasZeroBytes bool
}

// ReadWords reads the words after the command, which is add, stage or commit, as git would.
// It refuses what the door does not take, and the error says what to do instead.
func ReadWords(command string, words []string) (Words, error) {
	if command == "stage" {
		command = addCommand
	}
	read := Words{Command: command}
	for len(words) > 0 {
		word := words[0]
		words = words[1:]
		var err error
		switch {
		case word == "--":
			read.Paths = append(read.Paths, words...)
			words = nil
		case word == "-" || !strings.HasPrefix(word, "-"):
			read.Paths = append(read.Paths, word)
		case strings.HasPrefix(word, "--"):
			words, err = read.takeLong(word, words)
		default:
			words, err = read.takeShort(word[1:], words)
		}
		if err != nil {
			return Words{}, err
		}
	}
	return read, read.check()
}

// takeLong takes in the option in its long form that word holds, and returns those of words that are not its value.
func (read *Words) takeLong(word string, words []string) ([]string, error) {
	name, value, hasValue := strings.Cut(word, "=")
	at := slices.IndexFunc(takenOptions[read.Command], func(one takenOption) bool { return one.long == name })
	if at < 0 {
		return nil, refuseOption(read.Command, name)
	}
	taken := takenOptions[read.Command][at]
	if !taken.takesValue() {
		if hasValue {
			return nil, fmt.Errorf("the option %s takes no value", name)
		}
		return words, read.take(taken, "")
	}
	if !hasValue {
		if len(words) == 0 {
			return nil, fmt.Errorf("the option %s needs a value", name)
		}
		value, words = words[0], words[1:]
	}
	return words, read.take(taken, value)
}

// takeShort takes in the options that letters stand for, and returns those of words that are not the value of the last.
func (read *Words) takeShort(letters string, words []string) ([]string, error) {
	for i := range len(letters) {
		at := slices.IndexFunc(takenOptions[read.Command], func(one takenOption) bool { return one.short == letters[i] })
		if at < 0 {
			return nil, refuseOption(read.Command, "-"+letters[i:i+1])
		}
		taken := takenOptions[read.Command][at]
		if !taken.takesValue() {
			if err := read.take(taken, ""); err != nil {
				return nil, err
			}
			continue
		}
		value := letters[i+1:]
		if value == "" {
			if len(words) == 0 {
				return nil, fmt.Errorf("the option -%c needs a value", letters[i])
			}
			value, words = words[0], words[1:]
		}
		return words, read.take(taken, value)
	}
	return words, nil
}

// take takes in one option. The value is empty when it has none.
func (read *Words) take(taken takenOption, value string) error {
	switch taken.use {
	case passedOn:
		read.Options = append(read.Options, taken.long)
	case takesMode:
		option := taken.long + "=" + value
		if !taken.isPassedOnAs(option) {
			return fmt.Errorf("the option %s takes +x or -x", taken.long)
		}
		read.Options = append(read.Options, option)
	case takesMessage:
		read.Messages = append(read.Messages, value)
	case takesMessageFile, takesPathFile:
		if value == "" {
			return fmt.Errorf("the option %s needs the name of a file", taken.long)
		}
		if taken.use == takesMessageFile {
			read.MessageFile = value
		} else {
			read.PathFile = value
		}
	case endsPathsWithZero:
		read.HasZeroBytes = true
	}
	return nil
}

// check refuses options that git does not take together, and paths for a commit.
func (read *Words) check() error {
	switch {
	case read.Command == commitCommand && (len(read.Paths) > 0 || read.PathFile != ""):
		return errCommitPaths
	case len(read.Messages) > 0 && read.MessageFile != "":
		return errors.New("the options -m and -F cannot be used together")
	case len(read.Paths) > 0 && read.PathFile != "":
		return errors.New("the option --pathspec-from-file cannot be used together with paths")
	case read.HasZeroBytes && read.PathFile == "":
		return errors.New("the option --pathspec-file-nul needs --pathspec-from-file")
	}
	return nil
}

// takesValue reports whether a value stands after the option.
func (taken takenOption) takesValue() bool {
	return taken.use != passedOn && taken.use != endsPathsWithZero
}

// isPassedOnAs reports whether git can get the option written as text.
func (taken takenOption) isPassedOnAs(text string) bool {
	switch taken.use {
	case passedOn:
		return text == taken.long
	case takesMode:
		return text == taken.long+"=+x" || text == taken.long+"=-x"
	}
	return false
}

// refuseOption returns the error for an option that the door does not take.
func refuseOption(command, option string) error {
	if instead, isKnown := insteadOf[command][option]; isKnown {
		return fmt.Errorf("the git door does not take git %s %s: %s", command, option, instead)
	}
	var taken []string
	for _, one := range takenOptions[command] {
		if one.short != 0 {
			taken = append(taken, "-"+string(one.short))
		}
		taken = append(taken, one.long)
	}
	return fmt.Errorf("the git door does not take git %s %s: it takes %s", command, option, strings.Join(taken, ", "))
}

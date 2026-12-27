// guard.go sends an add or a commit in a locked repository to the git guard, with the text of the files that it names.

package shim

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/escape"
)

// exitRefused is the exit code of a command that is not sent to the guard. Git itself ends with it when it gives up.
const exitRefused = 128

// standardInput is the name of a file that means what this process reads.
const standardInput = "-"

// longestFile is the most bytes that are read of a file with a message or with paths, and is more than the guard takes.
const longestFile = 4 << 20

// pathVariables holds the variables that give paths on git's command line another meaning.
var pathVariables = []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"}

// nameVariables holds the variables that give a commit its name and time.
var nameVariables = []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE",
	"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_COMMITTER_DATE"}

// asksForHelp reports whether the command is there to show how it is used.
func (asked command) asksForHelp() bool {
	return len(asked.words) == 1 && slices.Contains([]string{"-h", "--help"}, asked.words[0])
}

// sendToGuard has the git guard do the command, writes what git wrote, and returns the exit code.
func (asked command) sendToGuard() int {
	request, err := asked.request()
	var answer door.Answer
	if err == nil {
		answer, err = door.Ask(request)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "tenter: error: %s\n", escape.Text(err.Error()))
		return exitRefused
	}
	// This fails only when nobody reads it.
	_, _ = os.Stdout.Write(answer.Output)
	_, _ = os.Stderr.Write(answer.Errors)
	return answer.Code
}

// request returns the command as a request to the guard. It moves this process to the folder that the command works in.
func (asked command) request() (door.Request, error) {
	if set := setAmong(pathVariables); len(set) > 0 {
		return door.Request{}, fmt.Errorf("the git door cannot follow %s: run the command without it, as with env -u %s",
			strings.Join(set, ", "), strings.Join(set, " -u "))
	}
	if err := asked.followOptions(); err != nil {
		return door.Request{}, err
	}
	read, err := door.ReadWords(asked.word, asked.words)
	if err != nil {
		return door.Request{}, err
	}
	// The variable PWD can name the folder by a link, or name another.
	folder, err := syscall.Getwd()
	if err != nil {
		return door.Request{}, err
	}
	request := door.Request{Folder: []byte(folder), Command: read.Command, Options: read.Options}
	if len(read.Messages) > 0 {
		request.Message = []byte(strings.Join(read.Messages, "\n\n"))
	} else if read.MessageFile != "" {
		if request.Message, err = readFile(read.MessageFile); err != nil {
			return door.Request{}, err
		}
	}
	paths := read.Paths
	if read.PathFile != "" {
		if paths, err = readPaths(read.PathFile, read.HasZeroBytes); err != nil {
			return door.Request{}, err
		}
	}
	for _, path := range paths {
		request.Paths = append(request.Paths, []byte(path))
	}
	if set := setAmong(nameVariables); len(set) > 0 && read.Command == "commit" {
		fmt.Fprintf(os.Stderr, "tenter: warning: the git door does not use %s: a commit has the name in the git settings outside the tent\n",
			strings.Join(set, ", "))
	}
	return request, nil
}

// followOptions does what git's own options before the command ask for, and refuses those that the door does not take.
func (asked command) followOptions() error {
	for options := asked.options; len(options) > 0; options = options[1:] {
		hasValue := len(options) > 1
		switch option := options[0]; {
		case option == "--no-pager" || option == "-P":
		case option == "-c" && hasValue && strings.EqualFold(options[1], "commit.gpgsign=false"):
			options = options[1:]
		case option == "-c" && hasValue:
			return fmt.Errorf("the git door does not take the setting %s: leave -c out", options[1])
		case option == "-C" && hasValue:
			options = options[1:]
			// Git stays where it is for an empty name.
			if options[0] == "" {
				continue
			}
			if err := os.Chdir(options[0]); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the git door does not take %s before %s: leave it out", option, asked.word)
		}
	}
	return nil
}

// setAmong returns those of the variables that are set.
func setAmong(variables []string) []string {
	var set []string
	for _, variable := range variables {
		if _, isSet := os.LookupEnv(variable); isSet {
			set = append(set, variable)
		}
	}
	return set
}

// readFile returns the content of the file called name, which is never nil without an error.
func readFile(name string) ([]byte, error) {
	from := os.Stdin
	if name != standardInput {
		file, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		from = file
	}
	content, err := io.ReadAll(io.LimitReader(from, longestFile+1))
	if err == nil && len(content) > longestFile {
		err = fmt.Errorf("%s holds more than %d bytes", name, longestFile)
	}
	return content, err
}

// readPaths returns the paths in the file called name, read as git reads them.
// Each ends with a zero byte when hasZeroBytes, and otherwise with a line break, and can then stand in quotes.
func readPaths(name string, hasZeroBytes bool) ([]string, error) {
	content, err := readFile(name)
	if err != nil {
		return nil, err
	}
	end := "\n"
	if hasZeroBytes {
		end = "\x00"
	}
	var paths []string
	for path := range strings.SplitAfterSeq(string(content), end) {
		if path == "" {
			continue
		}
		path = strings.TrimSuffix(path, end)
		if !hasZeroBytes {
			path = strings.TrimSuffix(path, "\r")
			if strings.HasPrefix(path, `"`) {
				if path, err = strconv.Unquote(path); err != nil {
					return nil, errors.New("a path in " + name + " has quotes that do not end")
				}
			}
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// request.go holds the form of a request to the guard and of its answer, and says which requests the guard takes.

package door

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// formVersion is the version of the form that requests and answers have.
const formVersion = 1

const (
	// longestRequest is the most bytes of a request.
	longestRequest = 4 << 20
	// longestPath is the most bytes of one path, and longestExcluding of all that exclude.
	// Linux bounds each argument of a program, and all of them together.
	longestPath      = 1 << 16
	longestExcluding = 1 << 19
)

// The commands that the guard runs. The command stage is another name for add.
const (
	addCommand    = "add"
	commitCommand = "commit"
)

// takenOptions holds the options that a request may have, by command. Git gets each as it stands here.
var takenOptions = map[string][]string{
	addCommand: {"--all", "--update", "--force", "--dry-run", "--verbose", "--intent-to-add", "--chmod=+x", "--chmod=-x"},
	commitCommand: {"--all", "--include", "--only", "--quiet", "--signoff", "--no-verify", "--no-gpg-sign", "--allow-empty",
		"--dry-run"},
}

// Request asks the guard for one command of git. Names are bytes, since they need not be valid text.
type Request struct {
	// Version is that of the form.
	Version int `json:"version"`
	// Folder is the full path of the working folder.
	Folder []byte `json:"folder"`
	// Command is add or commit.
	Command string `json:"command"`
	// Options holds the options without a text of their own, each in its long form.
	Options []string `json:"options"`
	// Message is the message of a commit, and nil when none is given.
	Message []byte `json:"message"`
	// Paths holds what the command is about, as git takes it on its command line, seen from Folder.
	Paths [][]byte `json:"paths"`
}

// Answer is what came of a request.
type Answer struct {
	Version int `json:"version"`
	// Output and Errors hold what the command wrote.
	Output []byte `json:"output"`
	Errors []byte `json:"errors"`
	// Code is the exit code of the command.
	Code int `json:"code"`
}

// errVersion means that the tent and the camp daemon were started by different versions of tenter.
var errVersion = errors.New("the git guard is of another version of tenter than this tent: " +
	"someone outside must run tenter up and start a new tent")

// readRequest reads the one request that comes from a tent.
func readRequest(from io.Reader) (Request, error) {
	content, err := io.ReadAll(io.LimitReader(from, longestRequest+1))
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		return Request{}, fmt.Errorf("the request had not come after %v", longestSending)
	case err != nil:
		return Request{}, errors.New("the request was cut off")
	case len(content) > longestRequest:
		return Request{}, fmt.Errorf("the request holds more than %d bytes", longestRequest)
	}
	// The rest of a request of another version can have any form.
	var version struct {
		Version int `json:"version"`
	}
	var request Request
	if err := json.Unmarshal(content, &version); err != nil {
		return Request{}, errors.New("the request is cut off or has no known form")
	}
	if version.Version != formVersion {
		return Request{}, errVersion
	}
	if err := json.Unmarshal(content, &request); err != nil {
		return Request{}, errors.New("the request has no known form")
	}
	return request, nil
}

// write sends the answer.
func (answer Answer) write(to io.Writer) error {
	return json.NewEncoder(to).Encode(answer)
}

// check refuses a request for a command, an option or a combination that the guard does not take.
func (request Request) check() error {
	taken, isKnown := takenOptions[request.Command]
	if !isKnown {
		return fmt.Errorf("the git guard takes no command %s", request.Command)
	}
	for _, option := range request.Options {
		if !slices.Contains(taken, option) {
			return fmt.Errorf("the git guard does not take git %s %s: it takes %s", request.Command, option, strings.Join(taken, ", "))
		}
	}
	excluding := 0
	for _, path := range request.Paths {
		if slices.Contains(path, 0) {
			return errors.New("a path holds a zero byte")
		}
		if len(path) > longestPath {
			return fmt.Errorf("a path holds more than %d bytes", longestPath)
		}
		if readPathspec(string(path)).excludes {
			excluding += len(path) + perArgument
		}
	}
	if excluding > longestExcluding {
		return fmt.Errorf("the paths that exclude take more than %d bytes: name the files to take instead", longestExcluding)
	}
	if request.Command == commitCommand && request.Message == nil && !request.has("--dry-run") {
		return errors.New("a commit through the git door needs its message on the command line: give it with -m")
	}
	return nil
}

// has reports whether the request has the option, given in its long form.
func (request Request) has(option string) bool {
	return slices.Contains(request.Options, option)
}

// takesNewFiles reports whether the command takes files that git does not know yet.
func (request Request) takesNewFiles() bool {
	return request.Command == addCommand && !request.has("--update")
}

// comparesWithHead reports whether the request is for a commit of its paths alone.
// Git then takes what differs from the last commit, also what is staged already.
func (request Request) comparesWithHead() bool {
	return request.Command == commitCommand && len(request.Paths) > 0 && !request.has("--include") && !request.has("--all")
}

// contradictsItself reports whether the request is for a commit with options that git refuses together.
// Paths beside --all count as such.
func (request Request) contradictsItself() bool {
	if request.Command != commitCommand {
		return false
	}
	given := 0
	for _, option := range []string{"--all", "--include", "--only"} {
		if request.has(option) {
			given++
		}
	}
	return given > 1 || request.has("--all") && len(request.Paths) > 0
}

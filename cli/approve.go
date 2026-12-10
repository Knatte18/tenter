// approve.go holds `tenter approve`: what it shows of a config directory and the confirmation it asks for.

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/tenter"
)

// approveVerb is the verb that approves a config directory.
const approveVerb = "approve"

// approvePrompt asks for the answer that approves what the terminal shows.
const approvePrompt = "Type yes to approve: "

// terminalPath names the controlling terminal of the process that opens it.
const terminalPath = "/dev/tty"

// runApprove shows the config directory of the working directory on the controlling terminal and asks for `yes`.
// On that answer alone it writes the directory's approval, with the report of what the machine enforces now.
// It reads the kernel's `dev.tty.legacy_tiocsti` setting from the file settingPath.
// It refuses when it runs confined or cannot tell, and without a controlling terminal.
// It also refuses a directory that cannot be read or whose grants file does not load.
// It answers the exit status tenter takes, and prints the line of a refusal at at.
func runApprove(settingPath string, steps confinement, at mountPoint) int {
	// A refusal can quote the directory's names and content, and its line goes to a terminal.
	refuse := func(err error) int {
		return fail(at, exitRefused, errors.New(escapeForTerminal(oneLine(err), false)))
	}
	confined, err := approval.Confined(at.path)
	if err != nil {
		return refuse(fmt.Errorf("tenter: cannot tell whether approve runs confined: %s; "+
			"run tenter approve from a terminal outside tenter, outside any other sandbox "+
			"and with room under RLIMIT_NPROC for one more process", strings.TrimPrefix(err.Error(), "tenter: ")))
	}
	if confined {
		return refuse(errors.New("tenter: approve runs inside a tenter confinement; " +
			"run tenter approve from a terminal outside tenter"))
	}
	terminal, err := os.OpenFile(terminalPath, os.O_RDWR, 0)
	if err != nil {
		return refuse(fmt.Errorf("tenter: approve needs a controlling terminal: %w; "+
			"run tenter approve from a terminal outside tenter", err))
	}
	defer terminal.Close()

	workDir, err := os.Getwd()
	if err != nil {
		return refuse(fmt.Errorf("tenter: find the working directory: %w", err))
	}
	config, err := configdir.Find(workDir, os.Getenv(configdir.Variable))
	if err != nil {
		return refuse(err)
	}
	if _, err := tenter.ParsePolicy(config.GrantsPath(), config.Grants()); err != nil {
		return refuse(err)
	}
	store, err := approvalStore()
	if err != nil {
		return refuse(err)
	}
	report := steps.report(at.path, settingPath)
	// head is empty where git cannot name it, and the approval then records no commit.
	head, headErr := headCommit(config.Path)
	if _, err := terminal.WriteString(describeForApproval(config, store, head, headErr, report)); err != nil {
		return refuse(fmt.Errorf("tenter: show config %s: %w", config.Path, err))
	}
	approved, err := confirmOnTerminal(terminal)
	if err != nil {
		return refuse(fmt.Errorf("tenter: ask to approve config %s: %w", config.Path, err))
	}
	if !approved {
		return refuse(fmt.Errorf("tenter: config %s was not approved; nothing was written; "+
			"run tenter approve again to approve it", config.Path))
	}
	err = approval.Write(store, approval.Entry{
		Dir: config.Path, Files: config.Files, Hash: approval.Hash(config.Files), Report: report, Commit: head,
		Time: time.Now(),
	})
	if err != nil {
		return refuse(fmt.Errorf("tenter: write the approval of config %s: %w", config.Path, err))
	}
	return 0
}

// describeForApproval answers what a person approving config reads, safe to write to a terminal.
// It holds the diff of the files against the approval that store holds.
// It also holds the commits since that approval up to head, and what report says the machine enforces.
// headErr is why head could not be read; an approval that recorded a commit then shows it in place of the commits.
func describeForApproval(
	config configdir.Directory, store, head string, headErr error, report approval.Report,
) string {
	var shown strings.Builder
	fmt.Fprintf(&shown, "config directory %s\n", escapeForTerminal(config.Path, false))

	// An approval that cannot be read counts as none, so that approving can replace it.
	stored, err := approval.Read(store, config.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(&shown, "the stored approval at %s cannot be read: %s; approving replaces it\n",
			escapeForTerminal(approval.EntryPath(store, config.Path), false), escapeForTerminal(oneLine(err), false))
	}
	diff := unifiedDiff(stored.Files, config.Files)
	if diff == "" {
		diff = "no file differs from the approved copy\n"
	}
	shown.WriteString(diff)

	if stored.Commit != "" && (headErr != nil || head != stored.Commit) {
		commits, err := "", headErr
		if err == nil {
			commits, err = commitList(config.Path, stored.Commit)
		}
		switch {
		case err != nil:
			fmt.Fprintf(&shown, "the commit list is left out: %s; "+
				"the approval covers the directory's files, not its history\n", escapeForTerminal(oneLine(err), false))
		case commits != "":
			shown.WriteString("commits since the approval that touch the directory:\n")
			shown.WriteString(escapeForTerminal(commits, true))
		}
	}

	shown.WriteString("what this machine enforces:\n")
	escapedStore := escapeForTerminal(store, false)
	for _, layer := range report.Layers {
		if layer.Enforced {
			fmt.Fprintf(&shown, "%s: enforced\n", layer.Name)
			continue
		}
		fmt.Fprintf(&shown, "%s: missing: %s", layer.Name, escapeForTerminal(layer.Reason, false))
		if layer.Name == approval.LayerLandlock || layer.Name == approval.LayerTerminal {
			fmt.Fprintf(&shown, "; a start without it lets the program rewrite %s; "+
				"once every process of such a start has ended, remove %s and approve each config directory again",
				escapedStore, escapedStore)
		}
		shown.WriteString("\n")
	}
	return shown.String()
}

// escapeForTerminal answers text with every byte a terminal could act on or hide shown as `\xNN`.
// Those are the bytes of a control character, of a Unicode format character and of invalid UTF-8.
// A backslash is doubled. Newline and tab stay only when keepLineBreaks is set.
func escapeForTerminal(text string, keepLineBreaks bool) string {
	var escaped strings.Builder
	for len(text) > 0 {
		character, size := utf8.DecodeRuneInString(text)
		invalid := character == utf8.RuneError && size == 1
		switch {
		case character == '\\':
			escaped.WriteString(`\\`)
		case keepLineBreaks && (character == '\n' || character == '\t'):
			escaped.WriteRune(character)
		case invalid || unicode.IsControl(character) || unicode.Is(unicode.Cf, character):
			for _, raw := range []byte(text[:size]) {
				fmt.Fprintf(&escaped, `\x%02x`, raw)
			}
		default:
			escaped.WriteString(text[:size])
		}
		text = text[size:]
	}
	return escaped.String()
}

// repositoryVariables are the environment variables that point git at a repository other than the one -C leads to.
var repositoryVariables = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE",
}

// environmentWithoutRepositoryVariables answers the process's environment without repositoryVariables.
func environmentWithoutRepositoryVariables() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(repositoryVariables, name)
	})
}

// gitCommand answers the command that runs git with args in dir, with no standard input.
// git reads the repository that holds dir, whatever repository the environment names.
// It turns off signature display, fsmonitor and lazy fetch, each a way a repository's config makes git run a command.
// git still reads that config.
func gitCommand(dir string, args ...string) *exec.Cmd {
	hardened := []string{
		"-C", dir, "--no-pager", "--no-lazy-fetch", "-c", "log.showSignature=false", "-c", "core.fsmonitor=false",
	}
	command := exec.Command("git", append(hardened, args...)...)
	command.Env = environmentWithoutRepositoryVariables()
	return command
}

// gitOutput runs command, a git command running verb, and answers its standard output.
// The error of a failed run carries what git wrote on standard error.
func gitOutput(verb string, command *exec.Cmd) (string, error) {
	output, err := command.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("git %s: %w: %s", verb, err, strings.TrimSpace(string(exit.Stderr)))
	}
	if err != nil {
		return "", fmt.Errorf("git %s: %w", verb, err)
	}
	return string(output), nil
}

// headCommit answers the commit `HEAD` names in the work tree holding dir.
// It fails where git does, as outside a work tree.
func headCommit(dir string) (string, error) {
	// Reading HEAD fetches nothing, and a git without --no-lazy-fetch would fail on that option.
	command := exec.Command("git", "-C", dir, "--no-pager", "-c", "core.fsmonitor=false", "rev-parse", "--verify", "HEAD")
	command.Env = environmentWithoutRepositoryVariables()
	output, err := gitOutput("rev-parse", command)
	return strings.TrimSpace(output), err
}

// commitList answers one line for each commit after since up to `HEAD` that touches dir.
func commitList(dir, since string) (string, error) {
	return gitOutput("log", gitCommand(dir,
		"log", "--oneline", "--no-show-signature", "--no-color", since+"..HEAD", "--", "."))
}

// confirmOnTerminal discards the input terminal has queued, writes approvePrompt to it and reads one line.
// It answers whether the line is `yes`.
func confirmOnTerminal(terminal *os.File) (bool, error) {
	// A line typed before the prompt answers nothing the person has read.
	if err := discardPendingInput(terminal); err != nil {
		return false, err
	}
	if _, err := terminal.WriteString(approvePrompt); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(terminal).ReadString('\n')
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return line == "yes\n", nil
}

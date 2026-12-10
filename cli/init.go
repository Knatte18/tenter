// init.go holds `tenter init`: the template it writes into the config directory, and the refusals that write nothing.

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/templates"
	"github.com/Knatte18/tenter/tenter"
)

// initVerb is the verb that writes a grants file from a template.
const initVerb = "init"

// defaultTemplate names the template init writes when --template names none.
const defaultTemplate = "minimal"

// runInit writes template's bytes, unchanged, as the grants file of the working directory's config directory.
// template is the name of a template the binary carries, or a path holding `/` to a file.
// It creates the config directory where it is missing.
// It refuses, writing nothing, an unknown template, a template that does not load as a grants file,
// and a config directory that already holds a grants file.
// It prints the file it wrote and the steps that follow to stdout, and the line of a refusal at at.
// It answers the exit status tenter takes.
func runInit(template string, at mountPoint, stdout io.Writer) int {
	workDir, err := os.Getwd()
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: find the working directory: %w", err))
	}
	dir, _, err := configdir.Locate(workDir, os.Getenv(configdir.Variable))
	if err != nil {
		return fail(at, exitRefused, err)
	}
	content, err := readTemplate(template)
	if err != nil {
		return fail(at, exitRefused, err)
	}
	if _, err := tenter.ParsePolicy(template, content); err != nil {
		return fail(at, exitRefused, fmt.Errorf("%w; nothing was written", err))
	}
	created := missingDirectories(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		removeEmptyDirectories(created)
		return fail(at, exitRefused, fmt.Errorf("tenter: create the config directory %s: %w", dir, err))
	}
	grantsPath := filepath.Join(dir, configdir.GrantsFileName)
	if err := writeNewFile(grantsPath, content); err != nil {
		removeEmptyDirectories(created)
		return fail(at, exitRefused, err)
	}
	fmt.Fprintf(stdout, "wrote %s\nnext: edit it, commit it, run %s approve from a terminal outside tenter, then %s run\n",
		grantsPath, at.name, at.name)
	return 0
}

// readTemplate answers the content of template: a file when it holds `/`, and otherwise a template the binary carries.
func readTemplate(template string) ([]byte, error) {
	if strings.Contains(template, "/") {
		content, err := os.ReadFile(template)
		if err != nil {
			return nil, fmt.Errorf("tenter: read the template file %s: %w", template, err)
		}
		return content, nil
	}
	content, found := templates.Lookup(template)
	if !found {
		return nil, fmt.Errorf("tenter: no template is named %q; name one of %s, or a file by a path holding /",
			template, strings.Join(templates.Names(), ", "))
	}
	return content, nil
}

// missingDirectories answers dir, an absolute path, and each directory above it that does not exist, innermost first.
func missingDirectories(dir string) []string {
	var missing []string
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			return missing
		}
		missing = append(missing, dir)
	}
}

// removeEmptyDirectories removes each of dirs, given innermost first, that exists and is empty.
// It is the cleanup of a refusal, so a directory it cannot remove stays and the refusal's own line stands.
func removeEmptyDirectories(dirs []string) {
	for _, dir := range dirs {
		syscall.Rmdir(dir)
	}
}

// writeNewFile writes content to a new file at path with mode 0644, and refuses a path that already exists.
// A failed write removes the file it created.
func writeNewFile(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("tenter: %s already exists; init writes a new grants file alone, "+
			"so edit that one, or name another config directory with %s", path, configdir.Variable)
	}
	if err != nil {
		return fmt.Errorf("tenter: create %s: %w", path, err)
	}
	_, err = file.Write(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return fmt.Errorf("tenter: write %s: %w", path, err)
	}
	return nil
}

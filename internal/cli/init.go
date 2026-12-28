// init.go holds tenter init, which makes the first policy of a project.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

const (
	tenterName = "_tenter"
	policyName = "policy.yaml"
)

// firstPolicy opens the project but for .env, and names no pack, since only the user knows which tools it needs.
const firstPolicy = `path:    ..
write:   [.]
exclude: [.env]
packs:   []      # none. You can add: claude, dotnet, git, go
`

// newInit returns the command tenter init.
func (p program) newInit() *cobra.Command {
	return &cobra.Command{
		Use:   "init [folder]",
		Short: "make a first policy in the folder",
		Long: `Makes a first policy in the folder.
The policy is the file _tenter/policy.yaml, which says what the tents of the project open.
Without a folder, it is made in the one you stand in.
A folder that already has a _tenter is left as it is.`,
		Example: `  tenter init
  tenter init ./shop`,
		Args: takeOnePath,
		RunE: func(_ *cobra.Command, arguments []string) error { return p.init(arguments) },
	}
}

// init makes a _tenter folder with a policy in the folder given.
func (p program) init(arguments []string) error {
	folder, err := pathArgument(arguments)
	if err != nil {
		return err
	}
	tenterFolder := filepath.Join(folder, tenterName)
	if err := os.Mkdir(tenterFolder, 0o755); errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s is already there, and tenter init changes nothing", tenterFolder)
	} else if err != nil {
		return err
	}
	file := filepath.Join(tenterFolder, policyName)
	if err := os.WriteFile(file, []byte(firstPolicy), 0o644); err != nil {
		return errors.Join(err, os.RemoveAll(tenterFolder))
	}
	p.tell("made %s: read it, and then run tenter up", file)
	return nil
}

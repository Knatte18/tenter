// settled.go reads the logins that the user has settled for a camp.
// They lie with the camp's record, where no agent can reach them, and are gone with the camp.

package camp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// settledFile holds the settled logins, in the form that whoever settled them gave them.
const settledFile = "logins"

// settledIn returns the settled logins of the camp whose folder is given, as they were recorded.
// It returns nothing when none are.
func settledIn(campFolder string) ([]byte, error) {
	content, err := os.ReadFile(filepath.Join(campFolder, settledFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return content, err
}

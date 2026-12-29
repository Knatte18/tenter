// settled.go keeps the logins that the user has settled for a camp.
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

// Settle records content as the settled logins of the camp, in the place of those before.
func (replacement *Replacement) Settle(content []byte) error {
	return replaceFile(filepath.Join(replacement.Folder, settledFile), content)
}

// Settled returns the settled logins of the camp of tenterFolder, as they were recorded.
// It returns nothing when none are, or when there is no such camp.
func (camps Camps) Settled(tenterFolder string) ([]byte, error) {
	return settledIn(camps.folderOf(tenterFolder))
}

// settledIn returns the settled logins of the camp whose folder is given, as they were recorded.
// It returns nothing when none are.
func settledIn(campFolder string) ([]byte, error) {
	content, err := os.ReadFile(filepath.Join(campFolder, settledFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return content, err
}

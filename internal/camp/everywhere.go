// everywhere.go finds the live tents of every camp of the user, whatever the form of their records.

package camp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// CampTent is a live tent with the camp it belongs to.
type CampTent struct {
	Tent
	// Camp may lack what its record does not tell.
	Camp Camp
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// List is the tent's finished list, in the form it has in a file.
	// It is nil when the tent HasOtherForm, or its record or its list cannot be read.
	List []byte
	// unreadFolder is the path of the tent's folder when its record cannot be read, and empty otherwise.
	unreadFolder string
}

// Describe returns the words that tell the user which live tent of which camp is meant.
func (tent CampTent) Describe() string {
	covering := tent.Camp.TenterFolder
	if covering == "" {
		covering = tent.CampFolder
	}
	named := tent.Tent.Describe()
	if tent.unreadFolder != "" {
		named = "a tent, whose record in " + tent.unreadFolder + " cannot be read"
	}
	return named + ", in the camp of " + covering
}

// AllLiveTents returns the live tents of every camp.
func (camps Camps) AllLiveTents() ([]CampTent, error) {
	lock, err := camps.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer lock.Release()

	folders, err := camps.campFolders()
	if err != nil {
		return nil, err
	}
	var live []CampTent
	for _, folder := range folders {
		// The camp is only named, and what could be read of its record is enough for that.
		covering, _ := readRecord(folder)
		recorded, err := recordedTents(folder)
		if err != nil {
			return nil, err
		}
		for _, one := range recorded {
			if !one.isLive {
				continue
			}
			tent := CampTent{Tent: one.tent, Camp: covering, CampFolder: folder}
			if one.readError != nil {
				tent.unreadFolder = one.folder
			} else if !tent.HasOtherForm {
				// A tent without its list counts as one that does not say where its agent can write.
				if list, err := os.ReadFile(filepath.Join(one.folder, listFile)); err == nil {
					tent.List = list
				}
			}
			live = append(live, tent)
		}
	}
	return live, nil
}

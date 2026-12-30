// sources.go reads the policy and the packs, and has the shipped packs that are missing copied first.
// Whoever reads or writes them holds the lock on .tenter, so that nobody sees a part of a pack.

package cli

import (
	"errors"
	"slices"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
)

// packsName is the folder in _tenter that holds the packs.
const packsName = "packs"

// packsWord is the argument that has the missing packs of a camp copied.
const packsWord = "copy-missing-packs"

// packsQuestion asks for a move that was cut off to be finished, and then for the missing packs to be copied.
type packsQuestion struct {
	TenterFolder form.Bytes `json:"tenter_folder"`
	// Packs holds each name once. Those that are not shipped, or are there, are passed over.
	Packs []form.Bytes `json:"packs"`
}

// copiedPack is a pack that was copied, and the full path of the copy's file.
type copiedPack struct {
	Name form.Bytes `json:"name"`
	File form.Bytes `json:"file"`
}

// packsAnswer says what was done.
type packsAnswer struct {
	Copied []copiedPack `json:"copied"`
	// Error says why the packs could not all be copied, and is nil when they were.
	Error *form.Bytes `json:"error"`
}

// openSources returns what was read for question, with the lock on .tenter,
// so that nobody changes the policy or the packs until the records are released.
// It first has a move that was cut off finished, and the missing shipped packs copied.
func (p program) openSources(question listQuestion) (camp.Records, readList, error) {
	tenterFolder := string(question.TenterFolder)
	// asked holds the packs that were asked to be copied, and isCompleted says whether anything was.
	var asked []form.Bytes
	isCompleted := false
	for {
		var missing []form.Bytes
		records, err := camp.ShareRecords(tenterFolder)
		if err == nil {
			answer, err := p.askForList(records.Lock, question)
			if err == nil && answer.Unready == nil {
				return records, *answer.Read, nil
			}
			records.Release()
			if err != nil {
				return camp.Records{}, readList{}, err
			}
			unready := answer.Unready
			isStillMissing := func(name form.Bytes) bool { return slices.Contains(asked, name) }
			if unready.IsCutOff && isCompleted || slices.ContainsFunc(unready.Missing, isStillMissing) {
				return camp.Records{}, readList{},
					errors.New("the packs were changed while tenter copied them, so run the command again")
			}
			missing = unready.Missing
		} else if !errors.Is(err, camp.ErrNoRecords) {
			return camp.Records{}, readList{}, err
		}
		if err := p.completePacks(missing, tenterFolder); err != nil {
			return camp.Records{}, readList{}, err
		}
		isCompleted = true
		asked = append(asked, missing...)
	}
}

// completePacks finishes a move that was cut off, and copies those of the shipped packs in names that are missing.
func (p program) completePacks(names []form.Bytes, tenterFolder string) error {
	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		return err
	}
	defer records.Release()
	// The list of names is never null in the question.
	wanted := append([]form.Bytes{}, names...)
	question := packsQuestion{TenterFolder: form.Bytes(tenterFolder), Packs: wanted}
	var done packsAnswer
	if err := p.askRust(packsWord, records.Lock, question, &done); err != nil {
		return err
	}
	for _, pack := range done.Copied {
		p.tell("copied the pack %s to %s", pack.Name, pack.File)
	}
	if done.Error != nil {
		return errors.New(string(*done.Error))
	}
	return nil
}

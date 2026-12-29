// sources.go has the copies of the shipped packs brought up to date, and those that are missing copied.
// Whoever reads or writes them holds the lock on .tenter, so that nobody sees a part of a pack.

package cli

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
)

// packsName is the folder in _tenter that holds the packs.
const packsName = "packs"

// packsWord is the argument that has the packs of a camp brought up to date.
const packsWord = "bring-packs-up-to-date"

// packsQuestion asks for a move that was cut off to be finished, and then for packs to be brought up to date.
type packsQuestion struct {
	TenterFolder form.Bytes `json:"tenter_folder"`
	// Packs holds each name once. Those that are not shipped are passed over.
	Packs []form.Bytes `json:"packs"`
	// OnlyMissing is true when a copy that is there stays as it is.
	OnlyMissing bool `json:"only_missing"`
}

// copiedPack is a pack that was copied, and the full path of the copy's file.
type copiedPack struct {
	Name form.Bytes `json:"name"`
	File form.Bytes `json:"file"`
}

// keptPack is a pack whose copy stays as it is.
type keptPack struct {
	Name form.Bytes `json:"name"`
	File form.Bytes `json:"file"`
	// Shipped is the full path of the file of the pack as this tenter ships it.
	Shipped form.Bytes `json:"shipped"`
}

// packsAnswer says what was done with each pack. A pack that was up to date is in none of the lists.
type packsAnswer struct {
	Copied   []copiedPack `json:"copied"`
	Replaced []form.Bytes `json:"replaced"`
	// Kept holds the packs whose copy is none that was ever shipped.
	Kept []keptPack `json:"kept"`
	// Error says why the packs could not all be brought up to date, and is nil when they were.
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
	question := packsQuestion{TenterFolder: form.Bytes(tenterFolder), Packs: wanted, OnlyMissing: true}
	return p.changePacks(question, records)
}

// updatePacks finishes a move that was cut off, and brings the shipped ones among names up to date.
// names holds each name once, and the records must be locked for one writer.
func (p program) updatePacks(names []form.Bytes, tenterFolder string, records camp.Records) error {
	return p.changePacks(packsQuestion{TenterFolder: form.Bytes(tenterFolder), Packs: names}, records)
}

// changePacks has the program in Rust do what question asks for, and tells the user what it did with the packs.
// The records must be locked for one writer.
func (p program) changePacks(question packsQuestion, records camp.Records) error {
	var done packsAnswer
	if err := p.askRust(packsWord, records.Lock, question, &done); err != nil {
		return err
	}
	for _, pack := range done.Copied {
		p.tell("copied the pack %s to %s", pack.Name, pack.File)
	}
	folder := filepath.Join(string(question.TenterFolder), packsName)
	for _, name := range done.Replaced {
		p.tell("replaced the pack %s in %s, which nobody had changed, with the one of this tenter", name, folder)
	}
	for _, pack := range done.Kept {
		p.warn("kept the pack %s, which differs from the one of this tenter: compare %s with %s",
			pack.Name, pack.File, pack.Shipped)
	}
	if done.Error != nil {
		return errors.New(string(*done.Error))
	}
	return nil
}

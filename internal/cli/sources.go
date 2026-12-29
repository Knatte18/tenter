// sources.go reads the policy and the packs in use, and has the copies of the shipped packs brought up to date.
// Whoever reads or writes them holds the lock on .tenter, so that nobody sees a part of a pack.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/policy"
)

// defaultPack is the pack that is always in, without being listed.
const defaultPack = "default"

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

// packsAnswer says what was done with each pack. A pack that was up to date is in none of the lists.
type packsAnswer struct {
	Copied   []form.Bytes `json:"copied"`
	Replaced []form.Bytes `json:"replaced"`
	// Kept holds the packs whose copy is none that was ever shipped.
	Kept []form.Bytes `json:"kept"`
	// Error says why the packs could not all be brought up to date, and is nil when they were.
	Error *form.Bytes `json:"error"`
}

// sources is the policy and the packs in use, as they were read.
type sources struct {
	policy policy.Policy
	packs  []compile.Pack
	// files holds the content of each file that was read, by its path in the _tenter folder.
	files map[string][]byte
	// missing holds the shipped packs that have no copy, and were read from tenter itself.
	missing []string
}

// readPolicy returns the policy in tenterFolder, without its packs.
func readPolicy(tenterFolder string) (*sources, error) {
	file := filepath.Join(tenterFolder, policyName)
	content, err := readOrdinaryFile(file)
	if err != nil {
		return nil, err
	}
	project, err := policy.ReadPolicy(file, content)
	if err != nil {
		return nil, err
	}
	return &sources{policy: project, files: map[string][]byte{policyName: content}}, nil
}

// readSources returns the policy in tenterFolder with its packs.
func readSources(tenterFolder string) (*sources, error) {
	used, err := readPolicy(tenterFolder)
	if err != nil {
		return nil, err
	}
	return used, used.readPacks(tenterFolder)
}

// readPacks adds the default pack and those that the policy names, each once.
// It changes nothing on the disk: a shipped pack that is not copied yet is read from tenter itself.
func (used *sources) readPacks(tenterFolder string) error {
	for _, name := range append([]policy.Name{{Text: defaultPack}}, used.policy.Packs...) {
		if slices.ContainsFunc(used.packs, func(pack compile.Pack) bool { return pack.Name == name.Text }) {
			continue
		}
		inFolder := filepath.Join(packsName, packs.FileName(name.Text))
		file := filepath.Join(tenterFolder, inFolder)
		content, err := readOrdinaryFile(file)
		// uncopied holds the files of a pack that is read from tenter itself.
		var uncopied fs.FS
		// A link that leads nowhere is there all the same, and no copy takes its place.
		if _, missing := os.Lstat(file); errors.Is(missing, fs.ErrNotExist) {
			if !packs.Shipped().Has(name.Text) {
				return name.Refuse("the pack " + name.Text + " is not shipped with tenter, and there is no " + file)
			}
			used.missing = append(used.missing, name.Text)
			content, err = packs.Shipped().File(name.Text)
			uncopied = packs.Shipped().Folder(name.Text)
		}
		if err != nil {
			return err
		}
		lines, err := policy.ReadPack(file, content)
		if err != nil {
			return err
		}
		used.files[inFolder] = content
		used.packs = append(used.packs, compile.Pack{Name: name.Text, Lines: lines, Uncopied: uncopied})
	}
	return nil
}

// openSources returns the policy and the packs in tenterFolder, which nobody changes until the records are released.
// It first finishes a move that was cut off, and copies the shipped packs that are missing.
func (p program) openSources(tenterFolder string) (camp.Records, *sources, error) {
	for {
		var missing []string
		records, err := camp.ShareRecords(tenterFolder)
		if err == nil {
			used, err := readWhole(records, tenterFolder)
			if err == nil && used != nil && len(used.missing) == 0 {
				return records, used, nil
			}
			records.Release()
			if err != nil {
				return camp.Records{}, nil, err
			}
			if used != nil {
				missing = used.missing
			}
		} else if !errors.Is(err, camp.ErrNoRecords) {
			return camp.Records{}, nil, err
		}
		if err := p.completePacks(missing, tenterFolder); err != nil {
			return camp.Records{}, nil, err
		}
	}
}

// readWhole returns the policy and the packs in tenterFolder, and nil when the move of a pack there was cut off.
func readWhole(records camp.Records, tenterFolder string) (*sources, error) {
	if hasMove, err := packs.HasMove(records.Folder); err != nil || hasMove {
		return nil, err
	}
	return readSources(tenterFolder)
}

// completePacks finishes a move that was cut off, and copies those of the shipped packs in names that are missing.
func (p program) completePacks(names []string, tenterFolder string) error {
	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		return err
	}
	defer records.Release()
	question := packsQuestion{TenterFolder: form.Bytes(tenterFolder), Packs: form.Texts(names), OnlyMissing: true}
	if err := p.changePacks(question, records); err != nil {
		return err
	}
	// The program passes over a pack that it does not ship, which would be asked for again and again.
	for _, name := range names {
		_, err := os.Lstat(filepath.Join(tenterFolder, packsName, packs.FileName(name)))
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s, which must be from the same version as tenter, does not have the pack %s",
				p.settings.TentMaker.Path, name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// updatePacks finishes a move that was cut off, and brings the default pack and the shipped ones among names up to date.
// The records must be locked for one writer.
func (p program) updatePacks(names []policy.Name, tenterFolder string, records camp.Records) error {
	used := []string{defaultPack}
	for _, name := range names {
		if !slices.Contains(used, name.Text) {
			used = append(used, name.Text)
		}
	}
	return p.changePacks(packsQuestion{TenterFolder: form.Bytes(tenterFolder), Packs: form.Texts(used)}, records)
}

// changePacks has the program in Rust do what question asks for, and tells the user what it did with the packs.
// The records must be locked for one writer.
func (p program) changePacks(question packsQuestion, records camp.Records) error {
	var done packsAnswer
	if err := p.askRust(packsWord, records.Lock, question, &done); err != nil {
		return err
	}
	folder := filepath.Join(string(question.TenterFolder), packsName)
	for _, name := range done.Copied {
		p.tell("copied the pack %s to %s", name, filepath.Join(folder, packs.FileName(string(name))))
	}
	for _, name := range done.Replaced {
		p.tell("replaced the pack %s in %s, which nobody had changed, with the one of this tenter", name, folder)
	}
	for _, name := range done.Kept {
		file := packs.FileName(string(name))
		p.warn("kept the pack %s, which differs from the one of this tenter: compare %s with %s", name,
			filepath.Join(folder, file), filepath.Join(packs.OwnCopies(records.Folder), file))
	}
	if done.Error != nil {
		return errors.New(string(*done.Error))
	}
	return nil
}

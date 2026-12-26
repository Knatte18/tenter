// sources.go reads the policy and the packs in use, and brings the copies of the shipped packs up to date.
// Whoever reads or writes them holds the lock on .tenter, so that nobody sees a part of a pack.

package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/policy"
)

// defaultPack is the pack that is always in, without being listed.
const defaultPack = "default"

// packsName is the folder in _tenter that holds the packs.
const packsName = "packs"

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
	folders := packFolders(records, tenterFolder)
	if err := packs.Shipped().FinishMove(folders); err != nil {
		return err
	}
	copied, err := packs.Shipped().CopyMissing(names, folders)
	p.noteCopied(copied, folders)
	return err
}

// updatePacks brings the default pack and the shipped ones among names up to date.
// The records must be locked for one writer, and no move may be cut off.
func (p program) updatePacks(names []policy.Name, folders packs.Folders) error {
	shipped := []string{defaultPack}
	for _, name := range names {
		if packs.Shipped().Has(name.Text) && !slices.Contains(shipped, name.Text) {
			shipped = append(shipped, name.Text)
		}
	}
	done, err := packs.Shipped().Update(shipped, folders)
	p.noteCopied(done.Copied, folders)
	for _, name := range done.Replaced {
		p.tell("replaced the pack %s in %s, which nobody had changed, with the one of this tenter", name, folders.Packs)
	}
	for _, name := range done.Kept {
		p.warn("kept the pack %s, which differs from the one of this tenter: compare %s with %s", name,
			filepath.Join(folders.Packs, packs.FileName(name)),
			filepath.Join(packs.OwnCopies(folders.Records), packs.FileName(name)))
	}
	return err
}

// noteCopied tells the user which packs were copied.
func (p program) noteCopied(names []string, folders packs.Folders) {
	for _, name := range names {
		p.tell("copied the pack %s to %s", name, filepath.Join(folders.Packs, packs.FileName(name)))
	}
}

// packFolders returns where the packs of tenterFolder lie.
func packFolders(records camp.Records, tenterFolder string) packs.Folders {
	return packs.Folders{Packs: filepath.Join(tenterFolder, packsName), Records: records.Folder}
}

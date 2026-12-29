// asklist.go asks the program in Rust for the finished list of a tent.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/place"
)

// listWord is the argument that asks for the finished list of a tent.
const listWord = "finished-list"

// packStateTexts says what tenter show prints about a pack in each state of its copy.
var packStateTexts = map[string]string{
	"as-shipped": "as tenter shipped it",
	// There is no copy, and the pack was read from the program itself.
	"not-copied": "not copied yet",
	"changed":    "not one that this tenter has shipped",
}

// listQuestion says which finished list is asked for.
type listQuestion struct {
	TenterFolder  form.Bytes `json:"tenter_folder"`
	ProjectFolder form.Bytes `json:"project_folder"`
	StartFolder   form.Bytes `json:"start_folder"`
	RuntimeFolder form.Bytes `json:"runtime_folder"`
	User          form.Bytes `json:"user"`
	// OnlyWrite holds the folders given with --write, and is nil when there are none.
	OnlyWrite []form.Bytes `json:"only_write"`
	// OwnPrograms holds the programs that tenter starts or is, as far as they were found.
	OwnPrograms []form.Bytes `json:"own_programs"`
	// FalseKey is what stands for every key, and nil when no tent is made.
	FalseKey *form.Bytes `json:"false_key"`
	// WithUncopied is true when a shipped pack without a copy is read from the program itself.
	WithUncopied bool `json:"with_uncopied"`
}

// listAnswer says what came of a question for the finished list. Exactly one field is there.
type listAnswer struct {
	// Refusal says why the policy or a pack cannot be read.
	Refusal *writtenRefusal `json:"refusal"`
	Unready *unreadyPacks   `json:"unready"`
	Read    *readList       `json:"read"`
}

// unreadyPacks says which copying is left to do before there is a list.
type unreadyPacks struct {
	// IsCutOff is true when the copying of a pack was cut off, and Missing then holds nothing.
	IsCutOff bool         `json:"is_cut_off"`
	Missing  []form.Bytes `json:"missing"`
}

// listedPack is a pack in use.
type listedPack struct {
	Name  form.Bytes `json:"name"`
	State string     `json:"state"`
}

// listedFile is a file that was read, by its path in the _tenter folder.
type listedFile struct {
	Path    form.Bytes `json:"path"`
	Content form.Bytes `json:"content"`
}

// readList is what was read of a policy and its packs, and what came of it.
// It holds either a finished list or, in Refused, why the lines give none.
type readList struct {
	Packs     []listedPack    `json:"packs"`
	ReadFiles []listedFile    `json:"files"`
	RawLogins json.RawMessage `json:"logins"`
	RawList   json.RawMessage `json:"list"`
	Refused   *writtenRefusal `json:"refused"`
	list      place.List
	logins    place.WrittenLogins
}

// files returns the content of each file that was read, by its path in the _tenter folder.
func (read readList) files() map[string][]byte {
	files := make(map[string][]byte, len(read.ReadFiles))
	for _, file := range read.ReadFiles {
		files[string(file.Path)] = []byte(file.Content)
	}
	return files
}

// listQuestion returns the question for the list of a tent of the camp found that starts in startFolder.
// The paths in started are empty for the programs that were not found.
// The question narrows nothing, has no false key and reads no pack without a copy.
func (p program) listQuestion(startFolder string, found camp.Camp, started startedPrograms) (listQuestion, error) {
	owner, err := userName(p.settings.UserNumber)
	if err != nil {
		return listQuestion{}, err
	}
	own, err := os.Executable()
	if err != nil {
		return listQuestion{}, err
	}
	ownPrograms := []string{own}
	for _, path := range []string{started.bwrap, started.git, started.maker, started.proxy} {
		if path != "" {
			ownPrograms = append(ownPrograms, path)
		}
	}
	return listQuestion{
		TenterFolder:  form.Bytes(found.TenterFolder),
		ProjectFolder: form.Bytes(found.Path),
		StartFolder:   form.Bytes(startFolder),
		RuntimeFolder: form.Bytes(p.settings.RuntimeFolder),
		User:          form.Bytes(owner),
		OwnPrograms:   form.Texts(ownPrograms),
	}, nil
}

// askForList returns the answer to question, which holds what was read or which packs must be copied first.
// A policy or pack that cannot be read is an error. lock is the lock on .tenter, and nil when there is no such folder.
func (p program) askForList(lock *camp.Lock, question listQuestion) (listAnswer, error) {
	var written json.RawMessage
	if err := p.askRust(listWord, lock, question, &written); err != nil {
		return listAnswer{}, err
	}
	answer, err := decodeListAnswer(written)
	if err != nil {
		return listAnswer{}, fmt.Errorf("%s, which must be from the same version as tenter, gave an answer that cannot be read: %w",
			p.settings.TentMaker.Path, err)
	}
	if answer.Refusal != nil {
		return listAnswer{}, answer.Refusal.asError()
	}
	return answer, nil
}

// decodeListAnswer returns the answer that content holds, with its list and logins decoded.
func decodeListAnswer(content []byte) (listAnswer, error) {
	var answer listAnswer
	if err := json.Unmarshal(content, &answer); err != nil {
		return listAnswer{}, err
	}
	if err := form.CheckFields(content, answer); err != nil {
		return listAnswer{}, err
	}
	count := 0
	for _, isThere := range []bool{answer.Refusal != nil, answer.Unready != nil, answer.Read != nil} {
		if isThere {
			count++
		}
	}
	if count != 1 {
		return listAnswer{}, errors.New("it does not hold exactly one of refusal, unready and read")
	}
	if read := answer.Read; read != nil {
		if err := read.decode(); err != nil {
			return listAnswer{}, err
		}
	}
	return answer, nil
}

// decode checks what was read, and decodes its list and logins.
func (read *readList) decode() error {
	for _, pack := range read.Packs {
		if _, isKnown := packStateTexts[pack.State]; !isKnown {
			return fmt.Errorf("a pack has the unknown state %q", pack.State)
		}
	}
	hasList := string(read.RawList) != "null"
	if hasList == (read.Refused != nil) {
		return errors.New("it does not hold exactly one of list and refused")
	}
	var err error
	if hasList {
		if read.list, err = place.Decode(read.RawList); err != nil {
			return err
		}
	}
	read.logins, err = place.DecodeListedLogins(read.RawLogins)
	return err
}

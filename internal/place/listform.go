// listform.go gives the finished list its form in a file, and reads it back.
// The form is described in docs/design/rust.md.

package place

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/Knatte18/tenter/internal/form"
)

// listVersion is the form of the list in a file. It changes whenever a field or its meaning does.
const listVersion = 8

// kindWords holds the word that stands for each kind in a file.
var kindWords = map[Kind]string{
	Read:         "read",
	Write:        "write",
	ClosedFolder: "closed-folder",
	ClosedFile:   "closed-file",
	Locked:       "locked",
	Link:         "link",
	PutIn:        "put-in",
	EmptyFolder:  "empty-folder",
	Sockets:      "sockets",
}

// MarshalText implements encoding.TextMarshaler.
func (kind Kind) MarshalText() ([]byte, error) {
	word, isKnown := kindWords[kind]
	if !isKnown {
		return nil, fmt.Errorf("a place has the unknown kind %d", int(kind))
	}
	return []byte(word), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (kind *Kind) UnmarshalText(text []byte) error {
	for known, word := range kindWords {
		if word == string(text) {
			*kind = known
			return nil
		}
	}
	return fmt.Errorf("a place has the unknown kind %q", text)
}

// listForm is a List as it is written. What a pointer leads to may be absent, and is then null.
type listForm struct {
	Version        int                `json:"version"`
	Places         []placeForm        `json:"places"`
	Skipped        []skippedForm      `json:"skipped"`
	FoldersToMake  []folderForm       `json:"folders_to_make"`
	Repositories   []repositoryForm   `json:"repositories"`
	Warnings       []form.Bytes       `json:"warnings"`
	Notes          []form.Bytes       `json:"notes"`
	Environment    []variableForm     `json:"environment"`
	SearchPath     []form.Bytes       `json:"search_path"`
	Programs       []programForm      `json:"programs"`
	StartFolder    form.Bytes         `json:"start_folder"`
	ProjectFolder  form.Bytes         `json:"project_folder"`
	ProtectedNames []form.Bytes       `json:"protected_names"`
	PolicyFolders  []form.Bytes       `json:"policy_folders"`
	Caches         []form.Bytes       `json:"caches"`
	OpenedInCaches []form.Bytes       `json:"opened_in_caches"`
	Network        []addressForm      `json:"network"`
	EveryAddress   bool               `json:"every_address"`
	Entries        []entryForm        `json:"entries"`
	Logins         []writtenLoginForm `json:"logins"`
	FalseKey       *form.Bytes        `json:"false_key"`
	Home           form.Bytes         `json:"home"`
	OutsidePath    form.Bytes         `json:"outside_path"`
	Widest         []placeForm        `json:"widest"`
}

// positionForm is a Position as it is written. A rule of tenter's own has none.
type positionForm struct {
	File form.Bytes `json:"file"`
	// Line is 0 when only the file is known.
	Line int `json:"line"`
}

// placeForm is a Place as it is written.
type placeForm struct {
	Path    form.Bytes    `json:"path"`
	Kind    Kind          `json:"kind"`
	Decider *positionForm `json:"decider"`
	Target  *form.Bytes   `json:"target"`
	Content *form.Bytes   `json:"content"`
}

// skippedForm is a Skipped as it is written.
type skippedForm struct {
	Position *positionForm `json:"position"`
	InPolicy bool          `json:"in_policy"`
	Key      form.Bytes    `json:"key"`
	Text     form.Bytes    `json:"text"`
	Reason   form.Bytes    `json:"reason"`
}

// folderForm is a Folder as it is written.
type folderForm struct {
	Path    form.Bytes    `json:"path"`
	Decider *positionForm `json:"decider"`
}

// repositoryForm is a Repository as it is written.
type repositoryForm struct {
	Folder          *form.Bytes `json:"folder"`
	GitFolder       form.Bytes  `json:"git_folder"`
	CommonFolder    form.Bytes  `json:"common_folder"`
	NarrowedByWrite bool        `json:"narrowed_by_write"`
}

// variableForm is a Variable as it is written.
type variableForm struct {
	Name  form.Bytes `json:"name"`
	Value form.Bytes `json:"value"`
}

// programForm is a Program as it is written.
type programForm struct {
	Name form.Bytes `json:"name"`
	Path form.Bytes `json:"path"`
}

// addressForm is an Address as it is written.
type addressForm struct {
	Host    form.Bytes    `json:"host"`
	Port    int           `json:"port"`
	Decider *positionForm `json:"decider"`
}

// entryForm is an Entry as it is written.
type entryForm struct {
	Host      form.Bytes    `json:"host"`
	Port      int           `json:"port"`
	Decider   *positionForm `json:"decider"`
	Variable  *form.Bytes   `json:"variable"`
	LocalPort *int          `json:"local_port"`
	Trust     *form.Bytes   `json:"trust"`
	Allow     []requestForm `json:"allow"`
	Login     *loginForm    `json:"login"`
}

// requestForm is a Request as it is written.
type requestForm struct {
	Method form.Bytes `json:"method"`
	Path   form.Bytes `json:"path"`
}

// loginForm is a Login as it is written.
type loginForm struct {
	File   form.Bytes        `json:"file"`
	Key    []form.Bytes      `json:"key"`
	Header form.Bytes        `json:"header"`
	Adds   []addedHeaderForm `json:"adds"`
	// Expires and Renew are null when the login has none.
	Expires          []form.Bytes   `json:"expires"`
	Renew            []form.Bytes   `json:"renew"`
	RenewEnvironment []variableForm `json:"renew_environment"`
}

// addedHeaderForm is an AddedHeader as it is written.
type addedHeaderForm struct {
	Name  form.Bytes   `json:"name"`
	Field []form.Bytes `json:"field"`
}

// Encode returns the list in its form in a file.
func (list List) Encode() ([]byte, error) {
	return json.Marshal(formOfList(list))
}

// DecodeAtEnd returns the list of a tent that is gone, which can be one that v1.1.0 or an older version made.
// content holds the list in its form in a file, or in the one that those versions wrote.
func DecodeAtEnd(content []byte) (List, error) {
	if !isJSON(content) {
		return decodeOldList(content)
	}
	return Decode(content)
}

// Decode returns the list that content holds in its form in a file.
func Decode(content []byte) (List, error) {
	var written listForm
	if err := readForm("the finished list", content, listVersion, &written); err != nil {
		return List{}, err
	}
	list := written.list()
	if err := form.Check(content, formOfList(list)); err != nil {
		return List{}, fmt.Errorf("the finished list cannot be read: %w", err)
	}
	return list, nil
}

// isJSON reports whether content can be one of the JSON forms, and not one that an older version of tenter wrote.
func isJSON(content []byte) bool {
	// The older forms begin with the length of their first part, which is another number than this sign.
	return bytes.HasPrefix(content, []byte("{"))
}

// readForm puts what content holds in written, which must be a pointer to a form.
// It refuses content of any version but the one given. what names the content in an error.
func readForm(what string, content []byte, version int, written any) error {
	var read struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(content, &read); err != nil {
		return fmt.Errorf("%s cannot be read: %w", what, err)
	}
	if read.Version != version {
		return otherVersionError(what, read.Version, version)
	}
	if err := json.Unmarshal(content, written); err != nil {
		return fmt.Errorf("%s cannot be read: %w", what, err)
	}
	return nil
}

// otherVersionError returns the error for content that has another version than the one wanted.
func otherVersionError(what string, version, wanted int) error {
	return fmt.Errorf("%s was written by another version of tenter, in form %d and not %d", what, version, wanted)
}

// formOfList returns a list as it is written.
func formOfList(list List) listForm {
	return listForm{
		Version: listVersion,
		Places:  form.Each(list.Places, formOfPlace),
		Skipped: form.Each(list.Skipped, func(one Skipped) skippedForm {
			return skippedForm{formOfPosition(one.Position), one.InPolicy, form.Bytes(one.Key), form.Bytes(one.Text), form.Bytes(one.Reason)}
		}),
		FoldersToMake: form.Each(list.FoldersToMake, func(one Folder) folderForm {
			return folderForm{form.Bytes(one.Path), formOfPosition(one.Decider)}
		}),
		Repositories: form.Each(list.Repositories, func(one Repository) repositoryForm {
			return repositoryForm{form.OrNull(form.Bytes(one.Folder)), form.Bytes(one.GitFolder), form.Bytes(one.CommonFolder), one.NarrowedByWrite}
		}),
		Warnings:    form.Texts(list.Warnings),
		Notes:       form.Texts(list.Notes),
		Environment: form.Each(list.Environment, formOfVariable),
		SearchPath:  form.Texts(list.SearchPath),
		Programs: form.Each(list.Programs, func(one Program) programForm {
			return programForm{form.Bytes(one.Name), form.Bytes(one.Path)}
		}),
		StartFolder:    form.Bytes(list.StartFolder),
		ProjectFolder:  form.Bytes(list.ProjectFolder),
		ProtectedNames: form.Texts(list.ProtectedNames),
		PolicyFolders:  form.Texts(list.PolicyFolders),
		Caches:         form.Texts(list.Caches),
		OpenedInCaches: form.Texts(list.OpenedInCaches),
		Network:        form.Each(list.Network, formOfAddress),
		EveryAddress:   list.EveryAddress,
		Entries:        form.Each(list.Entries, formOfEntry),
		Logins:         form.Each(list.Logins, formOfWrittenLogin),
		FalseKey:       form.OrNull(form.Bytes(list.FalseKey)),
		Home:           form.Bytes(list.Home),
		OutsidePath:    form.Bytes(list.OutsidePath),
		Widest:         form.Each(list.Widest, formOfPlace),
	}
}

// formOfAddress returns an address as it is written.
func formOfAddress(one Address) addressForm {
	return addressForm{form.Bytes(one.Host), one.Port, formOfPosition(one.Decider)}
}

// formOfPosition returns a position as it is written.
func formOfPosition(one Position) *positionForm {
	return form.OrNull(positionForm{form.Bytes(one.File), one.Line})
}

// formOfPlace returns a place as it is written.
func formOfPlace(one Place) placeForm {
	written := placeForm{Path: form.Bytes(one.Path), Kind: one.Kind, Decider: formOfPosition(one.Decider),
		Target: form.OrNull(form.Bytes(one.Target)), Content: form.OrNull(form.Bytes(one.Content))}
	if one.Kind == PutIn && written.Content == nil {
		// A file put in may be empty.
		written.Content = new(form.Bytes)
	}
	return written
}

// formOfVariable returns a variable as it is written.
func formOfVariable(one Variable) variableForm {
	return variableForm{form.Bytes(one.Name), form.Bytes(one.Value)}
}

// formOfEntry returns an entry as it is written.
func formOfEntry(one Entry) entryForm {
	written := entryForm{
		Host:      form.Bytes(one.Host),
		Port:      one.Port,
		Decider:   formOfPosition(one.Decider),
		Variable:  form.OrNull(form.Bytes(one.Variable)),
		LocalPort: form.OrNull(one.LocalPort),
		Trust:     form.OrNull(form.Bytes(one.Trust)),
		Allow: form.Each(one.Allow, func(one Request) requestForm {
			return requestForm{form.Bytes(one.Method), form.Bytes(one.Path)}
		}),
	}
	if login := one.Login; login != nil {
		written.Login = &loginForm{
			File:   form.Bytes(login.File),
			Key:    form.Texts(login.Key),
			Header: form.Bytes(login.Header),
			Adds: form.Each(login.Adds, func(one AddedHeader) addedHeaderForm {
				return addedHeaderForm{form.Bytes(one.Name), form.Texts(one.Field)}
			}),
			RenewEnvironment: form.Each(login.RenewEnvironment, formOfVariable),
		}
		if len(login.Expires) > 0 {
			written.Login.Expires = form.Texts(login.Expires)
		}
		if len(login.Renew) > 0 {
			written.Login.Renew = form.Texts(login.Renew)
		}
	}
	return written
}

// list returns the list that the form stands for.
func (written listForm) list() List {
	return List{
		Places: eachRead(written.Places, placeForm.place),
		Skipped: eachRead(written.Skipped, func(one skippedForm) Skipped {
			return Skipped{one.Position.position(), one.InPolicy, string(one.Key), string(one.Text), string(one.Reason)}
		}),
		FoldersToMake: eachRead(written.FoldersToMake, func(one folderForm) Folder {
			return Folder{string(one.Path), one.Decider.position()}
		}),
		Repositories: eachRead(written.Repositories, func(one repositoryForm) Repository {
			return Repository{string(form.OrZero(one.Folder)), string(one.GitFolder), string(one.CommonFolder), one.NarrowedByWrite}
		}),
		Warnings:    textsRead(written.Warnings),
		Notes:       textsRead(written.Notes),
		Environment: eachRead(written.Environment, variableForm.variable),
		SearchPath:  textsRead(written.SearchPath),
		Programs: eachRead(written.Programs, func(one programForm) Program {
			return Program{string(one.Name), string(one.Path)}
		}),
		StartFolder:    string(written.StartFolder),
		ProjectFolder:  string(written.ProjectFolder),
		ProtectedNames: textsRead(written.ProtectedNames),
		PolicyFolders:  textsRead(written.PolicyFolders),
		Caches:         textsRead(written.Caches),
		OpenedInCaches: textsRead(written.OpenedInCaches),
		Network:        eachRead(written.Network, addressForm.address),
		EveryAddress:   written.EveryAddress,
		Entries:        eachRead(written.Entries, entryForm.entry),
		Logins:         eachRead(written.Logins, writtenLoginForm.login),
		FalseKey:       string(form.OrZero(written.FalseKey)),
		Home:           string(written.Home),
		OutsidePath:    string(written.OutsidePath),
		Widest:         eachRead(written.Widest, placeForm.place),
	}
}

// address returns the address that the form stands for.
func (written addressForm) address() Address {
	return Address{string(written.Host), written.Port, written.Decider.position()}
}

// position returns the position that the form stands for.
func (written *positionForm) position() Position {
	one := form.OrZero(written)
	return Position{string(one.File), one.Line}
}

// place returns the place that the form stands for.
func (written placeForm) place() Place {
	one := Place{Path: string(written.Path), Kind: written.Kind, Decider: written.Decider.position(),
		Target: string(form.OrZero(written.Target))}
	if content := form.OrZero(written.Content); content != "" {
		one.Content = []byte(content)
	}
	return one
}

// variable returns the variable that the form stands for.
func (written variableForm) variable() Variable {
	return Variable{string(written.Name), string(written.Value)}
}

// entry returns the entry that the form stands for.
func (written entryForm) entry() Entry {
	one := Entry{
		Host:      string(written.Host),
		Port:      written.Port,
		Decider:   written.Decider.position(),
		Variable:  string(form.OrZero(written.Variable)),
		LocalPort: form.OrZero(written.LocalPort),
		Trust:     string(form.OrZero(written.Trust)),
		Allow: eachRead(written.Allow, func(one requestForm) Request {
			return Request{string(one.Method), string(one.Path)}
		}),
	}
	if login := written.Login; login != nil {
		one.Login = &Login{
			File:   string(login.File),
			Key:    textsRead(login.Key),
			Header: string(login.Header),
			Adds: eachRead(login.Adds, func(one addedHeaderForm) AddedHeader {
				return AddedHeader{string(one.Name), textsRead(one.Field)}
			}),
			Expires:          textsRead(login.Expires),
			Renew:            textsRead(login.Renew),
			RenewEnvironment: eachRead(login.RenewEnvironment, variableForm.variable),
		}
	}
	return one
}

// eachRead returns what convert gives for each of written, and nil when there are none.
func eachRead[From, To any](written []From, convert func(From) To) []To {
	var read []To
	for _, one := range written {
		read = append(read, convert(one))
	}
	return read
}

// textsRead returns the texts that written stands for, and nil when there are none.
func textsRead(written []form.Bytes) []string {
	return eachRead(written, func(text form.Bytes) string { return string(text) })
}

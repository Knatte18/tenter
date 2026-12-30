// networkform.go gives a List its form in JSON, and reads it back.
// The form is described in docs/design/rust.md.

package place

import (
	"encoding/json"
	"fmt"

	"github.com/Knatte18/tenter/internal/form"
)

// networkForm is a List as it is written. What a pointer leads to may be absent, and is then null.
type networkForm struct {
	StartFolder   form.Bytes    `json:"start_folder"`
	ProjectFolder form.Bytes    `json:"project_folder"`
	Network       []addressForm `json:"network"`
	EveryAddress  bool          `json:"every_address"`
	Entries       []entryForm   `json:"entries"`
	FalseKey      *form.Bytes   `json:"false_key"`
}

// positionForm is a Position as it is written. A rule of tenter's own has none.
type positionForm struct {
	File form.Bytes `json:"file"`
	Line int        `json:"line"`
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
	Expires []form.Bytes `json:"expires"`
	Renew   []form.Bytes `json:"renew"`
	// RenewEnvironment is always empty here, since its variables can hold secrets.
	RenewEnvironment []json.RawMessage `json:"renew_environment"`
}

// addedHeaderForm is an AddedHeader as it is written.
type addedHeaderForm struct {
	Name  form.Bytes   `json:"name"`
	Field []form.Bytes `json:"field"`
}

// DecodeNetwork returns the list that content holds in its form, and refuses content in any other form.
func DecodeNetwork(content []byte) (List, error) {
	var written networkForm
	err := json.Unmarshal(content, &written)
	list := List{
		StartFolder:   string(written.StartFolder),
		ProjectFolder: string(written.ProjectFolder),
		Network:       eachRead(written.Network, addressForm.address),
		EveryAddress:  written.EveryAddress,
		Entries:       eachRead(written.Entries, entryForm.entry),
		FalseKey:      string(form.OrZero(written.FalseKey)),
	}
	if err == nil {
		err = form.CheckFields(content, list)
	}
	if err != nil {
		return List{}, fmt.Errorf("what the finished list says about the network cannot be read: %w", err)
	}
	return list, nil
}

// MarshalJSON implements json.Marshaler.
func (list List) MarshalJSON() ([]byte, error) {
	return json.Marshal(networkForm{
		StartFolder:   form.Bytes(list.StartFolder),
		ProjectFolder: form.Bytes(list.ProjectFolder),
		Network: form.Each(list.Network, func(one Address) addressForm {
			return addressForm{form.Bytes(one.Host), one.Port, formOfPosition(one.Decider)}
		}),
		EveryAddress: list.EveryAddress,
		Entries:      form.Each(list.Entries, formOfEntry),
		FalseKey:     form.OrNull(form.Bytes(list.FalseKey)),
	})
}

// formOfPosition returns a position as it is written.
func formOfPosition(one Position) *positionForm {
	return form.OrNull(positionForm{form.Bytes(one.File), one.Line})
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
			RenewEnvironment: []json.RawMessage{},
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

// position returns the position that the form stands for.
func (written *positionForm) position() Position {
	one := form.OrZero(written)
	return Position{string(one.File), one.Line}
}

// address returns the address that the form stands for.
func (written addressForm) address() Address {
	return Address{string(written.Host), written.Port, written.Decider.position()}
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
			Expires: textsRead(login.Expires),
			Renew:   textsRead(login.Renew),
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

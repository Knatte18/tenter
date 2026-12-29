// logins.go holds the entries with a login as the policy and the packs write them, which is what the user settles.

package place

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Knatte18/tenter/internal/form"
)

// loginsVersion is the form of WrittenLogins in a file.
const loginsVersion = 2

// WrittenLogin is an entry with a login as one file writes it, with the variables of that file.
type WrittenLogin struct {
	// File is the full path of the policy or the pack.
	File string
	// Address is the host with its port.
	Address string
	// Rules holds everything else that the entry says, one text for each part of it.
	Rules []string
	// Environment holds the lines that the file has under env.
	Environment []string
}

// equals reports whether two entries say the same in the same file, with the same variables beside them.
func (login WrittenLogin) equals(other WrittenLogin) bool {
	return login.File == other.File && login.Address == other.Address &&
		slices.Equal(login.Rules, other.Rules) && slices.Equal(login.Environment, other.Environment)
}

// WrittenLogins holds entries with a login, each as one file writes it.
type WrittenLogins []WrittenLogin

// NotIn returns those that have no equal in others.
func (logins WrittenLogins) NotIn(others WrittenLogins) WrittenLogins {
	var left WrittenLogins
	for _, login := range logins {
		if !slices.ContainsFunc(others, login.equals) {
			left = append(left, login)
		}
	}
	return left
}

// loginsForm is WrittenLogins as they are written in a file.
type loginsForm struct {
	Version int                `json:"version"`
	Logins  []writtenLoginForm `json:"logins"`
}

// writtenLoginForm is a WrittenLogin as it is written in a file.
type writtenLoginForm struct {
	File        form.Bytes   `json:"file"`
	Address     form.Bytes   `json:"address"`
	Rules       []form.Bytes `json:"rules"`
	Environment []form.Bytes `json:"environment"`
}

// Encode returns the logins in their form in a file.
func (logins WrittenLogins) Encode() ([]byte, error) {
	return json.Marshal(formOfLogins(logins))
}

// DecodeLogins returns the logins that content holds in their form in a file, or in the one that v1.1.0 wrote.
// It returns none when content is empty.
func DecodeLogins(content []byte) (WrittenLogins, error) {
	if len(content) == 0 {
		return nil, nil
	}
	if !isJSON(content) {
		return decodeOldLogins(content)
	}
	var written loginsForm
	if err := readForm("the settled logins", content, loginsVersion, &written); err != nil {
		return nil, err
	}
	logins := eachRead(written.Logins, writtenLoginForm.login)
	if err := form.Check(content, formOfLogins(logins)); err != nil {
		return nil, fmt.Errorf("the settled logins cannot be read: %w", err)
	}
	return logins, nil
}

// DecodeListedLogins returns the logins that content holds in the form the finished list has them in.
func DecodeListedLogins(content []byte) (WrittenLogins, error) {
	var written []writtenLoginForm
	if err := json.Unmarshal(content, &written); err != nil {
		return nil, fmt.Errorf("the logins cannot be read: %w", err)
	}
	logins := WrittenLogins(eachRead(written, writtenLoginForm.login))
	if err := form.CheckFields(content, form.Each(logins, formOfWrittenLogin)); err != nil {
		return nil, fmt.Errorf("the logins cannot be read: %w", err)
	}
	return logins, nil
}

// formOfLogins returns logins as they are written in a file.
func formOfLogins(logins WrittenLogins) loginsForm {
	return loginsForm{Version: loginsVersion, Logins: form.Each(logins, formOfWrittenLogin)}
}

// formOfWrittenLogin returns an entry with a login as it is written in a file.
func formOfWrittenLogin(one WrittenLogin) writtenLoginForm {
	return writtenLoginForm{form.Bytes(one.File), form.Bytes(one.Address), form.Texts(one.Rules), form.Texts(one.Environment)}
}

// login returns the entry with a login that the form stands for.
func (written writtenLoginForm) login() WrittenLogin {
	return WrittenLogin{string(written.File), string(written.Address), textsRead(written.Rules), textsRead(written.Environment)}
}

// logins.go holds the entries with a login as the policy and the packs write them, which is what the user settles.

package place

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"slices"
)

// loginsVersion is the form of WrittenLogins in a file.
const loginsVersion = 1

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

// loginsForm is the form of WrittenLogins in a file.
type loginsForm struct {
	Version int
	Logins  WrittenLogins
}

// Encode returns the logins in their form in a file.
func (logins WrittenLogins) Encode() ([]byte, error) {
	var content bytes.Buffer
	err := gob.NewEncoder(&content).Encode(loginsForm{Version: loginsVersion, Logins: logins})
	return content.Bytes(), err
}

// DecodeLogins returns the logins that content holds in their form in a file, and none when content is empty.
func DecodeLogins(content []byte) (WrittenLogins, error) {
	if len(content) == 0 {
		return nil, nil
	}
	var read loginsForm
	if err := gob.NewDecoder(bytes.NewReader(content)).Decode(&read); err != nil {
		return nil, fmt.Errorf("the settled logins cannot be read: %w", err)
	}
	if read.Version != loginsVersion {
		return nil, fmt.Errorf("the settled logins were written by another version of tenter, in form %d and not %d",
			read.Version, loginsVersion)
	}
	return read.Logins, nil
}

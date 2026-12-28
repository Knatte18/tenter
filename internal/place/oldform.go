// oldform.go reads the finished list and the settled logins as v1.1.0 and older versions wrote them, with encoding/gob.
// The names of the fields of List, and of all that it holds, are part of that form.

package place

import (
	"bytes"
	"encoding/gob"
	"fmt"
)

// The versions of the list that are in gob.
const (
	// newestOldList is the one that v1.1.0 wrote.
	newestOldList = 6
	// oldestOldList had no Entries, and form 2 had no Trust, no Expires and no Logins.
	// Form 3 had no Renew, no Home, no OutsidePath and no Widest, and form 4 had no NarrowedByWrite.
	// Form 5 had no Sockets.
	oldestOldList = 1
)

// oldLoginsVersion is the only version of the settled logins that is in gob.
const oldLoginsVersion = 1

// decodeOldList returns the list that content holds in gob.
func decodeOldList(content []byte) (List, error) {
	var read struct {
		Version int
		List    List
	}
	if err := gob.NewDecoder(bytes.NewReader(content)).Decode(&read); err != nil {
		return List{}, fmt.Errorf("the finished list cannot be read: %w", err)
	}
	if read.Version < oldestOldList || read.Version > newestOldList {
		return List{}, otherVersionError("the finished list", read.Version, listVersion)
	}
	return read.List, nil
}

// decodeOldLogins returns the logins that content holds in gob.
func decodeOldLogins(content []byte) (WrittenLogins, error) {
	var read struct {
		Version int
		Logins  WrittenLogins
	}
	if err := gob.NewDecoder(bytes.NewReader(content)).Decode(&read); err != nil {
		return nil, fmt.Errorf("the settled logins cannot be read: %w", err)
	}
	if read.Version != oldLoginsVersion {
		return nil, otherVersionError("the settled logins", read.Version, loginsVersion)
	}
	return read.Logins, nil
}

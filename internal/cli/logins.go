// logins.go holds a tent back when a login in its list is not settled.
// It also does so when the agent of a live tent could replace the program that renews one.

package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
)

// checkSettled refuses logins that content, the settled ones in their form in a file, does not hold as they are.
func checkSettled(logins place.WrittenLogins, content []byte) error {
	if len(logins) == 0 {
		return nil
	}
	const advice = "run tenter up to look at it and settle it"
	settled, err := place.DecodeLogins(content)
	if err != nil {
		return fmt.Errorf("%w: %s", err, advice)
	}
	if changed := logins.NotIn(settled); len(changed) > 0 {
		return fmt.Errorf("%s: the login for %s, or a line under env in that file, is not as it was settled: %s",
			changed[0].File, changed[0].Address, advice)
	}
	return nil
}

// checkRenewals refuses a list with a renew command when the agent of a live tent could replace the program of it.
func (p program) checkRenewals(list place.List) error {
	isRenewed := func(entry place.Entry) bool { return entry.Login != nil && entry.Login.Renew != nil }
	if !slices.ContainsFunc(list.Entries, isRenewed) {
		return nil
	}
	tents, err := p.camps.AllLiveTents()
	if err != nil {
		return err
	}
	writers := login.WritersOf(tents)
	for _, entry := range list.Entries {
		if !isRenewed(entry) {
			continue
		}
		var open *login.OpenProgramError
		// The list already warns about a program that cannot be started for another reason.
		if err := login.CheckProgram(entry.Login.Renew, list.OutsidePath, writers); errors.As(err, &open) {
			return refuseAt(entry.Decider, open.Error())
		}
	}
	return nil
}

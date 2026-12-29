// logins.go settles the logins that the policy and the packs hand out:
// tenter up shows what is new or changed and asks, and tenter run uses no other.

package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
)

// settledLogins returns the settled logins of the camp of tenterFolder.
// Those that cannot be read count as none, so that the user is asked about all of them again.
func (p program) settledLogins(tenterFolder string) (place.WrittenLogins, error) {
	content, err := p.camps.Settled(tenterFolder)
	if err != nil {
		return nil, err
	}
	settled, err := place.DecodeLogins(content)
	if err != nil {
		p.warn("%v, so each login counts as new", err)
	}
	return settled, nil
}

// noteLogins shows the logins in changed, which settled does not hold as they are.
func (p program) noteLogins(changed, settled place.WrittenLogins) {
	for _, login := range changed {
		lines, state := settledLines(login), "new"
		var gone []string
		at := slices.IndexFunc(settled, func(before place.WrittenLogin) bool {
			return before.File == login.File && before.Address == login.Address
		})
		if at >= 0 {
			state = "changed"
			gone = slices.DeleteFunc(settledLines(settled[at]), func(line string) bool { return slices.Contains(lines, line) })
		}
		p.tell("the login for %s in %s is %s:", login.Address, login.File, state)
		for _, line := range lines {
			p.tell("  %s", line)
		}
		for _, line := range gone {
			p.tell("  no longer %s", line)
		}
	}
}

// settledLines returns all that is settled about a login, as lines to show.
func settledLines(login place.WrittenLogin) []string {
	lines := slices.Clone(login.Rules)
	for _, variable := range login.Environment {
		lines = append(lines, "env: "+variable)
	}
	return lines
}

// askToSettle asks whether the logins that were shown are to be used. Every answer but a yes is an error.
func (p program) askToSettle() error {
	if !p.canAsk() {
		return fmt.Errorf("the logins above are not settled, and there is no terminal to ask in: "+
			"run tenter up %s to settle them", sureOption)
	}
	isYes, err := p.ask("let the tents use these logins?")
	if err == nil && !isYes {
		err = errors.New("nothing was settled or started, since the answer was not y")
	}
	return err
}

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

// noteOldTents names each live tent of the camp of tenterFolder that has a login which logins does not hold as it is.
// It also names each live tent of any camp whose record keeps every login from being renewed.
func (p program) noteOldTents(tenterFolder string, logins place.WrittenLogins) error {
	tents, err := p.camps.AllLiveTents()
	if err != nil {
		return err
	}
	writers, unknown := login.WritersOf(tents)
	for _, writer := range writers {
		if writer.Tent.Camp.TenterFolder != tenterFolder {
			continue
		}
		if old := writer.List.Logins.NotIn(logins); len(old) > 0 {
			p.warn("%s, still has the old login for %s until you start it again, "+
				"and that login is not renewed until a tent with the new one runs", writer.Tent.Tent.Describe(), old[0].Address)
		}
	}
	for _, tent := range tents {
		if tent.HasOldForm {
			p.warn("%s, was made by an older version of tenter, so no login is renewed while it lives: start it again",
				tent.Describe())
		}
	}
	for _, tent := range unknown {
		if !tent.HasOldForm {
			p.warn("%s, does not say where its agent can write, so no login is renewed while it lives: start it again",
				tent.Describe())
		}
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
	writers, _ := login.WritersOf(tents)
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

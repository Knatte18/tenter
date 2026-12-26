// logins.go settles the logins that the policy and the packs hand out:
// tenter up shows what is new or changed and asks, and tenter run uses no other.

package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/tenter/internal/camp"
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
		p.note("%v, so each login counts as new", err)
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
		p.note("the login for %s in %s is %s:", login.Address, login.File, state)
		for _, line := range lines {
			p.note("  %s", line)
		}
		for _, line := range gone {
			p.note("  no longer %s", line)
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

// noteOldLogins names each live tent that has a login which settled does not hold as it is,
// and each whose logins cannot be compared with those.
func (p program) noteOldLogins(tents []camp.ServedTent, settled place.WrittenLogins) {
	for _, tent := range tents {
		list, err := place.Decode(tent.List)
		if err != nil {
			p.note("tenter cannot tell which logins a tent has: %s: %v", describeTent(tent.Tent), err)
			continue
		}
		// A list of an older form can have an entry with a login, and nothing of how the login was written.
		if len(list.Logins) == 0 && slices.ContainsFunc(list.Entries, func(entry place.Entry) bool { return entry.Login != nil }) {
			p.note("%s, was started by an older tenter, so tenter cannot tell whether its login is an old one "+
				"until you start it again", describeTent(tent.Tent))
			continue
		}
		if old := list.Logins.NotIn(settled); len(old) > 0 {
			p.note("%s, still has the old login for %s until you start it again", describeTent(tent.Tent), old[0].Address)
		}
	}
}

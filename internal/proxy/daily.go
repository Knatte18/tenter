// daily.go shares a daily_bytes budget across starts through a state file.
// Each start spends from leases it reserves in the file, under an exclusive lock on a sibling lock file.

package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// DailyLeaseBytes is the size of the lease a start reserves from the day's daily_bytes budget at a time.
// Under enforce a lease is never more than the day's remainder.
const DailyLeaseBytes = 1 << 20

// ErrDailyBudgetSpent is the failure of a spend under enforce that the day's daily_bytes budget cannot cover.
var ErrDailyBudgetSpent = errors.New("the daily_bytes budget is spent for the day")

// DailyBudget is a daily_bytes budget: the state file it is counted in, the key it is counted under, and its limit.
type DailyBudget struct {
	// State is the path of the state file that holds each key's bytes for the current UTC day.
	State string
	// Key names the count the starts that share the budget spend from.
	Key string
	// Limit bounds the key's bytes per UTC day.
	Limit int64
	// Enforce caps each lease at the day's remainder.
	// Without it a lease is DailyLeaseBytes whatever the remainder, and the day's count may pass Limit.
	Enforce bool
}

// DailyLockPath answers the path of the lock file beside the state file at state.
// Every update of the state file holds an exclusive flock on it.
// The update renames a new file over the state file, which a lock on the state file itself would not survive.
func DailyLockPath(state string) string {
	return state + ".lock"
}

// DailyCounter spends one start's bytes from a daily_bytes budget it shares with other starts through the state file.
// It reserves the budget in leases, each of one UTC day, and spends from its lease until it runs out.
// It is not safe for concurrent use.
type DailyCounter struct {
	budget DailyBudget
	clock  func() time.Time
	// day is the UTC day of the current lease, as 2006-01-02.
	day string
	// lease is the current lease's unspent rest.
	lease int64
	// counted is the key's count for day as the counter last saw it, without the lease's unspent rest.
	counted int64
	// spentDay is the day enforce found the budget spent on; every later spend that day fails.
	spentDay string
}

// NewDailyCounter answers a counter that spends from budget, on the UTC days clock's time falls on.
func NewDailyCounter(budget DailyBudget, clock func() time.Time) *DailyCounter {
	return &DailyCounter{budget: budget, clock: clock}
}

// Day answers the UTC day of the counter's last spend, as 2006-01-02.
func (counter *DailyCounter) Day() string {
	return counter.day
}

// Spend spends amount from the counter's lease and answers the key's count for the day it reaches.
// When the lease cannot cover amount it reserves a new one, of DailyLeaseBytes or of the shortfall when larger.
// On a new UTC day it drops the lease of the day before and reserves one of the new day, whose count starts at zero.
// Under enforce, an amount the lease still cannot cover is not spent:
// it fails with ErrDailyBudgetSpent, as does every later spend that day, and answers the count it would have reached.
// Under log the count may pass the budget's limit.
// It fails for a state file that does not parse, and for a state or lock file it cannot update.
func (counter *DailyCounter) Spend(amount int64) (int64, error) {
	today := counter.clock().UTC().Format(time.DateOnly)
	if today != counter.day {
		counter.day, counter.lease, counter.counted = today, 0, 0
	}
	if counter.budget.Enforce && counter.spentDay == today {
		return counter.counted + amount, ErrDailyBudgetSpent
	}
	if counter.lease < amount {
		want := max(DailyLeaseBytes, amount-counter.lease)
		var granted, before int64
		err := updateDailyState(counter.budget.State, func(state *dailyState) {
			granted, before = state.reserve(counter.budget, today, want)
		})
		if err != nil {
			return 0, err
		}
		// The count before the reservation holds this counter's unspent lease, reserved on the same day.
		counter.counted = before - counter.lease
		counter.lease += granted
	}
	total := counter.counted + amount
	if counter.lease < amount {
		counter.spentDay = today
		return total, ErrDailyBudgetSpent
	}
	counter.lease -= amount
	counter.counted = total
	return total, nil
}

// Return gives the lease's unspent rest back to the day's count.
// A lease of a day before the clock's current UTC day changes nothing.
// It fails for a state file that does not parse, and for a state or lock file it cannot update.
func (counter *DailyCounter) Return() error {
	rest := counter.lease
	counter.lease = 0
	if rest == 0 || counter.day != counter.clock().UTC().Format(time.DateOnly) {
		return nil
	}
	return updateDailyState(counter.budget.State, func(state *dailyState) {
		state.giveBack(counter.budget.Key, counter.day, rest)
	})
}

// dailyState is the content of a state file: the UTC day it counts, and each key's bytes that day.
type dailyState struct {
	Day   string           `json:"day"`
	Bytes map[string]int64 `json:"bytes"`
}

// reserve adds a lease of want bytes to budget's key on day, capped at the day's remainder under enforce.
// A state of another day starts day's count at zero.
// It answers the bytes the lease grants and the key's count before them.
func (state *dailyState) reserve(budget DailyBudget, day string, want int64) (int64, int64) {
	if state.Day != day || state.Bytes == nil {
		*state = dailyState{Day: day, Bytes: map[string]int64{}}
	}
	before := state.Bytes[budget.Key]
	granted := want
	if budget.Enforce {
		granted = max(min(want, budget.Limit-before), 0)
	}
	state.Bytes[budget.Key] = before + granted
	return granted, before
}

// giveBack takes amount, the unspent rest of a lease of day, off key's count; a state of another day stays as it is.
func (state *dailyState) giveBack(key, day string, amount int64) {
	if state.Day != day || state.Bytes == nil {
		return
	}
	state.Bytes[key] = max(state.Bytes[key]-amount, 0)
}

// updateDailyState applies update to the state file at path, holding an exclusive flock on its lock file.
// An empty or missing state file reads as no spending.
// It replaces the file whole, by a new file in the same directory renamed over it, so no reader sees a torn state.
// It fails for a state file that does not parse, and for a state or lock file it cannot open, lock or replace.
func updateDailyState(path string, update func(*dailyState)) error {
	lock, err := os.OpenFile(DailyLockPath(path), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("open the daily lock file: %w", err)
	}
	// Closing the lock file releases its flock.
	defer lock.Close()
	if err := lockExclusive(lock); err != nil {
		return fmt.Errorf("lock the daily lock file %s: %w", lock.Name(), err)
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the daily state file: %w", err)
	}
	var state dailyState
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &state); err != nil {
			return fmt.Errorf("the daily state file %s does not parse: %w", path, err)
		}
	}
	update(&state)
	return replaceDailyState(path, state)
}

// replaceDailyState writes state to a new file beside path and renames it over path.
func replaceDailyState(path string, state dailyState) error {
	data, err := json.Marshal(state)
	if err != nil {
		panic(fmt.Sprintf("tenter: encode the daily state, a day and a map of counts: %v", err))
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("write the daily state file %s: %w", path, err)
	}
	_, err = temporary.Write(append(data, '\n'))
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporary.Name(), path)
	}
	if err != nil {
		// The temporary file is the start's own, and a failed removal leaves only a stray file.
		_ = os.Remove(temporary.Name())
		return fmt.Errorf("write the daily state file %s: %w", path, err)
	}
	return nil
}

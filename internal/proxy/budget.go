// budget.go counts the bytes a start sends to untrusted hosts against its upload budgets, under log or enforce.

package proxy

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Budgets are a start's upload budgets on what it sends to untrusted hosts, and whether the proxy enforces them.
// A nil budget is unlimited, so it bounds nothing even under enforce; a budget of 0 allows nothing.
type Budgets struct {
	// Enforce refuses what would pass a budget.
	// Without it the proxy counts, writes a budget event marked as not enforced for each budget passed, and forwards.
	Enforce bool
	// HostBytes bounds the bytes sent to one host name, case-folded.
	HostBytes *int64
	// SessionBytes bounds the bytes sent across untrusted hosts, the heads of refused requests included.
	SessionBytes *int64
	// NewHosts bounds the distinct host names, case-folded, named in a CONNECT to an allowed port.
	NewHosts *int64
}

// The names of the budgets, as a budget event names them.
const (
	budgetHostBytes    = "host_bytes"
	budgetSessionBytes = "session_bytes"
	budgetNewHosts     = "new_hosts"
	budgetDailyBytes   = "daily_bytes"
)

// errSessionSpent is the refusal of a request once session_bytes is spent under enforce.
// Such a refusal writes no event of its own, which bounds the events file.
var errSessionSpent = errors.New("the session_bytes budget is spent")

// BudgetCounter counts one start's bytes to untrusted hosts against its budgets, and its daily budget when it has one.
// It writes one budget event for each budget an amount passes.
// A per-host budget gets one event per host, and the daily budget one per day.
// It is safe for concurrent use.
type BudgetCounter struct {
	budgets Budgets
	// daily spends from the daily_bytes budget, or is nil without one.
	daily  *DailyCounter
	events *EventWriter
	// mu guards every field below, and daily.
	mu           sync.Mutex
	sessionBytes int64
	// sessionSpent reports that session_bytes is spent under enforce.
	sessionSpent bool
	// hostBytes holds the bytes sent to each case-folded host name.
	hostBytes map[string]int64
	// spentHosts holds each case-folded host name whose host_bytes is spent under enforce.
	spentHosts map[string]bool
	// named holds each case-folded host name counted against new_hosts.
	named map[string]bool
	// reported holds each budget, with its host or day, a budget event has been written for.
	reported map[string]bool
	// dailyFailure is the failure of the state file, after which every untrusted tunnel is refused.
	dailyFailure error
}

// NewBudgetCounter answers a counter of budgets, spending from daily when it is not nil, that writes through events.
func NewBudgetCounter(budgets Budgets, daily *DailyCounter, events *EventWriter) *BudgetCounter {
	return &BudgetCounter{
		budgets: budgets, daily: daily, events: events,
		hostBytes: map[string]int64{}, spentHosts: map[string]bool{}, named: map[string]bool{}, reported: map[string]bool{},
	}
}

// ReturnLease gives the unspent rest of the daily lease back to the state file, once the proxy has stopped.
// A lease it cannot give back stays counted as spent.
func (counter *BudgetCounter) ReturnLease() error {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if counter.daily == nil {
		return nil
	}
	return counter.daily.Return()
}

// chargeRefusal counts amount, the head of a request the proxy refuses, against session_bytes.
// It reports whether the refusal goes without an event of its own.
// It does once session_bytes is spent under enforce, and when the budget event could not be written.
func (counter *BudgetCounter) chargeRefusal(connection uint64, amount int64) bool {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	return counter.chargeSession(connection, amount) != nil
}

// admitTunnel counts headBytes, the head of the connection's CONNECT to host on an allowed port, against the budgets.
// The head counts against session_bytes whether or not the tunnel opens.
// host counts against new_hosts before the proxy resolves it.
// The head then counts against host_bytes and the daily budget.
// It answers errSessionSpent for a tunnel to refuse without an event, and the reason for one to refuse with an event.
func (counter *BudgetCounter) admitTunnel(connection uint64, host string, headBytes int64) error {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if err := counter.chargeSession(connection, headBytes); err != nil {
		return err
	}
	if counter.dailyFailure != nil {
		return counter.dailyFailure
	}
	name := strings.ToLower(host)
	if !counter.named[name] {
		// Every name past new_hosts shares one budget event, which names the first of them.
		if counter.exceeds(connection, name, budgetNewHosts, budgetNewHosts,
			counter.budgets.NewHosts, int64(len(counter.named)), 1) {
			return fmt.Errorf("%s is a new host name past the new_hosts budget of %d", name, *counter.budgets.NewHosts)
		}
		counter.named[name] = true
	}
	if counter.spentHosts[name] {
		return fmt.Errorf("%s has spent its host_bytes budget of %d", name, *counter.budgets.HostBytes)
	}
	if counter.exceeds(connection, name, budgetHostBytes, budgetHostBytes+" "+name,
		counter.budgets.HostBytes, counter.hostBytes[name], headBytes) {
		counter.spentHosts[name] = counter.budgets.Enforce
		return fmt.Errorf("%s would pass its host_bytes budget of %d", name, *counter.budgets.HostBytes)
	}
	if err := counter.spendDaily(connection, headBytes); err != nil {
		return err
	}
	counter.hostBytes[name] += headBytes
	return nil
}

// chargeTunnel counts amount, bytes the connection's tunnel to host is about to forward, against the budgets.
// It reports whether the proxy may forward them; a refusal closes the tunnel.
func (counter *BudgetCounter) chargeTunnel(connection uint64, host string, amount int64) bool {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	name := strings.ToLower(host)
	if counter.sessionSpent || counter.spentHosts[name] || counter.dailyFailure != nil {
		return false
	}
	if counter.exceeds(connection, "", budgetSessionBytes, budgetSessionBytes,
		counter.budgets.SessionBytes, counter.sessionBytes, amount) {
		counter.sessionSpent = counter.budgets.Enforce
		return false
	}
	if counter.exceeds(connection, name, budgetHostBytes, budgetHostBytes+" "+name,
		counter.budgets.HostBytes, counter.hostBytes[name], amount) {
		counter.spentHosts[name] = counter.budgets.Enforce
		return false
	}
	if counter.spendDaily(connection, amount) != nil {
		return false
	}
	counter.sessionBytes += amount
	counter.hostBytes[name] += amount
	return true
}

// chargeSession counts amount against session_bytes, and answers errSessionSpent when the proxy must refuse it.
func (counter *BudgetCounter) chargeSession(connection uint64, amount int64) error {
	if counter.sessionSpent {
		return errSessionSpent
	}
	if counter.exceeds(connection, "", budgetSessionBytes, budgetSessionBytes,
		counter.budgets.SessionBytes, counter.sessionBytes, amount) {
		counter.sessionSpent = counter.budgets.Enforce
		return errSessionSpent
	}
	counter.sessionBytes += amount
	return nil
}

// exceeds reports whether the proxy must refuse amount, which would bring used past limit, the budget named budget.
// The first time an amount passes it under key, it writes the budget's event, naming host when host is not empty.
// It answers true under enforce, and under log when the event could not be written.
func (counter *BudgetCounter) exceeds(connection uint64, host, budget, key string, limit *int64, used, amount int64) bool {
	if limit == nil || used+amount <= *limit {
		return false
	}
	return counter.report(connection, host, budget, *limit, used+amount, key) != nil || counter.budgets.Enforce
}

// spendDaily spends amount from the daily budget, when the counter has one.
// It answers the reason the proxy must refuse amount: a daily budget spent under enforce, a state file that fails,
// or a budget event that could not be written.
// A failing state file refuses every later untrusted tunnel.
func (counter *BudgetCounter) spendDaily(connection uint64, amount int64) error {
	if counter.daily == nil {
		return nil
	}
	total, err := counter.daily.Spend(amount)
	limit, day := counter.daily.budget.Limit, counter.daily.Day()
	switch {
	case errors.Is(err, ErrDailyBudgetSpent):
		// The refusal holds whether or not its event is written.
		_ = counter.report(connection, "", budgetDailyBytes, limit, total, budgetDailyBytes+" "+day)
		return fmt.Errorf("the daily_bytes budget of %d is spent for %s", limit, day)
	case err != nil:
		counter.dailyFailure = err
		return err
	case total > limit:
		return counter.report(connection, "", budgetDailyBytes, limit, total, budgetDailyBytes+" "+day)
	}
	return nil
}

// report writes the budget event of the connection's amount passing limit, the budget named budget.
// It writes nothing when an event has already been written under key.
func (counter *BudgetCounter) report(connection uint64, host, budget string, limit, amount int64, key string) error {
	if counter.reported[key] {
		return nil
	}
	counter.reported[key] = true
	return counter.events.Budget(connection, host, budget, limit, amount, counter.budgets.Enforce)
}

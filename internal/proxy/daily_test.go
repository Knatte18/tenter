// daily_test.go runs two daily counters on one state file and checks the day's count they share.

package proxy_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/proxy"
)

// readDailyState decodes the daily state file at path.
func readDailyState(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("the daily state file holds %q, which does not parse: %v", data, err)
	}
	return state
}

// dailyStep is one step of a daily counter: a spend, or the return of its lease.
type dailyStep struct {
	// counter is the index of the counter that takes the step.
	counter int
	// day is the number of days after fakeNow's that the clock answers during the step.
	day int
	// returns makes the step a return of the counter's lease, and spend is then unused.
	returns bool
	spend   int64
	// wantTotal is the day's count the spend reaches, and wantSpent whether it fails as spent.
	wantTotal int64
	wantSpent bool
}

func TestDailyCountersShareOneBudgetThroughTheStateFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		enforce   bool
		limit     int64
		initial   string
		steps     []dailyStep
		wantState map[string]any
	}{
		{
			// The empty file counts zero; the second counter sees the first's spending and is refused past the limit.
			"EnforceSpendsOneBudgetAndNeverPassesIt", true, 100, "",
			[]dailyStep{
				{counter: 0, spend: 60, wantTotal: 60},
				{counter: 0, returns: true},
				{counter: 1, spend: 30, wantTotal: 90},
				{counter: 1, spend: 20, wantTotal: 110, wantSpent: true},
				{counter: 1, returns: true},
			},
			map[string]any{"day": "2026-12-08", "bytes": map[string]any{"agent": 90.0}},
		},
		{
			"EnforceRefusesEverySpendOfTheDayOnceTheBudgetIsSpent", true, 100,
			`{"day": "2026-12-08", "bytes": {"agent": 95, "other": 7}}`,
			[]dailyStep{
				{counter: 0, spend: 10, wantTotal: 105, wantSpent: true},
				{counter: 0, spend: 1, wantTotal: 96, wantSpent: true},
				{counter: 0, returns: true},
			},
			map[string]any{"day": "2026-12-08", "bytes": map[string]any{"agent": 95.0, "other": 7.0}},
		},
		{
			"LogSpendsPastTheBudget", false, 100, "",
			[]dailyStep{
				{counter: 0, spend: 60, wantTotal: 60},
				{counter: 0, returns: true},
				{counter: 1, spend: 50, wantTotal: 110},
				{counter: 1, returns: true},
			},
			map[string]any{"day": "2026-12-08", "bytes": map[string]any{"agent": 110.0}},
		},
		{
			// The second counter's spend on the new day starts at zero, and the first's return of its old lease changes nothing.
			"ALeaseReturnedOnTheNextDayLeavesTheNewDaysCount", true, 1000, "",
			[]dailyStep{
				{counter: 0, spend: 10, wantTotal: 10},
				{counter: 1, day: 1, spend: 5, wantTotal: 5},
				{counter: 1, day: 1, returns: true},
				{counter: 0, day: 1, returns: true},
			},
			map[string]any{"day": "2026-12-09", "bytes": map[string]any{"agent": 5.0}},
		},
		{
			// A spend on the new day drops the lease of the day before and draws from a lease of the new day.
			"ASpendOnTheNextDayDrawsFromALeaseOfTheNewDay", true, 1000, "",
			[]dailyStep{
				{counter: 0, spend: 10, wantTotal: 10},
				{counter: 0, day: 1, spend: 7, wantTotal: 7},
				{counter: 0, day: 1, returns: true},
			},
			map[string]any{"day": "2026-12-09", "bytes": map[string]any{"agent": 7.0}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			state := filepath.Join(t.TempDir(), "daily.json")
			if err := os.WriteFile(state, []byte(tt.initial), 0o600); err != nil {
				t.Fatal(err)
			}
			now := fakeNow
			budget := proxy.DailyBudget{State: state, Key: "agent", Limit: tt.limit, Enforce: tt.enforce}
			counters := []*proxy.DailyCounter{
				proxy.NewDailyCounter(budget, func() time.Time { return now }),
				proxy.NewDailyCounter(budget, func() time.Time { return now }),
			}
			for i, step := range tt.steps {
				now = fakeNow.AddDate(0, 0, step.day)
				counter := counters[step.counter]
				if step.returns {
					if err := counter.Return(); err != nil {
						t.Fatalf("step %d: Return() = %v; want nil", i, err)
					}
					continue
				}
				total, err := counter.Spend(step.spend)
				if err != nil && !errors.Is(err, proxy.ErrDailyBudgetSpent) {
					t.Fatalf("step %d: Spend(%d) error = %v", i, step.spend, err)
				}
				if spent := errors.Is(err, proxy.ErrDailyBudgetSpent); total != step.wantTotal || spent != step.wantSpent {
					t.Errorf("step %d: Spend(%d) = %d, spent %v; want %d, spent %v",
						i, step.spend, total, spent, step.wantTotal, step.wantSpent)
				}
			}
			if diff := cmp.Diff(tt.wantState, readDailyState(t, state)); diff != "" {
				t.Errorf("the daily state mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

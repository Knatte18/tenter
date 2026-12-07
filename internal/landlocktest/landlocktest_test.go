// landlocktest_test.go covers the run, skip or fail decision for a test that needs a working restriction.

package landlocktest_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/tenter/internal/landlocktest"
)

func TestDecideRunsSkipsOrFailsOnTheChecksAnswer(t *testing.T) {
	t.Parallel()
	refused := errors.New("tenter: this kernel reports Landlock ABI 8, and tenter needs ABI 9")
	tests := []struct {
		name     string
		refusal  error
		required string
		want     landlocktest.Decision
	}{
		{"PassingKernelRuns", nil, "", landlocktest.Run},
		{"PassingKernelRunsWhenRequired", nil, "1", landlocktest.Run},
		{"RefusedKernelSkipsWithTheValueUnset", refused, "", landlocktest.Skip},
		{"RefusedKernelSkipsWithAnotherValue", refused, "0", landlocktest.Skip},
		{"RefusedKernelFailsWhenRequired", refused, "1", landlocktest.Fail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landlocktest.Decide(tt.refusal, tt.required); got != tt.want {
				t.Errorf("Decide(%v, %q) = %d; want %d", tt.refusal, tt.required, got, tt.want)
			}
		})
	}
}

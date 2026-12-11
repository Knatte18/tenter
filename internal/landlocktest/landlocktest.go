// Package landlocktest decides whether a test that needs a working restriction runs, skips or fails.
// Such a test skips on a kernel that refuses the restriction, and fails there when TENTER_REQUIRE_LANDLOCK is 1.
// On a machine meant to run the restriction, that value keeps every such refusal from passing as a skip.
package landlocktest

import (
	"errors"
	"os"
	"testing"

	"github.com/Knatte18/tenter/internal/landlock"
)

// requireEnv names the variable that turns a refused kernel from a skip into a failure when it holds requiredValue.
const requireEnv = "TENTER_REQUIRE_LANDLOCK"

// requiredValue is the value of requireEnv that makes a refused kernel fail a test.
const requiredValue = "1"

// Decision is what a test that needs a working restriction does.
type Decision int

const (
	// Run runs the test.
	Run Decision = iota
	// Skip skips the test.
	Skip
	// Fail fails the test.
	Fail
)

// Decide answers what a test that needs a working restriction does.
// refusal is the joined refusals of the checks the restriction needs, nil when every check passes.
// required is the value of TENTER_REQUIRE_LANDLOCK.
// It runs on no refusal, skips on a refusal unless required is 1, and fails on a refusal when it is.
func Decide(refusal error, required string) Decision {
	switch {
	case refusal == nil:
		return Run
	case required == requiredValue:
		return Fail
	}
	return Skip
}

// Require skips or fails t as Decide answers for the kernel check over LandlockABI joined with refusals.
// It reads the value of TENTER_REQUIRE_LANDLOCK from the environment.
// A test whose restriction needs another check as well passes that check's answer in refusals.
func Require(t testing.TB, refusals ...error) {
	t.Helper()
	refusal := errors.Join(append([]error{landlock.CheckKernel(landlock.LandlockABI())}, refusals...)...)
	switch Decide(refusal, os.Getenv(requireEnv)) {
	case Skip:
		t.Skipf("the restriction cannot run here: %v", refusal)
	case Fail:
		t.Fatalf("the restriction cannot run here, and %s=%s requires it: %v", requireEnv, requiredValue, refusal)
	}
}

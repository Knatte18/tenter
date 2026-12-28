// outcome_test.go tests what is read from the file that tells how a tent went.

package handover_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/tent"
)

// noOutcome is an outcome file where every field but the version is absent.
const noOutcome = `{"version":1,"kind":"","exit_code":null,"name":null,"path":null,"text":null,"number":null}`

func TestOutcomeIsReadInTheAgreedForm(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// changes are pairs of a part of noOutcome and what takes its place.
		changes []string
		want    handover.Outcome
		// isRefused is true when the file does not have the form.
		isRefused bool
	}{
		{name: "ended", changes: []string{`"kind":""`, `"kind":"ended"`, `"exit_code":null`, `"exit_code":7`},
			want: handover.Outcome{Code: 7}},
		{name: "ended with lost output", changes: []string{`"kind":""`, `"kind":"ended"`, `"exit_code":null`, `"exit_code":0`,
			`"number":null`, `"number":28`}, want: handover.Outcome{LostOutput: syscall.ENOSPC}},
		{name: "made", changes: []string{`"kind":""`, `"kind":"made"`}},
		{name: "not found", changes: []string{`"kind":""`, `"kind":"not-found"`, `"name":null`, `"name":"Yf8="`},
			want: handover.Outcome{Refusal: &tent.NotFoundError{Name: "a\xff"}}},
		{name: "not started", changes: []string{`"kind":""`, `"kind":"not-started"`, `"name":null`, `"name":"Yf8="`,
			`"number":null`, `"number":2`}, want: handover.Outcome{Refusal: &tent.NotStartedError{Name: "a\xff", Err: syscall.ENOENT}}},
		{name: "bwrap", changes: []string{`"kind":""`, `"kind":"bwrap"`, `"text":null`, `"text":"bm8="`},
			want: handover.Outcome{Refusal: &tent.BwrapError{Said: "no"}}},
		{name: "ended early", changes: []string{`"kind":""`, `"kind":"ended-early"`, `"text":null`, `"text":"bm8="`},
			want: handover.Outcome{Refusal: &tent.EndedEarlyError{Said: "no"}}},
		{name: "misplaced", changes: []string{`"kind":""`, `"kind":"misplaced"`, `"path":null`, `"path":"L3A="`},
			want: handover.Outcome{Refusal: &tent.MisplacedError{Path: "/p"}}},
		{name: "mounts that cannot be checked", changes: []string{`"kind":""`, `"kind":"misplaced"`, `"text":null`, `"text":"bm8="`},
			want: handover.Outcome{Refusal: &tent.MisplacedError{Err: errors.New("no")}}},
		{name: "replaced", changes: []string{`"kind":""`, `"kind":"replaced"`, `"path":null`, `"path":"L3A="`},
			want: handover.Outcome{Refusal: &tent.ReplacedError{Path: "/p"}}},
		{name: "signal", changes: []string{`"kind":""`, `"kind":"signal"`, `"number":null`, `"number":15`},
			want: handover.Outcome{Refusal: &tent.SignalError{Signal: syscall.SIGTERM}}},
		{name: "other", changes: []string{`"kind":""`, `"kind":"other"`, `"text":null`, `"text":"bm8="`},
			want: handover.Outcome{Refusal: errors.New("no")}},
		{name: "ended without a code", changes: []string{`"kind":""`, `"kind":"ended"`}, isRefused: true},
		{name: "unknown kind", isRefused: true},
		{name: "other version", changes: []string{`"kind":""`, `"kind":"made"`, `"version":1`, `"version":2`}, isRefused: true},
		{name: "unknown field", changes: []string{`"kind":""`, `"kind":"made","more":null`}, isRefused: true},
		{name: "missing field", changes: []string{`"kind":""`, `"kind":"made"`, `,"number":null`, ``}, isRefused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "outcome")
			if _, err := handover.ReadOutcome(file); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("ReadOutcome without a file: error = %v; want ErrNotExist", err)
			}
			if err := os.WriteFile(file, []byte(strings.NewReplacer(tt.changes...).Replace(noOutcome)), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := handover.ReadOutcome(file)
			if (err != nil) != tt.isRefused || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReadOutcome = %+v, %v; want %+v, and a refusal: %v", got, err, tt.want, tt.isRefused)
			}
		})
	}
}

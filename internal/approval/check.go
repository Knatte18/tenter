// check.go decides whether a store's approval lets a config directory start on this machine.

package approval

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
)

// ErrNotApproved matches the refusal of a config directory that has no approval, or whose files differ from it.
var ErrNotApproved = errors.New("the config directory is not approved")

// ErrLayerDropped matches the refusal of a start that lacks a layer its approval had.
var ErrLayerDropped = errors.New("a layer enforced at approval is missing now")

// refusal is a refused check: the line to print, and the sentinel a caller tells it by.
type refusal struct {
	line     string
	sentinel error
}

// Error implements error with the refusal's line.
func (r refusal) Error() string { return r.line }

// Unwrap lets errors.Is match the sentinel.
func (r refusal) Unwrap() error { return r.sentinel }

// Check decides whether store lets the config directory dir, holding files, start on a machine that enforces now.
// A layer missing at the approval and enforced now passes.
// A standing approval also passes files that differ from it, and Check then answers the change for the caller to record;
// it answers nil for files that match their approval.
// The refusals match ErrNotApproved or ErrLayerDropped.
// An approval the caller may not open, such as one an outer start's Landlock domain hides, counts as none;
// any other approval that cannot be read is refused with an error matching neither.
// Each error's text is the whole line to print.
func Check(store, dir string, files map[string][]byte, now Report) (*Change, error) {
	notApproved := refusal{
		line:     fmt.Sprintf("tenter: config %s is not approved; run tenter approve from a terminal outside tenter", dir),
		sentinel: ErrNotApproved,
	}
	target := EntryPath(store, dir)
	entry, err := loadEntry(target)
	hash := Hash(files)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission):
		return nil, notApproved
	case err != nil:
		return nil, fmt.Errorf("tenter: read the approval of config %s at %s: %w; run tenter approve, which replaces it",
			dir, target, err)
	case entry.Hash != hash && !entry.Standing:
		return nil, notApproved
	}
	for _, missing := range now.Missing() {
		wasEnforced := slices.ContainsFunc(entry.Report.Layers, func(approved Layer) bool {
			return approved.Name == missing.Name && approved.Enforced
		})
		if wasEnforced {
			return nil, refusal{
				line: fmt.Sprintf("tenter: %s was enforced when config %s was approved and is missing now; run tenter approve",
					missing.Name, dir),
				sentinel: ErrLayerDropped,
			}
		}
	}
	if entry.Hash == hash {
		return nil, nil
	}
	return newChange(entry, files, hash), nil
}

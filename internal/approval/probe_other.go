//go:build !linux

// probe_other.go refuses the probes on platforms without the namespaces and the filter they test.

package approval

import "errors"

// ProbeNamespaces answers errors.ErrUnsupported for the namespaces and the private /proc.
// Both are those of Linux.
func ProbeNamespaces([]string) (namespaces, proc error) {
	return errors.ErrUnsupported, errors.ErrUnsupported
}

// Confined answers errors.ErrUnsupported, since the restriction is that of Linux.
func Confined([]string) (bool, error) {
	return false, errors.ErrUnsupported
}

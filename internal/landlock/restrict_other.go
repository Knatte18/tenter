//go:build !(linux && (amd64 || arm64))

// restrict_other.go refuses the restriction on a platform tenter cannot restrict a process on.

package landlock

import "errors"

// LandlockABI answers errors.ErrUnsupported, since tenter restricts a process only on Linux amd64 and arm64.
func LandlockABI() (int, error) {
	return 0, errors.ErrUnsupported
}

// Restrict refuses with errors.ErrUnsupported, since tenter restricts a process only on Linux amd64 and arm64.
func Restrict(rules []Rule, tcp TCPFence, filter Filter, connectPorts ...uint16) error {
	return errors.ErrUnsupported
}

// RestrictWithoutLandlock refuses with errors.ErrUnsupported.
// tenter restricts a process only on Linux amd64 and arm64.
func RestrictWithoutLandlock(filter Filter) error {
	return errors.ErrUnsupported
}

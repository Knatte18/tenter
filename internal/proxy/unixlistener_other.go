//go:build !linux

// unixlistener_other.go refuses the proxy's unix listener everywhere but Linux, where tenter does not start a program.

package proxy

import (
	"errors"
	"net"
)

// ListenUnix refuses with errors.ErrUnsupported.
func ListenUnix(string) (net.Listener, error) {
	return nil, errors.ErrUnsupported
}

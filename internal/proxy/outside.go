// outside.go holds what the proxy does on the real network: it looks names up, and connects to numbers.

package proxy

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/netlog"
)

// Outside is how the proxy reaches the world. Each function must be set, and is called by several goroutines at once.
type Outside struct {
	// LookUp returns the numbers that a name leads to, the best first.
	LookUp func(ctx context.Context, host string) ([]netip.Addr, error)
	// Networks returns the networks that this machine has an address in, as they are now.
	Networks func() ([]netip.Prefix, error)
	// Connect connects to a number.
	Connect func(ctx context.Context, to netip.AddrPort) (carry.Connection, error)
	// Roots holds the certificates that vouch for the servers of addresses with rules. When it is nil, the machine's own do.
	Roots *x509.CertPool
}

// Real returns the real network, which no setting and no variable changes.
func Real() Outside {
	// The C library's own lookup needs files that a program without shared libraries cannot load.
	resolver := &net.Resolver{PreferGo: true}
	dialer := &net.Dialer{}
	return Outside{
		LookUp: func(ctx context.Context, host string) ([]netip.Addr, error) {
			// Without the dot at the end, a name that does not exist is also tried below the machine's own domain.
			return resolver.LookupNetIP(ctx, "ip", host+".")
		},
		Networks: ownNetworks,
		Connect: func(ctx context.Context, to netip.AddrPort) (carry.Connection, error) {
			connection, err := dialer.DialContext(ctx, "tcp", to.String())
			if err != nil {
				return nil, err
			}
			return connection.(*net.TCPConn), nil
		},
	}
}

// ownNetworks returns the networks that the interfaces of this machine have an address in.
func ownNetworks() ([]netip.Prefix, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	networks := make([]netip.Prefix, 0, len(addresses))
	for _, one := range addresses {
		network, err := netip.ParsePrefix(one.String())
		if err != nil {
			return nil, fmt.Errorf("the address %s of this machine cannot be read: %w", one, err)
		}
		networks = append(networks, network)
	}
	return networks, nil
}

// connect connects to an address that was judged open, and gives a refusal when it leads to no public number.
func (outside Outside) connect(ctx context.Context, to address) (carry.Connection, error) {
	deadline := time.Now().Add(longestConnect)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	numbers := []netip.Addr{to.number}
	if to.host != "" {
		var err error
		if numbers, err = outside.LookUp(ctx, to.host); err != nil {
			return nil, err
		}
	}
	networks, err := outside.Networks()
	if err != nil {
		return nil, err
	}
	numbers = slices.DeleteFunc(numbers, func(number netip.Addr) bool { return !isPublic(number, networks) })
	if len(numbers) == 0 {
		return nil, refuse(netlog.RefusedLocal, "%s leads to this machine or the local network, or to no public number, "+
			"which is always refused, so no line in the policy opens it", to)
	}
	var errs []error
	for i, number := range numbers {
		// A number that does not answer leaves time for those after it.
		share := time.Until(deadline) / time.Duration(len(numbers)-i)
		attempt, cancel := context.WithTimeout(ctx, share)
		connection, err := outside.Connect(attempt, netip.AddrPortFrom(number, to.port))
		cancel()
		if err == nil {
			return connection, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

// vet.go judges the addresses the proxy may dial: global unicast, and outside the machine's own interface prefixes.

package proxy

import (
	"fmt"
	"net/netip"
)

// refusedIPv4 are the IPv4 ranges that are not global unicast:
// the IANA special-purpose ranges, among them private, shared, loopback, link-local, multicast, reserved and broadcast.
var refusedIPv4 = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16",
	"192.175.48.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
)

// globalUnicastIPv6 is the IPv6 global unicast range.
// Every address outside it is refused, among them unspecified, loopback, unique local, link-local and multicast.
var globalUnicastIPv6 = netip.MustParsePrefix("2000::/3")

// refusedIPv6 are the IANA special-purpose ranges inside globalUnicastIPv6:
// IETF protocol assignments, documentation and segment-routing identifiers.
var refusedIPv6 = prefixes("2001::/23", "2001:db8::/32", "3fff::/20", "5f00::/16")

// The IPv6 ranges that embed an IPv4 address, which the proxy judges in their place.
var (
	// nat64 embeds the IPv4 address in its last four bytes.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// sixToFour embeds the IPv4 address in the four bytes after its prefix.
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// prefixes answers the prefixes texts name.
func prefixes(texts ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		parsed[i] = netip.MustParsePrefix(text)
	}
	return parsed
}

// VetAddress answers nil when the proxy may dial address, and the reason it refuses otherwise.
// It unmaps an IPv4-mapped IPv6 address first, and judges a NAT64 or 6to4 address by the IPv4 address it embeds.
// It refuses an address that is not global unicast.
// It refuses one that lies, itself or by the address it embeds, inside one of local, the machine's interface prefixes.
func VetAddress(address netip.Addr, local []netip.Prefix) error {
	address = address.Unmap().WithZone("")
	judged := address
	if embedded, found := embeddedIPv4(address); found {
		judged = embedded
	}
	if !isGlobalUnicast(judged) {
		if judged != address {
			return fmt.Errorf("%s embeds %s, which is not a global unicast address", address, judged)
		}
		return fmt.Errorf("%s is not a global unicast address", address)
	}
	for _, prefix := range local {
		if prefix.Contains(address) || prefix.Contains(judged) {
			return fmt.Errorf("%s lies inside %s, a prefix of the machine's own interfaces", address, prefix)
		}
	}
	return nil
}

// embeddedIPv4 answers the IPv4 address a NAT64 or 6to4 address embeds, and whether address is one.
func embeddedIPv4(address netip.Addr) (netip.Addr, bool) {
	bytes := address.As16()
	switch {
	case nat64.Contains(address):
		return netip.AddrFrom4([4]byte(bytes[12:16])), true
	case sixToFour.Contains(address):
		return netip.AddrFrom4([4]byte(bytes[2:6])), true
	}
	return netip.Addr{}, false
}

// isGlobalUnicast reports whether address, which carries no zone, is global unicast and in no special-purpose range.
func isGlobalUnicast(address netip.Addr) bool {
	refused := refusedIPv4
	if address.Is6() {
		if !globalUnicastIPv6.Contains(address) {
			return false
		}
		refused = refusedIPv6
	}
	for _, prefix := range refused {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

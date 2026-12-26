// number.go judges the numbers that names lead to: which lie on the public internet, and which are this machine's own.

package proxy

import (
	"net/netip"
	"slices"
)

// refusedIPv4 holds the ranges that IANA lists as having a special purpose, with those for multicast and later use.
var refusedIPv4 = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16",
	"192.175.48.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
)

// publicIPv6 is the only range where IPv6 numbers for the public internet are given out.
var publicIPv6 = netip.MustParsePrefix("2000::/3")

// refusedIPv6 holds the ranges in publicIPv6 that IANA lists as having a special purpose.
var refusedIPv6 = prefixes("2001::/23", "2001:db8::/32", "2620:4f:8000::/48", "3fff::/20")

// The ranges of IPv6 numbers that hold an IPv4 number, which is judged in their place.
var (
	// translated has the IPv4 number in its last four bytes.
	translated = netip.MustParsePrefix("64:ff9b::/96")
	// sixToFour has the IPv4 number right after its prefix.
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// prefixes returns the ranges that texts name.
func prefixes(texts ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		parsed[i] = netip.MustParsePrefix(text)
	}
	return parsed
}

// isPublic reports whether number lies on the public internet and in none of the networks given.
// A number that holds an IPv4 number is judged by that one.
func isPublic(number netip.Addr, networks []netip.Prefix) bool {
	number = number.Unmap().WithZone("")
	inner := innerNumber(number)
	isLocal := slices.ContainsFunc(networks, func(network netip.Prefix) bool {
		return network.Contains(number) || network.Contains(inner)
	})
	if isLocal {
		return false
	}
	refused := refusedIPv4
	if inner.Is6() {
		if !publicIPv6.Contains(inner) {
			return false
		}
		refused = refusedIPv6
	}
	return !slices.ContainsFunc(refused, func(special netip.Prefix) bool { return special.Contains(inner) })
}

// innerNumber returns the IPv4 number that number holds, and number itself when it holds none.
func innerNumber(number netip.Addr) netip.Addr {
	bytes := number.As16()
	switch {
	case translated.Contains(number):
		return netip.AddrFrom4([4]byte(bytes[12:16]))
	case sixToFour.Contains(number):
		return netip.AddrFrom4([4]byte(bytes[2:6]))
	}
	return number
}

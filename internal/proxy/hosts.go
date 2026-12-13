// hosts.go holds the untrusted host list: the entries a CONNECT's host must match, and their check.

package proxy

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

// hostEntryForm says how a host list entry is written, for a refusal to show.
const hostEntryForm = "an entry is a host name, `*.` and a host name, or an IP address"

// suffixMark opens an entry that matches the names below the host name after it.
const suffixMark = "*."

// hostNamePattern is what a host name in an entry must match: DNS labels joined by `.`, with no scheme, port or path.
var hostNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// HostList is the hosts an untrusted tunnel may name: exact names, the names below a suffix, and IP addresses.
// Under enforce the proxy refuses a CONNECT whose host the list does not match;
// under log it forwards the CONNECT and marks its connect event.
type HostList struct {
	enforce bool
	// names and suffixes are lower-cased and carry no trailing dot.
	names     map[string]bool
	suffixes  []string
	addresses map[netip.Addr]bool
}

// CheckHostEntry refuses text unless it is a host name, `*.` followed by a host name, or an IP address with no zone.
// A host name is DNS labels of letters, digits and `-` joined by `.`, matched in any case, and may end in one `.`.
func CheckHostEntry(text string) error {
	_, err := parseHostEntry(text)
	return err
}

// hostEntry is a parsed host list entry: one of an exact name, a suffix whose names it matches, or an address.
type hostEntry struct {
	name, suffix string
	address      netip.Addr
}

// parseHostEntry answers the entry text writes, refusing it as CheckHostEntry does.
func parseHostEntry(text string) (hostEntry, error) {
	if address, err := netip.ParseAddr(text); err == nil {
		if address.Zone() != "" {
			return hostEntry{}, errors.New(hostEntryForm + ", with no zone")
		}
		return hostEntry{address: address.Unmap()}, nil
	}
	folded := foldHostName(text)
	suffix, isSuffix := strings.CutPrefix(folded, suffixMark)
	name := folded
	if isSuffix {
		name = suffix
	}
	if !hostNamePattern.MatchString(name) {
		return hostEntry{}, errors.New(hostEntryForm)
	}
	if _, err := netip.ParseAddr(name); err == nil {
		if isSuffix {
			return hostEntry{}, errors.New(hostEntryForm + "; `*.` takes a host name, not an address")
		}
		return hostEntry{}, errors.New(hostEntryForm + ", with no trailing dot on an address")
	}
	if isSuffix {
		return hostEntry{suffix: suffix}, nil
	}
	return hostEntry{name: name}, nil
}

// foldHostName answers name with its ASCII letters lower-cased and without one trailing dot.
// Every other byte stays, since Unicode folding turns some non-ASCII letters into ASCII ones,
// and a name must be matched as the name that is resolved.
func foldHostName(name string) string {
	folded := []byte(name)
	for i, letter := range folded {
		if letter >= 'A' && letter <= 'Z' {
			folded[i] = letter + ('a' - 'A')
		}
	}
	return strings.TrimSuffix(string(folded), ".")
}

// NewHostList answers the host list entries write, refused under enforce and marked under log.
// It panics on an entry CheckHostEntry refuses.
func NewHostList(entries []string, enforce bool) *HostList {
	list := &HostList{enforce: enforce, names: map[string]bool{}, addresses: map[netip.Addr]bool{}}
	for _, text := range entries {
		entry, err := parseHostEntry(text)
		if err != nil {
			panic("tenter: the host list entry " + text + " is malformed: " + err.Error())
		}
		switch {
		case entry.address.IsValid():
			list.addresses[entry.address] = true
		case entry.suffix != "":
			list.suffixes = append(list.suffixes, entry.suffix)
		default:
			list.names[entry.name] = true
		}
	}
	return list
}

// matches reports whether host, a CONNECT's host, is an address the list holds, a name it holds or one below a suffix.
// Names match in any case and without a trailing dot; an address matches only an address entry, IPv4-mapped unmapped.
// An address with a trailing dot is an address too, since a resolver answers it as itself.
func (list *HostList) matches(host string) bool {
	name := foldHostName(host)
	if address, err := netip.ParseAddr(name); err == nil {
		return list.addresses[address.Unmap()]
	}
	if list.names[name] {
		return true
	}
	for _, suffix := range list.suffixes {
		if strings.HasSuffix(name, "."+suffix) {
			return true
		}
	}
	return false
}

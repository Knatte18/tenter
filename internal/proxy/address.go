// address.go judges the address that a request asks for, before anything is looked up.

package proxy

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// refusal is why a request is not let through, as the agent is told.
type refusal struct {
	reason string
	// outcome is what the log says.
	outcome netlog.Outcome
}

// Error implements error.
func (e *refusal) Error() string {
	return e.reason
}

// refuse returns a refusal with the outcome and the reason given.
func refuse(outcome netlog.Outcome, format string, arguments ...any) error {
	return &refusal{reason: fmt.Sprintf(format, arguments...), outcome: outcome}
}

// userNameReason is why an address with a user name is not let through.
const userNameReason = "the address has a user name before the host, which is always refused"

// address is an address that the finished list opens.
type address struct {
	// host is a name in small letters, and empty for a number.
	host   string
	number netip.Addr
	port   uint16
	// isTrusted is true when the address has rules, and programs in the tent trust the proxy in the place of its server.
	isTrusted bool
}

// addressOf returns the address of an entry.
func addressOf(entry place.Entry) address {
	return address{host: entry.Host, port: uint16(entry.Port), isTrusted: entry.Trust != ""}
}

// logged returns the address as the log names it, with its port only when that is not the one of encrypted pages.
func (to address) logged() string {
	return strings.TrimSuffix(to.String(), fmt.Sprintf(":%d", encryptedPort))
}

// loggedAddress returns the address in text as the log names it, whether or not it has the form of one.
// defaultPort is the port when text has none, and 0 when it should have one. A user name and a password are left out.
// The result is empty for a text with a path or a query.
func loggedAddress(text string, defaultPort uint16) string {
	// The text is not cut at such a sign, since a password can hold a slash, and its first part would then be logged.
	if strings.ContainsAny(text, "/?#") {
		return ""
	}
	host, port, err := splitPort(text, defaultPort)
	if err != nil {
		host, port = text, policy.DefaultPort
	}
	return lineFor(strings.ToLower(host[strings.LastIndexByte(host, '@')+1:]), port)
}

// String returns the address as a request names it, with its port.
func (to address) String() string {
	host := to.host
	if host == "" {
		host = to.number.String()
	}
	return net.JoinHostPort(host, strconv.Itoa(int(to.port)))
}

// judge returns the address that text names, and a refusal when list does not take connections to it.
// defaultPort is the port when text has none, and 0 when it must have one.
func judge(text string, defaultPort uint16, list place.List) (address, error) {
	host, port, err := splitPort(text, defaultPort)
	if err != nil {
		return address{}, err
	}
	host = strings.ToLower(host)
	// A password holds a colon, which would pass for that of a number.
	if strings.Contains(host, "@") {
		return address{}, refuse(netlog.RefusedForm, userNameReason)
	}
	if isNumber(host) {
		number, isOrdinary := readNumber(host)
		if !list.EveryAddress {
			return address{}, refuse(netlog.RefusedForm,
				"%q is a number, and only names can be opened, so no line in the policy opens it", host)
		}
		if !isOrdinary {
			return address{}, refuse(netlog.RefusedForm, "%q is a number in an unusual form, which is always refused", host)
		}
		return address{number: number, port: port}, nil
	}
	if !policy.IsHost(host) {
		return address{}, refuse(netlog.RefusedForm,
			"%q is not an ordinary name with a dot in it, so no line in the policy opens it", host)
	}
	if entry, hasEntry := list.EntryFor(host, int(port)); hasEntry {
		if entry.Trust != "" {
			return addressOf(entry), nil
		}
		return address{}, refuse(netlog.RefusedHasRules,
			"%s takes only some requests from this tent, so an ordinary connection to it is refused. "+
				"Send the requests to the address in the variable %s instead", host, entry.Variable)
	}
	if !list.OpensAddress(host, int(port)) {
		return address{}, refuse(netlog.RefusedNotListed,
			"%s is not open in this tent. This line in the policy would open it:\nnetwork: [%s]",
			net.JoinHostPort(host, strconv.Itoa(int(port))), lineFor(host, port))
	}
	return address{host: host, port: port}, nil
}

// lineFor returns the entry under network that opens a port of host.
func lineFor(host string, port uint16) string {
	if port == policy.DefaultPort {
		return host
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// splitPort returns the host and the port in text, with the brackets around an IPv6 number left in the host.
func splitPort(text string, defaultPort uint16) (string, uint16, error) {
	colon := strings.LastIndexByte(text, ':')
	if colon < strings.LastIndexByte(text, ']') {
		colon = -1
	}
	if colon < 0 && defaultPort != 0 {
		return text, defaultPort, nil
	}
	port, err := strconv.ParseUint(text[colon+1:], 10, 16)
	if colon < 0 || err != nil || port == 0 {
		return "", 0, refuse(netlog.RefusedForm, "%q does not end in a port from 1 to 65535", text)
	}
	return text[:colon], uint16(port), nil
}

// isNumber reports whether some program could take host for a number and not a name.
func isNumber(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	digits, isHexadecimal := strings.CutPrefix(last, "0x")
	allowed := "0123456789"
	if isHexadecimal {
		allowed += "abcdef"
	}
	return strings.Contains(host, ":") || last != "" && strings.Trim(digits, allowed) == ""
}

// readNumber returns the number that host is, and false when it is not written in the ordinary form.
func readNumber(host string) (netip.Addr, bool) {
	inner, hasBracket := strings.CutPrefix(host, "[")
	inner, hasBothBrackets := strings.CutSuffix(inner, "]")
	number, err := netip.ParseAddr(inner)
	isOrdinary := err == nil && number.Zone() == "" && hasBracket == number.Is6() && hasBothBrackets == number.Is6()
	return number, isOrdinary
}

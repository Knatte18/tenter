// Package proxy is the proxy through which a program under network.access proxy reaches the network.
// It serves CONNECT tunnels to the ports the caller allows and carries their bytes untouched, decrypting nothing.
// It resolves the tunnel's host itself and dials one address it has vetted:
// a global unicast address that is not the machine's own and lies inside none of its interfaces' on-link prefixes.
// It refuses every other request with 403.
// Each tunnel and refusal is an event, one JSON object per line, and a tunnel's close event counts its bytes both ways.
// Once session_bytes is spent under enforce, the proxy refuses every request without an event.
// Once an event cannot be written, the proxy closes the connection it concerns and refuses every later one.
// It counts every byte the program sends, refused requests' heads included, against the start's upload budgets:
// per host, per start, on new host names, and per daily key across starts through a locked state file.
// Under log it writes a budget event for each budget passed and forwards; under enforce it refuses what would pass one.
// A budget left unset bounds nothing, under enforce too.
// Its resolver, dialer and interface list are replaceable, so a test reaches no outside host.
package proxy

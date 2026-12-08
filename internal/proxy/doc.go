// Package proxy is the proxy through which a program under network.access proxy reaches the network.
// It serves CONNECT tunnels to the ports the caller allows and carries their bytes untouched, decrypting nothing.
// It resolves the tunnel's host itself and dials one address it has vetted:
// a global unicast address that is not the machine's own and lies inside none of its interfaces' on-link prefixes.
// It refuses every other request with 403.
// Each tunnel and refusal is an event, one JSON object per line, and a tunnel's close event counts its bytes both ways.
// Once an event cannot be written, the proxy closes the connection it concerns and refuses every later one.
// Its resolver, dialer and interface list are replaceable, so a test reaches no outside host.
package proxy

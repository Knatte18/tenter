// Package proxy is the proxy through which a program under network.access proxy reaches the network.
// It serves CONNECT tunnels to the ports the caller allows and carries their bytes untouched, decrypting nothing.
// An optional host list binds the names and addresses a CONNECT may name, matched before any lookup:
// under enforce it refuses a host the list does not match, and under log marks the tunnel's connect event.
// It resolves the tunnel's host itself and dials one address it has vetted:
// a global unicast address that is not the machine's own and lies inside none of its interfaces' on-link prefixes.
// It forwards a plain-HTTP request on a trusted route over TLS to the route's upstream, with the caller's credential.
// A route may read its credential from a JSON file at each request, so a login renewed there counts at once;
// a file it cannot read answers the request 502, and nothing is forwarded.
// Each route keeps its own upstream connections alive for its later requests, over HTTP/2 where the upstream offers it.
// It vets the address of each new connection as a tunnel's, and the proxy closes them all when it shuts down.
// A route refuses a request asking for an Upgrade, since it would forward the request as a plain one.
// The request must first match an allow pattern by its method and path, and its JSON body pass the route's selectors.
// A route that pins the program's own Authorization forwards it only when its token is one of the route's token files.
// Such a route may carry no credential of its own and add no header.
// The proxy reads those files at each request.
// A request reaches a route by its path's first segment on the TCP listener and by its Host on the unix listener.
// The package binds the unix listener under a flock, replacing a stale socket file.
// It refuses every other request with 403.
// Each tunnel, forwarded request and refusal is an event, one JSON object per line, with its bytes both ways.
// Every event of a start carries the start's random id, and the start's label where the caller set one.
// Once session_bytes is spent under enforce, the proxy refuses every request without an event of its own.
// A trusted route still forwards the requests it allows and records each with its bytes, and records its 502.
// Once an event cannot be written, the proxy closes every connection it holds, open tunnels included.
// It cancels the lookups, tunnel dials and forwarded requests in flight, and refuses every later connection.
// It counts every byte the program sends to untrusted hosts against the start's upload budgets.
// Refused requests' heads count too.
// The budgets bound bytes per host and per start, new host names, and bytes per daily key through a locked state file.
// Under log it writes a budget event for each budget passed and forwards; under enforce it refuses what would pass one.
// A budget left unset bounds nothing, under enforce too, and no trusted route has a budget.
// Its resolver, dialer, interface list and TLS roots are replaceable, so a test reaches no outside host.
package proxy

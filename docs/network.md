# Network, proxy and events

The `network` section of [the grants file](grants-file.md#format) sets what the program reaches over the network.

## The network section

- `access` is `none` or `proxy`.
  While the `namespaces` [layer](running.md#layers-and-requirements) is enforced,
  either way the program runs in a network namespace of its own that holds `lo` alone,
  so it reaches no host directly, the machine's own services on loopback included.
  - `none` gives it nothing more.
  - `proxy` gives it [the proxy](#the-proxy) the `proxy` section sets up, its one way out of the namespace.
- `local_tcp` is `deny` or `allow`.
  - `deny` adds Landlock's TCP layer: the program binds no TCP port and connects to none, on `lo` included,
    but the proxy's port under `access: proxy`.
    A start without the `landlock` layer does not enforce it, and its `not enforced` line says so.
  - `allow` lets the program bind and connect TCP ports on its own `lo`, as a test server needs.
    The trade: such a start loses the Landlock TCP layer, and the namespace is its only network fence.
- `proxy` is required under `access: proxy` and refused under `access: none`:

  ```yaml
  network:
    access: proxy
    local_tcp: deny
    proxy:
      port: 3128
      unix_socket: ~/.local/state/tenter/proxy.sock
      events: ~/.local/state/tenter/events.jsonl
      untrusted:
        ports: [443]
        hosts: [github.com, '*.githubusercontent.com', proxy.golang.org]
        mode: enforce
        budgets: {host_bytes: 10000000, session_bytes: 50000000, new_hosts: 20, daily_bytes: 500000000}
        daily: {key: agent, state: ~/.local/state/tenter/daily.json}
      trusted:
        gh:
          upstream: github.com
          credential: {header: Authorization, file: ~/.config/tenter/github-token}
          headers: [Git-Protocol]
          allow: ["GET /Knatte18/**", "POST /Knatte18/*/git-upload-pack"]
        claude:
          upstream: api.anthropic.com
          credential: {header: X-Tenter-Route, file: ~/.config/tenter/route-marker}
          headers: [Authorization, anthropic-version, anthropic-beta]
          allow: ["POST /v1/messages"]
          deny_body: ["mcp_servers", "tools[].type=web_fetch*"]
          authorization_tokens:
            - {file: ~/.claude/.credentials.json, field: claudeAiOauth.accessToken}
  ```

  - `port`, required, is the TCP port the proxy listens on, on the program's `lo`,
    or on the host's in a start without the `namespaces` layer.
    A port below 1024 fails a start with namespaces, since the program's namespace grants no privileged port.
  - `unix_socket`, optional, is the path of the [unix listener](#trusted-routes) for the trusted routes,
    absolute or opening with `~`.
  - `events`, required, is the file the proxy appends its [events](#events) to, absolute or opening with `~`.
  - `untrusted.ports` lists the ports a `CONNECT` may name; without it the proxy opens no tunnel.
  - `untrusted.hosts`, optional, lists the hosts a `CONNECT` may name; see [the host list](#the-host-list).
  - `untrusted.mode`, required, is `log` or `enforce`; see [budgets](#budgets) and [the host list](#the-host-list).
  - `untrusted.budgets` sets any of `host_bytes`, `session_bytes`, `new_hosts` and `daily_bytes`.
  - `untrusted.daily` is required with `daily_bytes` and refused without it:
    `key` names the count starts share, and `state`, absolute or opening with `~`, is the file it is kept in.
  - `trusted` maps each [trusted route](#trusted-routes)'s name to the route.
    A name is letters, digits, `.`, `_` and `-`, opening with a letter or digit.

The grants file also [refuses](grants-file.md#refusals) some placements of the events, state, lock and token files.

## The proxy

Under `access: proxy`, the program's environment gets `HTTP_PROXY`, `HTTPS_PROXY`, `http_proxy` and `https_proxy`
set to `http://127.0.0.1:<port>`, and `NO_PROXY` and `no_proxy` set to `127.0.0.1,localhost,::1`,
over any value `env.keep` keeps.
The listener closes when tenter exits for any reason.

On its port the proxy serves `CONNECT host:port` and the plain-HTTP requests of the [trusted routes](#trusted-routes),
and refuses every other request with 403, an absolute-form plain-HTTP request included.
An unreadable or malformed request, and a `CONNECT` naming no host and port, get 400.
For a `CONNECT` it:

1. refuses with 403 a port outside `untrusted.ports`;
2. under `enforce`, refuses with 403 a host [the host list](#the-host-list) does not match;
3. resolves the host itself, so the program needs no DNS of its own;
4. dials the first resolved address it accepts, the one it checked,
   and refuses with 403 a host none of whose addresses it accepts;
5. answers 200 and carries the bytes both ways untouched, decrypting nothing.

It accepts a global unicast address alone.
It refuses loopback, private, shared, link-local and cloud metadata, unique local, multicast, reserved and unspecified
addresses, and the other IANA special-purpose ranges.
It unmaps an IPv4-mapped IPv6 address first, and judges a NAT64 or 6to4 address by the IPv4 address it embeds.
It also refuses each address of the machine's own interfaces,
and each address inside those interfaces' on-link prefixes.
A failed lookup or dial answers 502.

### The host list

Without `untrusted.hosts`, a `CONNECT` may name any host whose address the proxy accepts.
With it, the proxy matches the host the `CONNECT` names against the list before any lookup,
and the address checks above still run after it.
The list binds the untrusted tunnels alone; a trusted route reaches its own `upstream` whatever the list holds.
An entry is one of:

- a host name, such as `github.com`, which matches that name alone;
- `*.` and a host name, such as `'*.githubusercontent.com'` (quoted, since YAML opens an alias with `*`),
  which matches the names below it and not the name itself, so `githubusercontent.com` is listed on its own;
- an IP address, which matches that address alone, an IPv4-mapped IPv6 form included.

Names match in any case and ignore one trailing dot.
A `CONNECT` naming an IP address passes only when that address is listed,
since an address bypasses every name: no name entry matches it.
An empty list, `hosts: []`, matches no host.
The grants file's load refuses a `hosts` key with no value, such as one whose every entry is commented out.
The grants file's load refuses an entry that is none of these, an address with a zone such as `%eth0` included.

The list follows `untrusted.mode`, as the budgets do:

- Under `enforce`, a `CONNECT` the list does not match is refused with 403 and a `refused` event.
  Its line and headers count against `session_bytes`, as every refused request's do,
  and against no host's budget and not against `new_hosts`.
- Under `log`, it passes, and its `connect` event carries `"would_refuse": true`.
  Use it to gather the hosts a program reaches, with `tenter events --kind connect`, before enforcing a list.

## Trusted routes

A trusted route forwards plain HTTP from the program to `https://<upstream><path>`,
so the program reaches the host under the caller's credential without ever holding it.
A route lets through only the methods, paths, headers and bodies the caller allows.
Those guards are the route's alone:
an untrusted tunnel to the same host, where the ports allow one, passes without them.

| Key | Meaning |
| --- | --- |
| `upstream`, required | the host name the route forwards to, on port 443 |
| `credential.header`, required unless the route sets `authorization_tokens` and no credential | the request header the proxy sets to the credential |
| `credential.file`, required unless the route sets `authorization_tokens` and no credential | the file holding the credential, absolute or opening with `~` or a [placeholder](grants-file.md#placeholders); without `field` it is read once at start and trimmed of its final newline |
| `credential.field` | the path of the JSON string member holding the credential, nested member names joined by `.`, read at each request; see [a login renewed outside the start](#a-login-renewed-outside-the-start) |
| `credential.scheme`, only with `credential.field` | an HTTP token, such as `Bearer`, that opens the header's value, one space before the credential |
| `headers` | request headers the route forwards beside the standard ones |
| `allow`, required | `METHOD /path` patterns, of which a request must match one; `*` matches within one path segment and `**` across segments |
| `deny_body` | selectors that refuse a JSON body one of them matches |
| `authorization_tokens` | the files holding the tokens the program's own `Authorization` may carry; see [the program's own `Authorization`](#the-programs-own-authorization) |

A request reaches a route two ways:

- On the proxy's port, as `http://127.0.0.1:<port>/<route>/<path>`.
  The path's first segment names the route, and the proxy forwards the rest of the path.
  git reaches it through `url.<base>.insteadOf`, and a client with a base URL setting through that setting.
- On the unix listener at `unix_socket`, as a request whose `Host` header names the route's `upstream`,
  such as gh sends over its `http_unix_socket`.
  A file that sets `unix_socket` may not hold two routes naming one `upstream`.

The proxy refuses every other request with 403 and a `refused` event, a `CONNECT` on the unix listener included,
but for the 400 of an unreadable or malformed one.
Before it forwards a request it:

1. collapses each run of slashes in the path to one,
   and refuses an encoded slash or dot, a `.` or `..` segment and a malformed escape;
2. refuses with 403 a request asking for a protocol upgrade, such as a websocket, by an `Upgrade` header;
3. refuses a method and path no `allow` pattern matches;
4. with `authorization_tokens` set, refuses a request whose `Authorization` carries no token of the listed files;
5. with `credential.field` set, reads the credential, and answers 502 when it cannot, forwarding nothing;
6. with `deny_body` set, reads the body whole, up to 16 MiB (16777216 bytes),
   and refuses a body over that size, one that is not empty and not JSON,
   one nesting objects and arrays deeper than 10000 levels,
   one naming a member of an object twice, and one a selector matches;
7. forwards `Content-Type`, `Content-Encoding`, `Accept`, `User-Agent` and the route's `headers`,
   and the body with its length and transfer encoding (one read under `deny_body` with its length alone),
   and drops every other header the program sent;
8. sets the credential header to the credential, over any value the program sent.

A route with `authorization_tokens` may leave out `credential`:
it then sets no header, and tenter reads and protects no credential file for it.
A route with neither `credential` nor `authorization_tokens` refuses the load.

The query string is forwarded unchanged and is not matched.
Each route keeps its upstream connections open and reuses them for its later requests,
over HTTP/2 where the upstream offers it through ALPN.
No connection serves two routes, and one left idle for 30 seconds closes.
For each new connection the proxy dials one address it has vetted as for a `CONNECT`,
and verifies the upstream's certificate against the system roots.
It closes every upstream connection when it stops.
It never follows a redirect: a 3xx answer reaches the program unchanged.
It streams the answer back as it arrives and closes the program's connection after it.
A failed lookup, dial or TLS handshake, and an upstream with no address the proxy may dial, answer 502.
Each request is a `request` event with its bytes both ways; no trusted route has a budget.

A `deny_body` selector is member names joined by `.`, each optionally followed by `[]`, once per array level,
to descend into every element,
then optionally `=` and a value pattern in which `*` matches any characters.
`mcp_servers` refuses a body whose top-level object holds that member, whatever its value;
`tools[].type=web_fetch*` refuses one in which an element of `tools` has a `type` opening with `web_fetch`.
A value pattern matches a string by its content and a number, boolean or `null` by its JSON text.

### A login renewed outside the start

With `credential.field` set, the proxy reads `credential.file` as JSON at each request
and sets the header to the string member at that path, after `credential.scheme` and one space where that is set:

```yaml
claude:
  upstream: api.anthropic.com
  credential: {header: Authorization, file: ~/.claude-login/.credentials.json, field: claudeAiOauth.accessToken, scheme: Bearer}
  headers: [anthropic-version, anthropic-beta]
  allow: ["POST /v1/messages"]
```

A login another process renews, by rewriting the file or by replacing it with a rename,
counts at the next request without a restart.
A file the proxy cannot read, one that is not JSON and one holding no string at the field
answer the request 502 with a `refused` event naming the route and why, and nothing is forwarded.
No event holds the credential.
A file whose path does not resolve at the start fails the start with 125;
tenter reads the file at the path its links resolve to at the start, as it reads a
[token file](#the-programs-own-authorization).

The program never holds the login:
the grants file [refuses](grants-file.md#protected-files) a grant that reaches a credential file with any access,
and the header the route sets replaces any value the program sends.
A file outside every grant is no read-only path, so a host process that replaces it ends no start.
A program that reads a login file of its own, as Claude Code does, gets a stand-in the caller writes before the start,
holding no real token and an expiry far enough ahead that the program never refreshes it.
Claude Code reads its login from `.credentials.json` in the directory `CLAUDE_CONFIG_DIR` names, which its grants cover,
so the real login lies outside that directory.

## The program's own Authorization

A route that lists `Authorization` under `headers` forwards the credential the program sends.
Without `authorization_tokens` it forwards any credential, an attacker's included:
no trusted route has a budget,
so a program holding a foreign key can send local files in bulk to an account another reads,
and the events show only ordinary requests to the trusted host.
`authorization_tokens` pins the credentials such a route forwards, each entry naming a file that holds one token:

| Key | Meaning |
| --- | --- |
| `file`, required | the file holding the token, absolute or opening with `~` or a [placeholder](grants-file.md#placeholders) |
| `field` | the path of the JSON string member holding the token, nested member names joined by `.`; without it the token is the whole file, trimmed of the white space around it |

With the list set, the proxy forwards a request only when it carries one `Authorization` header
(a scheme, one space and a token) whose token equals one a listed file holds.
It reads the files at each request,
so a token the caller's login refreshes counts at the next request without a restart.
It refuses every other request with 403 and a `refused` event naming the route; no event holds a token.
A file it cannot read, one that is not JSON under `field` or one that holds no token
refuses every request on the route, and the event says why.
A listed file whose path does not resolve at the start fails the start with 125.
tenter reads each file at the path its links resolve to at the start,
so a link the program replaces later changes nothing.
A login that relinks the path instead of rewriting the file it resolves to needs a restart for its new token to count.

Claude Code keeps its login in `.credentials.json` in the directory `CLAUDE_CONFIG_DIR` names, or else in `~/.claude`;
its access token sits at the field `claudeAiOauth.accessToken`.
A caller that runs several logins names the file of the login each start uses.

The list needs `Authorization` under `headers` and a `credential.header` other than `Authorization`.
tenter refuses a start where a grant covers a listed file with `write` or its directory with `socket`,
and no [read-only path](grants-file.md#read-only-paths) covers the file,
so the program cannot put a token of its own there.

### The unix listener's socket

The unix listener is a socket file of mode 0700, so only the caller's uid may connect to it;
grant the program `connect` on it.

- tenter binds it holding an exclusive `flock` on `<unix_socket>.lock`.
- It removes a socket file at the path whose connect is refused, as one a killed start leaves,
  and refuses the start when a socket there accepts a connect or the path holds a file that is no socket.
- tenter removes the socket file when its proxy stops;
  a start refused before tenter tries to start its child leaves the file for the next start to replace.

## Budgets

The proxy counts every byte the program sends to an untrusted host:
the `CONNECT` request's line and headers, and every byte the program writes into the tunnel.
Bytes received are logged in `close` and `request` events and never budgeted.

A request's line and headers count against `session_bytes` whether or not its tunnel opens,
and against the host's budgets once its port is among `untrusted.ports`.
Every request the proxy refuses, a refused port and a non-`CONNECT` request included,
counts its line and headers against `session_bytes`, but one a trusted route answers 502.

| Budget | Bounds |
| --- | --- |
| `host_bytes` | the bytes sent to one host name per start |
| `session_bytes` | the bytes sent per start across untrusted hosts |
| `new_hosts` | the distinct host names a start names in a `CONNECT` to an allowed port, a name the proxy then refuses included; names are case-folded, and a name counts before the proxy resolves it |
| `daily_bytes` | the bytes sent per UTC day across every start under the same `daily.key` |

A budget left unset is unlimited, so under `enforce` it bounds nothing on its axis.
A budget of `0` allows nothing.

Under `mode: log` the proxy counts, forwards every byte,
and writes one `budget` event marked `"enforced": false` the first time an amount passes each budget:
once per host for `host_bytes`, and once per day for `daily_bytes`.
Use it to set figures from measured traffic before enforcing them.

Under `mode: enforce` the proxy forwards no write that would pass a budget,
and writes one `budget` event as it runs out.

- A write past `host_bytes` closes its tunnel, and later tunnels to that host are refused.
- A write past `session_bytes` or `daily_bytes` closes its tunnel, and every later untrusted tunnel is refused,
  under `daily_bytes` for the rest of that UTC day.
- A new host name past `new_hosts` is refused before any lookup,
  so a start's host names hold at most `new_hosts` names of 253 characters, inside `session_bytes`.
- Once `session_bytes` is spent, the proxy answers a later 400 or 403 without an event of its own,
  a trusted route's included, which bounds what refusals add to the events file.
  A trusted route's allowed requests are still forwarded and recorded, and its 502 still writes a `refused` event.

Under `log`, or with `session_bytes` unset, each refused request writes its own event.

The daily count lives in the `daily.state` file: each key's bytes for the current UTC day, as JSON.
An empty file counts as no spending, and a new UTC day starts the count again.
Each update replaces the file whole by a rename, holding an exclusive `flock` on `<state>.lock`.
A state file that does not parse refuses every untrusted tunnel of the start, with a `refused` event.

A start reserves the daily budget in leases of 1 MiB (1048576 bytes), each of one UTC day,
spends from its lease, and gives the unspent rest back when it exits;
giving back a lease of a past day changes nothing.

- Under `enforce` a lease is never more than the day's remainder, so the day's spending never passes `daily_bytes`.
  A start may be refused while another holds unspent lease,
  and a start killed before it gives its lease back leaves that lease counted as spent.
- Under `log` a lease is not capped and the count passes `daily_bytes` when traffic does;
  the `daily_bytes` event counts the unspent leases of running starts, so it may come up to a lease early per start.

## Events

Each event is one JSON object on one line, written in one write, with `time` (RFC 3339, UTC),
`start` (a random id every event of one start shares), `label` (the start's label, where it has one),
`event`, and the event's own fields:

| `event` | Fields |
| --- | --- |
| `start` | `access`, `mode`, `ports` |
| `connect` | `conn`, `host`, `port`, `address`, `route` (`untrusted`), and `would_refuse` (`true`) under `log` for a host [the host list](#the-host-list) does not match |
| `close` | `conn`, `bytes_out`, `bytes_in`, `duration_ms` |
| `request` | `conn`, `route` (the trusted route's name), `method`, `path` (as forwarded), `status`, `bytes_out`, `bytes_in`, `duration_ms` |
| `budget` | `conn`, `budget`, `limit`, `amount` (the count the bytes would reach), `enforced`, and `host` for `host_bytes` and `new_hosts` |
| `refused` | `conn`, `target`, `reason`; [few](#budgets) once `session_bytes` is spent under `enforce` |
| `end` | `status`, the status tenter exits with, 125 for a forbidden path or git check finding met after the program ends included |

A start's label is the text its caller gives with `tenter run --label <text>`,
so starts that share one events file, such as those of several callers on one policy, can be told apart.
A start without `--label` writes no `label` field.
A label holds at most 256 bytes of UTF-8 and no control character, a line break and a tab included;
any other `--label`, an empty one included, is a usage error.
A [nested start](nested-starts.md#network) writes no events, and no label passes to it from the outer start.

`conn` numbers the connections of one start, tying a tunnel's `connect` to its `close`.
`bytes_out` counts every byte the program sent: the `CONNECT` request's line and headers and every byte it wrote
into the tunnel, or a trusted request's line, headers and body.
`bytes_in` counts the bytes the upstream sent back, and for a trusted request every byte of the answer the proxy wrote.

When an event cannot be written:

- The proxy closes every connection it holds, open tunnels included, and cancels the forwarded requests in flight.
- It refuses every later connection, and the `close` and `request` events of the connections it closes are lost.
- Once the proxy serves the program, tenter then ends the start and exits 125 with a line naming the failed write;
  a start that fails before that exits 125 with its own failure's line.
- The `end` event is the exception: it is written last, and a failure to write it changes no exit status
  and prints no line.

### Reading an events file

`tenter events` prints an events file readably:

```sh
tenter events [--kind <kind>]... [--host <host>]... [--from <time>] [--to <time>] [--summary] <file>
```

It prints one line per event, in file order: its `time`, `start` and `event`,
then its own fields as `name=value` in the order of the table above, and any others, `label` among them, by name.
A string that is empty or holds a space, a quote, an `=` or a character that does not print is quoted.

The filters combine, and each one given must pass an event:

- `--kind` passes the events of a kind, once per kind, such as `--kind refused --kind budget`.
- `--host` passes the events that name a host, once per host:
  a `connect`'s or a `budget`'s `host`, or the host of a `refused` request's `target`.
  It also passes every event of the same start that shares such an event's `conn`, such as its tunnel's `close`.
  A host is a name, matched in any case, or `*.<suffix>`,
  which matches the names below the suffix and not the suffix itself.
- `--from` and `--to` pass the events from and to a time, both included.
  Each is an RFC 3339 time, such as `2026-12-13T09:00:00Z`, or a duration back from now, such as `2h`.

`--summary` prints, in place of the events, one row per host of the events the filters pass:
its tunnels, the bytes up and down their `close` events count, and the refused requests that name it.

- A `close` counts under the host its connection's `connect` names anywhere in the file,
  so a window that leaves the `connect` out still counts the bytes.
- A trusted route's `request` events count as its connections, with their bytes, under the row `route <name>`:
  an event names the route and not its upstream.
- A refused request that names no host counts under `(no host)`, and `--host` does not pass it.
  Among them are a trusted route's refusals, whose `target` is a path, and a request for a path no route serves.

A line that is no JSON event is printed with its number when no filter is given.
An event of a kind the proxy does not write is printed marked `(unknown kind)`, but any `--kind` drops it.
Either way the verb goes on, and its output ends with a line counting both.
A usage error or a file the verb cannot read exits 125 with one line.

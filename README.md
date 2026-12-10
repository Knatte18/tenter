# tenter

tenter confines a process tree on Linux with Landlock, in user, network and PID namespaces of its own.
It starts the program it was given under a ruleset built from the caller's list of grants,
with the environment variables the caller keeps and the network the caller allows,
so the program and every process it starts stay inside what the grants allow.
The program reaches the network through a proxy tenter runs outside the restriction, or not at all.
The proxy records every connection in a file the caller names, and holds what the program uploads to budgets.
It reaches the caller's trusted hosts only through routes that add TLS and the caller's credential
and let through only the methods, paths, headers and bodies the caller allows.

The caller's grants file is the only source of what a program may reach:
tenter ships no grant list of its own and allows nothing the file does not list.

[docs/overview.md](docs/overview.md) maps the packages, the steps that start a restricted program,
what the restriction confines and how tenter is tested.

## Go package

Go code imports `github.com/Knatte18/tenter/tenter`, the module's public package for checking a policy,
beside `github.com/Knatte18/tenter/cli`, its public package for [mounting the command](#mounting-the-command).
The types of `tenter` are aliases for the implementation's under `internal/`, split by area:
`landlock` checks the kernel and applies the restriction, `grants` loads and resolves a grants file,
`contract` states a ruleset and a network policy as a plain contract, `proxy` serves the proxy and writes its events,
and `beneath` opens paths without following links.
The `tenter` command's code lives in `cli/` and its `main` in `cmd/tenter`.

A Go caller can check a policy before it starts tenter:
`LoadPolicy` loads and checks a grants file, and `CheckEnv` and `CheckNetwork` check sections the caller builds itself.
`ProtectedFiles` lists the files of a policy the program must not write or remove,
such as the grants file and the events file, or must not open at all, such as a lock file or a credential file;
`CheckProtectedFiles` refuses a grant that reaches one.
`ReadCredential` reads a trusted route's credential file as tenter does.
`NewBudgetCounter` and `NewDailyCounter` count a proxy's uploads against the [budgets](#budgets).
`Restrict` and `RestrictWithTCPFence` restrict the calling process, but neither confines the network:
the namespaces come only from a confined child's start,
a Go host starts one only by executing `cli.Command`, and no lower-level start is exported.
`ContractOf` states the network reach of the policy it is given, which holds only for a start through `tenter run`.

### Mounting the command

`cli.Command` answers a fresh `tenter` command, which a host mounts with Cobra's `AddCommand`,
as lym mounts it as `lym tenter`.
The command's verbs and roles return a `*cli.ExitError` for every exit status other than 0.
`cli.ExitStatus` answers the status of an error the command returned,
and 125 for one that is no `*cli.ExitError`, such as one a host's own code returns
or one Cobra returns itself, as for a completion request with no argument.

A host must:

- exit with the status of a `*cli.ExitError` from the subtree and print nothing more,
  in every process the subtree runs in, the hidden roles included;
- exit only from its own `main`, once the command returns;
- keep its package initialisers and the `main` code before and after `Execute` out of the tenter subtree,
  which runs in the role processes before the restriction;
- keep its `cobra.OnInitialize` and `cobra.OnFinalize` functions out of that subtree too,
  and under `cobra.EnableTraverseRunHooks` its persistent hooks;
- hand its arguments to `Execute` unchanged, since a role takes the arguments after its name unparsed;
- declare root persistent flags that act on their own, such as lym's `--json`, on its own commands instead of its root,
  or accept what they do in the tenter subtree;
- for lym, leave `lym tenter` unwrapped by its outermost wrap.

## Releases

`tenter.Version` names the version a build is.
On main it holds the next release's version with `-dev`, such as `0.2.0-dev`.
A release commit sets it to the release's version without the leading `v`, such as `0.2.0`,
and the tag `v0.2.0` is set on that commit.
The commit after it sets the next `-dev` version.

## Requirements

- Linux on amd64 or arm64, with Landlock ABI 9 or later (Linux 7.1 or later).
- The kernel setting `dev.tty.legacy_tiocsti` at `0`, set as root with `sysctl dev.tty.legacy_tiocsti=0`.
- Unprivileged user namespaces allowed: `kernel.unprivileged_userns_clone` at `1` where the kernel has it,
  `user.max_user_namespaces` above `0`, and on Ubuntu `kernel.apparmor_restrict_unprivileged_userns` at `0`.

## Running a program

```sh
tenter run --grants <file> -- <program> [<args>]
```

`--grants` is required: without it tenter starts nothing.
`--grants=<file>` works too, and `-h` and `--help` print the help.
A single-dash `-grants` is refused as a flag error.
`lym tenter run ...`, or any other host's mount, runs the same command with its own path, such as `lym tenter`, in its lines.
tenter takes these steps in order:

1. It checks that the kernel supports Landlock ABI 9 and that `dev.tty.legacy_tiocsti` reads `0`.
   A setting it cannot read counts as not `0`.
2. It loads the grants file.
   Under `network.access: proxy` it opens the events file, creating it with mode 0600 when it is missing.
   Under a daily budget it also creates the state file and its lock file `<state>.lock` with mode 0600 where missing.
   With `proxy.unix_socket` set it binds the [unix listener](#trusted-routes) there.
3. It resolves the grants on the machine, with `~` standing for the home directory `$HOME` names,
   so a grant on a file or socket step 2 created resolves.
   It refuses a grant that covers the grants file, the events file, the daily state file or a route's token file
   with `write` or `socket`,
   and one that covers the daily lock file, the unix socket's lock file or a credential file with any access.
   It then reads each trusted route's credential file.
4. It looks the program up on `PATH`.
5. It starts itself again as a child in new user, network and PID namespaces, and stays as the child's parent.
6. The child brings up `lo`, the one interface its network namespace holds.
   It refuses the start when it finds another.
   Under `access: proxy` it listens on the proxy's port on `lo` and hands the listening socket to tenter,
   which serves the [proxy](#the-proxy) on it, and on the unix listener, from outside the namespace until the child exits.
7. The child drops every capability, on every thread, by running its own binary again,
   and restricts itself to the grants:
   it closes every descriptor it inherited above standard error,
   applies the Landlock ruleset with the TCP layer the `network` section asks for and installs a seccomp filter.
8. The child starts the program with the environment the `env` section keeps,
   and stays as the PID namespace's first process until the program ends.

The program's exit status is tenter's, and every process the program starts stays under the same restriction.
No process can lift it.
When the program ends, the kernel ends every process left in its namespace,
a process that left the program's group or session included;
when tenter itself is killed, its child dies with it, and the namespace's processes with the child.

tenter forwards SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGUSR1, SIGUSR2, SIGWINCH, SIGCONT and SIGTSTP
to the program's process group, and sends the program no other signal.
When tenter's standard input is a terminal whose foreground group is tenter's,
the program's group takes the terminal's foreground.
The keys the terminal turns into signals, such as Ctrl-C, then reach the program alone.
When the program then stops, tenter takes the foreground back and stops too, as the shell expects of a stopped job;
continuing tenter continues the program,
and continuing tenter in the foreground gives the program the foreground again.
When tenter starts as a background job on a terminal, the program never takes the terminal's foreground:
a program that reads the terminal stops, tenter does not stop with it,
and bringing tenter to the foreground does not hand the program the terminal,
so the program stays stopped until tenter is killed with SIGKILL.

### Exit statuses

When tenter itself fails, it prints one line on standard error and exits with the status below.
The line opens with the command's name: `tenter:` standalone, and the mounted path, such as `lym tenter:`, under a host.

| Status | Failure |
| --- | --- |
| 125 | a usage error such as a missing `--grants`, a refused kernel, a refused terminal setting, a bad grants file, no home directory, an events file tenter cannot open, a daily state or lock file tenter cannot create, a `unix_socket` tenter cannot bind, such as one another process serves or a path holding a file that is no socket, a grant that does not resolve, a grant that covers the grants file, the events file, the daily state file or a route's token file with `write` or `socket`, or the daily lock file, the unix socket's lock file or a credential file with any access, a credential file that cannot be read, is empty or holds a line break inside its credential, a route's token file whose path does not resolve, a refused namespace or `lo` that does not come up, a proxy port the child cannot listen on, a failed capability drop, or a refused restriction |
| 126 | a program that exists but cannot be run, such as a directory, a file without permission, or a program outside every `exec` grant |
| 127 | a program that does not exist, or a bare name with no executable match on `PATH` |

These follow coreutils `env`, but for a bare name whose only match on `PATH` is not executable:
tenter skips that match and exits 127, where `env` exits 126.

A refused namespace names the settings of the [requirements](#requirements) that cause it.

A program that a signal ends makes tenter's exit status 128 plus the signal's number, as a shell reports it.

## Grants file

A grants file is YAML with three top-level keys, each required:
`grants`, mapping each grant's name to the grant; `env`, the environment the program keeps; and `network`.

```yaml
grants:
  system-usr:
    kind: path
    path: /usr
    access: [exec]
  system-lib:
    kind: path
    path: /lib
    access: [exec]
  project:
    kind: path
    path: ~/src/project
    access: [read, write]
env:
  keep: [PATH, HOME, LANG, TERM]
network:
  access: none
  local_tcp: deny
```

The file lists everything the program reaches, the program itself and the libraries it loads included:
a program outside every `exec` grant does not start.

- `kind` is `path`, the one kind a grant has.
- `path` is absolute or opens with `~` for the home directory.
  A `*` in its last element matches files, such as `~/.ssh/*.pub`.
  A path that does not exist on the machine gets no rule.
- `access` lists some of:
  - `read`: read files and list directories;
  - `write`: every filesystem right but executing and connecting;
  - `exec`: read and execute;
  - `ioctl`: ioctl on devices;
  - `connect`: connect to unix sockets;
  - `socket`: create unix sockets and remove files in a directory, and nothing else there:
    no regular file, directory, symlink, fifo or device is created, and no file is read or written.
    Add `connect` to also connect to the sockets.
    On a single file `socket` grants nothing.

### `env`

The program's environment holds each name under `keep` that tenter's own environment sets, with its value.
It holds nothing else.
The process that starts the program holds the caller's whole environment,
and it makes itself undumpable, so the program cannot read that environment through `/proc`.
Names are exact, and a name tenter's environment does not set is skipped.
`env: {}` keeps no variable.

A kept name carries whatever the caller's environment holds, a token included; keeping it is the caller's choice.

### `network`

- `access` is `none` or `proxy`.
  Either way the program runs in a network namespace of its own that holds `lo` alone,
  so it reaches no host directly, the machine's own services on loopback included.
  - `none` gives it nothing more.
  - `proxy` gives it the proxy the `proxy` section sets up, its one way out of the namespace.
- `local_tcp` is `deny` or `allow`.
  - `deny` adds Landlock's TCP layer: the program binds no TCP port and connects to none, on `lo` included,
    but the proxy's port under `access: proxy`.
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

  - `port`, required, is the TCP port the proxy listens on, on the program's `lo`.
    A port below 1024 fails the start, since the program's namespace grants no privileged port.
  - `unix_socket`, optional, is the path of the [unix listener](#trusted-routes) for the trusted routes,
    absolute or opening with `~`.
  - `events`, required, is the file the proxy appends its [events](#events) to, absolute or opening with `~`.
  - `untrusted.ports` lists the ports a `CONNECT` may name; without it the proxy opens no tunnel.
  - `untrusted.mode`, required, is `log` or `enforce`; see [budgets](#budgets).
  - `untrusted.budgets` sets any of `host_bytes`, `session_bytes`, `new_hosts` and `daily_bytes`.
  - `untrusted.daily` is required with `daily_bytes` and refused without it:
    `key` names the count starts share, and `state`, absolute or opening with `~`, is the file it is kept in.
  - `trusted` maps each [trusted route](#trusted-routes)'s name to the route.
    A name is letters, digits, `.`, `_` and `-`, opening with a letter or digit.

### The proxy

Under `access: proxy`, the program's environment gets `HTTP_PROXY`, `HTTPS_PROXY`, `http_proxy` and `https_proxy`
set to `http://127.0.0.1:<port>`, and `NO_PROXY` and `no_proxy` set to `127.0.0.1,localhost,::1`,
over any value `env.keep` keeps.
tenter holds the only copy of the proxy's listening socket, so the listener closes when tenter exits for any reason.

On its port the proxy serves `CONNECT host:port` and the plain-HTTP requests of the [trusted routes](#trusted-routes),
and refuses every other request with 403, an absolute-form plain-HTTP request included.
For a `CONNECT` it:

1. refuses with 403 a port outside `untrusted.ports`;
2. resolves the host itself, so no DNS query leaves the program's namespace;
3. dials the first resolved address it accepts, so a second lookup cannot swap the address,
   and refuses with 403 a host none of whose addresses it accepts;
4. answers 200 and carries the bytes both ways untouched, decrypting nothing.

It accepts a global unicast address alone.
It refuses loopback, private, shared, link-local and cloud metadata, unique local, multicast, reserved and unspecified
addresses, and the other IANA special-purpose ranges.
It unmaps an IPv4-mapped IPv6 address first, and judges a NAT64 or 6to4 address by the IPv4 address it embeds.
It also refuses each address of the machine's own interfaces, and each address inside those interfaces' on-link prefixes.
A failed lookup or dial answers 502.

#### Trusted routes

A trusted route forwards plain HTTP from the program to `https://<upstream><path>`,
so the program reaches the host under the caller's credential without ever holding it:

| Key | Meaning |
| --- | --- |
| `upstream`, required | the host name the route forwards to, on port 443 |
| `credential.header`, required | the request header the proxy sets to the credential |
| `credential.file`, required | the file holding the credential, absolute or opening with `~`, read once at start and trimmed of its final newline |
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

The proxy refuses every other request with 403 and a `refused` event, a `CONNECT` on the unix listener included.
Before it forwards a request it:

1. collapses each run of slashes in the path to one,
   and refuses an encoded slash or dot, a `.` or `..` segment and a malformed escape;
2. refuses a method and path no `allow` pattern matches;
3. with `authorization_tokens` set, refuses a request whose `Authorization` carries no token of the listed files;
4. with `deny_body` set, reads the body whole, up to 16 MiB (16777216 bytes),
   and refuses a body over that size, one that is not JSON, one nesting objects and arrays deeper than 10000 levels,
   one naming a member of an object twice, and one a selector matches;
5. forwards `Content-Type`, `Content-Encoding`, `Accept`, `User-Agent` and the route's `headers`,
   and the body with its length and transfer encoding, and drops every other header the program sent;
6. sets the credential header to the credential, over any value the program sent.

The query string is forwarded unchanged and is not matched.
The proxy verifies the upstream's certificate against the system roots
and dials one address it has vetted as for a `CONNECT`.
It never follows a redirect: a 3xx answer reaches the program unchanged.
It streams the answer back as it arrives and closes the connection after it.
A failed lookup, dial or TLS handshake answers 502.
Each request is a `request` event with its bytes both ways; no trusted route has a budget.

A selector is member names joined by `.`, each followed by `[]` to descend into every element of an array,
then optionally `=` and a value pattern in which `*` matches any characters.
`mcp_servers` refuses a body whose top-level object holds that member, whatever its value;
`tools[].type=web_fetch*` refuses one in which an element of `tools` has a `type` opening with `web_fetch`.
A value pattern matches a string by its content and a number, boolean or `null` by its JSON text.

##### The program's own `Authorization`

A route that lists `Authorization` under `headers` forwards the credential the program sends.
Without `authorization_tokens` it forwards any credential, an attacker's included:
no trusted route has a budget, so a program holding a foreign key can send local files in bulk to an account another reads,
and the events show only ordinary requests to the trusted host.
`authorization_tokens` pins the credentials such a route forwards, each entry naming a file that holds one token:

| Key | Meaning |
| --- | --- |
| `file`, required | the file holding the token, absolute or opening with `~` |
| `field` | the path of the JSON string member holding the token, nested member names joined by `.`; without it the token is the whole file, trimmed of the white space around it |

With the list set, the proxy forwards a request only when it carries one `Authorization` header,
a scheme, one space and a token, whose token equals one a listed file holds.
It reads the files at each request, so a token the caller's login refreshes counts at the next request without a restart.
It refuses every other request with 403 and a `refused` event naming the route; no event holds a token.
A file it cannot read, one that is not JSON under `field` or one that holds no token refuses every request on the route,
and the event says why.
A listed file whose path does not resolve at the start fails the start with 125.
tenter reads each file at the path its links resolve to at the start, so a link the program replaces later changes nothing.
A login that relinks the path instead of rewriting the file it resolves to needs a restart for its new token to count.

Claude Code keeps its login in `.credentials.json` in the directory `CLAUDE_CONFIG_DIR` names, or else in `~/.claude`;
its access token sits at the field `claudeAiOauth.accessToken`.
A caller that runs several logins names the file of the login each start uses.

The list needs `Authorization` under `headers` and a `credential.header` other than `Authorization`.
tenter refuses a start where a grant covers a listed file with `write` or its directory with `socket`,
so the program cannot put a token of its own there.

The unix listener is a socket file of mode 0700, so only the caller's uid may connect to it;
grant the program `connect` on it.
tenter binds it holding an exclusive `flock` on `<unix_socket>.lock`.
It removes a socket file at the path whose connect is refused, as one a killed start leaves,
and refuses the start when a socket there accepts a connect or the path holds a file that is no socket.
tenter removes the socket file when its proxy stops;
a start refused before its namespace starts leaves the file for the next start to replace.

#### Budgets

The proxy counts every byte the program sends to an untrusted host:
the `CONNECT` request's line and headers, and every byte the program writes into the tunnel.
A request's line and headers count against `session_bytes` whether or not its tunnel opens,
and against the host's budgets once its port is among `untrusted.ports`.
Every request the proxy refuses, a refused port and a non-`CONNECT` request included,
counts its line and headers against `session_bytes`.
Bytes received are logged in `close` and `request` events and never budgeted.

- `host_bytes` bounds the bytes sent to one host name per start.
- `session_bytes` bounds the bytes sent per start across untrusted hosts.
- `new_hosts` bounds the distinct host names a start names in a `CONNECT` to an allowed port,
  a name the proxy then refuses included.
  Names are case-folded, and a name counts before the proxy resolves it.
- `daily_bytes` bounds the bytes sent per UTC day across every start under the same `daily.key`.

A budget left unset is unlimited, so under `enforce` it bounds nothing on its axis.
A budget of `0` allows nothing.

Under `mode: log` the proxy counts, forwards every byte,
and writes one `budget` event marked `"enforced": false` the first time an amount passes each budget:
once per host for `host_bytes`, and once per day for `daily_bytes`.
Use it to set figures from measured traffic before enforcing them.

Under `mode: enforce` the proxy forwards no write that would pass a budget, and writes one `budget` event as it runs out.
A write past `host_bytes` closes its tunnel, and later tunnels to that host are refused.
A write past `session_bytes` or `daily_bytes` closes its tunnel, and every later untrusted tunnel is refused.
A new host name past `new_hosts` is refused before any lookup,
so a start's host names hold at most `new_hosts` names of 253 characters, inside `session_bytes`.
Once `session_bytes` is spent, the proxy refuses each later request without an event of its own,
which bounds the events file; under `log`, or with `session_bytes` unset, each refused request writes its own event.

The daily count lives in the `daily.state` file: each key's bytes for the current UTC day, as JSON.
An empty file counts as no spending, and a new UTC day starts the count again.
Each update replaces the file whole by a rename, holding an exclusive `flock` on `<state>.lock`.
A start reserves the daily budget in leases of 1 MiB (1048576 bytes), each of one UTC day,
spends from its lease, and gives the unspent rest back when it exits;
giving back a lease of a past day changes nothing.
Under `enforce` a lease is never more than the day's remainder, so the day's spending never passes `daily_bytes`.
A start may be refused while another holds unspent lease,
and a start killed before it gives its lease back leaves that lease counted as spent.
Under `log` a lease is not capped and the count passes `daily_bytes` when traffic does;
the `daily_bytes` event counts the unspent leases of running starts, so it may come up to a lease early per start.
A state file that does not parse refuses every untrusted tunnel of the start, with a `refused` event.

#### Events

Each event is one JSON object on one line, written in one write, with `time` (RFC 3339, UTC),
`start`, a random id every event of one start shares, `event`, and the event's own fields:

| `event` | Fields |
| --- | --- |
| `start` | `access`, `mode`, `ports` |
| `connect` | `conn`, `host`, `port`, `address`, `route` (`untrusted`) |
| `close` | `conn`, `bytes_out`, `bytes_in`, `duration_ms` |
| `request` | `conn`, `route` (the trusted route's name), `method`, `path` (as forwarded), `status`, `bytes_out`, `bytes_in`, `duration_ms` |
| `budget` | `conn`, `budget`, `limit`, `amount` (the count the bytes would reach), `enforced`, and `host` for `host_bytes` and `new_hosts` |
| `refused` | `conn`, `target`, `reason`; none once `session_bytes` is spent under `enforce` |
| `end` | `status`, tenter's exit status |

`conn` numbers the connections of one start, tying a tunnel's `connect` to its `close`.
`bytes_out` counts every byte the program sent: the `CONNECT` request's line and headers and every byte it wrote into the tunnel,
or a trusted request's line, headers and body.
`bytes_in` counts the bytes the upstream sent back, and for a trusted request every byte of the answer the proxy wrote.
When an event cannot be written, the proxy closes the connection it concerns and refuses every later one,
so no traffic goes unrecorded.
tenter sends no alert: tail the file.

### Refusals

tenter refuses with 125 a file that holds no grant, an unknown key at any level, more than one YAML document,
or a grant it cannot check, naming the grant.
It refuses a file without its `env` or `network` section, naming the section,
and one without `network.access` or `network.local_tcp`, naming the key.
It refuses a name under `env.keep` that is empty or holds `=`, and a value of `access` or `local_tcp` it does not take.
It refuses `proxy` under `access: none`, `access: proxy` without `proxy`, a `proxy` section without `port` or `events`,
a port outside 1 to 65535, and an `events` path neither absolute nor opening with `~`.
It refuses an `untrusted.mode` other than `log` or `enforce`, a missing one, and a negative budget.
It refuses `daily_bytes` without `daily`, `daily` without `daily_bytes`,
and a `daily` section without `key` or with a `state` path neither absolute nor opening with `~`.
It refuses a `unix_socket` path neither absolute nor opening with `~`,
and two trusted routes naming one `upstream`, case-folded, in a file that sets `unix_socket`.
It refuses a trusted route whose name holds another character than letters, digits, `.`, `_` and `-`,
one without `upstream`, `credential.header`, `credential.file` or `allow`, an `upstream` that is no host name,
a header name that is no HTTP token, a `credential.file` neither absolute nor opening with `~`,
an `allow` pattern that is not a method, one space and a path opening with `/`, and a malformed selector.
It refuses `authorization_tokens` on a route without `Authorization` under `headers`
or with `Authorization` as `credential.header`,
an entry without `file` or with a `file` neither absolute nor opening with `~`, and a `field` holding an empty member name.

It refuses with 125 a start where a grant covers the grants file, the events file, the daily state file
or a route's token file with `write` or `socket`:
the grant's path, with every link resolved, is the file or a directory above it for `write`,
and a directory above it for `socket`.
The program could otherwise widen its next start's policy, erase its record or its spending, or plant a token;
`socket` lets it remove the file.
A grant that only reads such a file is allowed.
It refuses a grant that covers the daily lock file `<state>.lock`, the unix socket's lock file `<unix_socket>.lock`
or a trusted route's credential file with any access.
A process that opens a lock file can hold its `flock` forever, whatever mode it opened it with,
and stall every start under the key or on the socket's path;
a process that reads a credential file holds the credential.

## What the restriction leaves open

**The machine's `/proc`.**
No mount namespace comes in, so `/proc`, reachable through a grant, stays the host's.
`/proc/self` names the calling process, but a pid from `getpid` or `$$` names another process's entry there,
and a tool that lists `/proc`, such as `ps`, shows the host's pids.

**The caller's terminal.**
The program holds it on its standard descriptors, or opens it through a grant on `/dev/tty`.
Such a grant's `ioctl` access reaches every terminal ioctl.
Landlock gates no ioctl on a descriptor opened before the restriction, and the seccomp filter allows ioctl.

The terminal check closes one use of that channel: TIOCSTI,
which pushes input into the caller's shell to run unconfined once tenter exits.
With `dev.tty.legacy_tiocsti` at `0`, the kernel refuses TIOCSTI to a process without `CAP_SYS_ADMIN`.
tenter checks the setting whether or not a standard descriptor is a terminal,
since a grant on `/dev/tty` reaches the controlling terminal either way.
Three uses stay open:

- A caller running tenter with `CAP_SYS_ADMIN`, such as root, keeps TIOCSTI open,
  since the kernel's refusal exempts that capability.
- A process the program starts can make its group the terminal's foreground group with TIOCSPGRP,
  and so read what the caller types while it runs.
  Neither Landlock nor the seccomp filter gates the call.
- What the program writes to the terminal reaches the terminal emulator.
  The emulator's replies to query sequences arrive as the terminal's input.

Run a program you do not trust on a terminal of its own, such as a pane of a terminal multiplexer,
rather than on your shell's terminal.

## The caller's duties

tenter confines the program's files, environment and network; these stay the caller's to close:

- Channels outside the network.
  Whatever the caller relays from the program, such as its output to a chat service, a less confined process,
  an issue tracker or a pull request body, leaves through the caller and not through tenter.
- Writing inside and running outside.
  A file the program writes under a granted path, such as `.git/config`, `.git/hooks`, `.envrc`,
  an editor's tasks or a Makefile, runs unconfined once a process on the host acts on it.
  Run git on the host with hooks off and `core.hooksPath` pinned.
- Which start gets which policy.
  tenter knows none of the caller's roles; the caller hands each start the file it should get.
- What `env.keep` passes on, since a kept token goes to the program with its value.
- Watching the events file, since tenter sends no alert.
- No hard link or bind mount that shows the grants file, the events file, the daily state or lock file,
  the unix socket's lock file, a credential file or a token file under another path inside a granted directory.
- Pinning every route that forwards the program's own `Authorization` with `authorization_tokens`.
- Setting each budget the caller wants bounded, since an unset budget bounds nothing.
- Who reaches the unix listener.
  Any process of the caller's uid that reaches the socket file reaches the trusted routes under the caller's credential,
  another start granted `connect` on it included.
  Grant `connect` on it only to the start it belongs to, and keep it in a directory no other user can enter.
- What a trusted upstream does with what it accepts.
  A feature of the upstream that sends data elsewhere, such as a server-side fetch or a write to a public repository,
  stays open unless the route's patterns and selectors keep it out.
  A credential the upstream takes in the query string is not fit for a route.
- Checking each client against its route.
  The routes are tested with a Go client: check Claude Code with an `http://` `ANTHROPIC_BASE_URL`,
  and gh over its `http_unix_socket`, before relying on them.

## License

tenter is licensed under the Apache License 2.0 (`Apache-2.0`); [LICENSE](LICENSE) holds its full text.

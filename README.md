# tenter

tenter confines a process tree on Linux with Landlock, in user, network and PID namespaces of its own.
It starts the program it was given under a ruleset built from the caller's list of grants,
with the environment variables the caller keeps and the network the caller allows,
so the program and every process it starts stay inside what the grants allow.
The program reaches the network through a proxy tenter runs outside the restriction, or not at all,
and the proxy records every connection in a file the caller names.

The caller's grants file is the only source of what a program may reach:
tenter ships no grant list of its own and allows nothing the file does not list.

[docs/overview.md](docs/overview.md) maps the packages, the steps that start a restricted program,
what the restriction confines and how tenter is tested.

## Go package

Go code imports tenter as `github.com/Knatte18/tenter/tenter`, the module's one public package.
Its types are aliases for the implementation's under `internal/`, split by area:
`landlock` checks the kernel and applies the restriction, `grants` loads and resolves a grants file,
`contract` states a ruleset and a network policy as a plain contract, `proxy` serves the proxy and writes its events,
and `beneath` opens paths without following links.
The `tenter` command lives in `cmd/tenter`.

A Go caller can check a policy before it starts tenter:
`LoadPolicy` loads and checks a grants file, and `CheckEnv` and `CheckNetwork` check sections the caller builds itself.
`CheckProtectedFiles` refuses a grant that lets the program write the grants file or the events file.
`Restrict` and `RestrictWithTCPFence` restrict the calling process, but neither confines the network:
the namespaces come from `tenter run` alone, and starting a confined child from Go is not exported.
`ContractOf` states the network reach of the policy it is given, which holds only for a start through `tenter run`.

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
tenter takes these steps in order:

1. It checks that the kernel supports Landlock ABI 9 and that `dev.tty.legacy_tiocsti` reads `0`.
   A setting it cannot read counts as not `0`.
2. It loads the grants file.
   Under `network.access: proxy` it opens the events file, creating it with mode 0600 when it is missing.
3. It resolves the grants on the machine, with `~` standing for the home directory `$HOME` names.
   It refuses a grant that covers the grants file or the events file with `write`.
4. It looks the program up on `PATH`.
5. It starts itself again as a child in new user, network and PID namespaces, and stays as the child's parent.
6. The child brings up `lo`, the one interface its network namespace holds.
   It refuses the start when it finds another.
   Under `access: proxy` it listens on the proxy's port on `lo` and hands the listening socket to tenter,
   which serves the [proxy](#the-proxy) on it from outside the namespace until the child exits.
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

When tenter itself fails, it prints one line opening `tenter:` on standard error and exits with:

| Status | Failure |
| --- | --- |
| 125 | a usage error such as a missing `--grants`, a refused kernel, a refused terminal setting, a bad grants file, no home directory, an events file tenter cannot open, a grant that does not resolve, a grant that covers the grants file or the events file with `write`, a refused namespace or `lo` that does not come up, a proxy port the child cannot listen on, a failed capability drop, or a refused restriction |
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
  - `connect`: connect to unix sockets.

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
      events: ~/.local/state/tenter/events.jsonl
      untrusted:
        ports: [443]
  ```

  - `port`, required, is the TCP port the proxy listens on, on the program's `lo`.
    A port below 1024 fails the start, since the program's namespace grants no privileged port.
  - `events`, required, is the file the proxy appends its [events](#events) to, absolute or opening with `~`.
  - `untrusted.ports` lists the ports a `CONNECT` may name; without it the proxy opens no tunnel.

### The proxy

Under `access: proxy`, the program's environment gets `HTTP_PROXY`, `HTTPS_PROXY`, `http_proxy` and `https_proxy`
set to `http://127.0.0.1:<port>`, and `NO_PROXY` and `no_proxy` set to `127.0.0.1,localhost,::1`,
over any value `env.keep` keeps.
tenter holds the only copy of the proxy's listening socket, so the listener closes when tenter exits for any reason.

The proxy serves `CONNECT host:port` alone,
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

This tenter holds the traffic to no budget: the `close` events show what the program sent.

#### Events

Each event is one JSON object on one line, written in one write, with `time` (RFC 3339, UTC),
`start`, a random id every event of one start shares, `event`, and the event's own fields:

| `event` | Fields |
| --- | --- |
| `start` | `access`, `ports` |
| `connect` | `conn`, `host`, `port`, `address`, `route` (`untrusted`) |
| `close` | `conn`, `bytes_out`, `bytes_in`, `duration_ms` |
| `refused` | `conn`, `target`, `reason` |
| `end` | `status`, tenter's exit status |

`conn` numbers the connections of one start, tying a tunnel's `connect` to its `close`.
`bytes_out` counts every byte the program sent: the `CONNECT` request's line and headers and every byte it wrote into the tunnel.
`bytes_in` counts the bytes the upstream sent back.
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

It refuses with 125 a start where a grant covers the grants file or the events file with `write`:
the grant's path, with every link resolved, is the file or a directory above it.
The program could otherwise widen its next start's policy, or erase its record.
A grant that only reads such a file is allowed.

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
- No hard link or bind mount that shows the grants file or the events file under another path inside a granted directory.

## License

tenter is licensed under the Apache License 2.0 (`Apache-2.0`); [LICENSE](LICENSE) holds its full text.

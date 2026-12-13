# Prior art: tools that confine what tenter confines

This report names the existing tools that confine a local process, a coding agent above all, the way tenter does.
It compares each with tenter as the code stands at version `0.2.0-dev`,
and ends with what tenter does better, what others do better, whether tenter should use go-landlock,
and ideas worth borrowing.
Facts about other tools come from their own docs and source, read on 2026-12-08, and each cites its source.
A fact the sources did not settle is marked unconfirmed.
Star counts are rough and only show the order of a project's reach.

## tenter, the baseline

What tenter does today, from its code, [the README](../../README.md), [limits](../limits.md)
and [overview](../overview.md):

- **Mechanism.** One Go binary, no setuid and no helper programs.
  It starts the program in new user, mount, network and PID namespaces,
  drops every capability, and applies a Landlock ruleset and a seccomp filter on every thread
  (`internal/landlock/restrict_linux.go`, `cmd/tenter/supervise_linux.go`).
  Its mount namespace holds the host's tree and `/proc`, with the caller's read-only paths mounted read-only,
  so the program sees the host's files as far as its grants reach.
  Where the machine lacks Landlock or the namespaces, a start whose approval shows it goes on without them;
  what follows holds with every layer enforced.
- **Filesystem.** Allow-only Landlock rules from the caller's grants file:
  `read`, `write`, `exec`, `ioctl` and `connect`.
  The ruleset handles every Landlock ABI 9 filesystem right, fixed, so behaviour is the same on every kernel from ABI 9.
  Pathname unix sockets need a `connect` grant (`LANDLOCK_ACCESS_FS_RESOLVE_UNIX`);
  abstract unix sockets and signals are scoped to the restriction.
  Landlock cannot deny a path beneath an allowed one, so a writable grant on a project makes `.git/hooks` writable too,
  unless a `read_only` path covers it.
  tenter refuses a grant that writes its own grants, events or daily state file.
- **Network.** While the namespaces are enforced, the network namespace holds `lo` alone.
  Under `local_tcp: deny`, Landlock's TCP layer also refuses every bind and every connect but to the proxy's port.
  Under `access: proxy`, a proxy in the unconfined parent serves `CONNECT` alone,
  resolves the host itself, dials only a vetted global unicast address that is not the machine's own or on-link,
  and carries bytes untouched (`internal/proxy/server.go`, `internal/proxy/vet.go`).
  It holds no host allow list: any public host on an allowed port is reachable, within the budgets.
- **Egress budgets and log.** The proxy counts every byte sent to a host against `host_bytes`, `session_bytes`,
  `new_hosts` and `daily_bytes`, the last shared across starts through a locked state file;
  `log` mode only records, `enforce` closes and refuses (`internal/proxy/budget.go`, `internal/proxy/daily.go`).
  Every tunnel, close, refusal and budget crossing is a JSON line in the caller's events file,
  and a failed event write refuses every later connection (`internal/proxy/events.go`).
- **Credentials.** None handled: a token reaches the program only if `env.keep` keeps it, with its value.
- **Environment.** Cleared; only the names `env.keep` lists pass, plus the proxy variables.
  The init that holds the caller's environment is undumpable.
- **seccomp.** A static filter that refuses foreign-ABI calls and `clone3`,
  kills a process that calls `prctl` with the confinement probe's option, which no kernel defines,
  and allows everything else,
  `io_uring_setup` and user-namespace creation included (`internal/landlock/restrict_filter_linux.go`).
- **Terminal.** Unless `dev.tty.legacy_tiocsti` is `0`, tenter starts with a `not enforced` line,
  or refuses under `required: true`.
- **Library or wrapper.** Both: the `tenter run` command, and the Go package `github.com/Knatte18/tenter/tenter`,
  which loads and checks a policy, states it as a plain contract (`ContractOf`) and restricts the calling process.
  Starting a confined child from Go is not exported.
- **Policy.** One YAML grants file with `grants`, `env`, `network` and an optional `read_only`;
  unknown keys are refused.
- **Kernel and platforms.** Linux on amd64 or arm64.
  Enforcing all the layers needs Linux 7.1 or later (Landlock ABI 9) and unprivileged user namespaces.
- **Maturity and license.** One early tag, `v0.1.0`, made before `tenter.Version` tracked releases;
  no users beyond its author; Apache-2.0.

## The tools

### Claude Code's sandbox (`sandbox-runtime`)

Anthropic's `srt`, the library Claude Code's sandbox runs on.
Sources: [repo](https://github.com/anthropics/sandbox-runtime),
[README](https://raw.githubusercontent.com/anthropics/sandbox-runtime/main/README.md),
[proxy doc](https://github.com/anthropics/sandbox-runtime/blob/main/docs/srt-proxy.md),
[Claude Code sandboxing docs](https://code.claude.com/docs/en/sandboxing).

- **Mechanism.** On Linux, bubblewrap with a separate network namespace,
  plus an optional seccomp filter that blocks unix sockets and creating user or mount namespaces
  (`src/sandbox/linux-sandbox-utils.ts`).
  On macOS, generated Seatbelt profiles; on Windows, an alpha with a dedicated account and a WFP filter.
  No Landlock.
- **Filesystem.** Reads allowed unless denied, writes denied unless allowed:
  `denyRead`, `allowRead`, `allowWrite`, `denyWrite`.
  A denied directory becomes an empty tmpfs.
  Claude Code keeps its settings, `.mcp.json`, shell startup files, `.gitconfig` and `.git/hooks` write-denied
  inside writable directories, which bind mounts allow and Landlock does not.
  `~/.ssh` stays readable by default.
- **Network.** Host-side HTTP and SOCKS5 proxies, reached from inside over bind-mounted unix sockets through `socat`.
  `allowedDomains` and `deniedDomains` take wildcards and ports; an ask callback can decide an unlisted host.
  The proxy refuses loopback, link-local, metadata and the host's own addresses for an allowed name.
  Violations are recorded; a plain connection log and any upload quota are unconfirmed, and only flow-control caps exist.
- **Credentials.** `credentials.envVars` and `credentials.files` take `deny` or `mask`;
  `mask` hands the command a sentinel the proxy swaps for the real value toward `injectHosts`,
  which needs the experimental `tlsTerminate`.
- **Environment.** Not cleared; Claude Code can scrub credentials from subprocesses.
- **Form and policy.** TypeScript library (`SandboxManager`) and `srt` CLI; JSON settings.
- **Platforms.** Needs bubblewrap, `socat`, `ripgrep` and Node 22.12; no kernel floor stated.
- **Maturity and license.** "Beta research preview", v0.0.83 (2026-11-13), about 7k stars, Apache-2.0.
- **Gaps named in its own docs.** Without seccomp, unix sockets are open;
  several `enableWeaker*` and `allow*` options widen the sandbox;
  Claude Code's own file tools, hooks and local MCP servers run outside it,
  and Claude Code leaves the sandbox off by default.
  This project does not use Claude Code's sandbox; it is covered as prior art.

### Codex CLI's Linux sandbox

Sources: [repo](https://github.com/openai/codex),
[`linux-sandbox` README](https://github.com/openai/codex/blob/main/codex-rs/linux-sandbox/README.md),
[`seccomp.rs`](https://github.com/openai/codex/blob/main/codex-rs/linux-sandbox/src/seccomp.rs),
[network proxy README](https://github.com/openai/codex/blob/main/codex-rs/network-proxy/README.md),
[security docs](https://learn.chatgpt.com/docs/agent-approvals-security).

- **Mechanism.** bubblewrap for mount, user, PID and network namespaces, plus seccomp
  that blocks network system calls, `io_uring` and `AF_VSOCK`.
  Codex began on Landlock and seccomp in 2025 ([#763](https://github.com/openai/codex/pull/763),
  [#1086](https://github.com/openai/codex/pull/1086)) and made bubblewrap the default in March 2026
  ([#13996](https://github.com/openai/codex/pull/13996)).
  The crate README keeps Landlock only as a fallback, rejected for filesystem-restricted policies
  because it could not isolate unix sockets.
- **Filesystem.** Read-only root with writable roots bound over it;
  `.git`, `.codex` and, per the docs, `.agents` and `.aws` stay read-only inside them.
  Modes `read-only`, `workspace-write`, `danger-full-access`, with approval policies on top.
- **Network.** Off by default; when on, a managed proxy serves HTTP and SOCKS5,
  reached through an internal TCP-to-unix-socket bridge.
  Domain `allow` and `deny` rules, deny winning; local and private addresses refused,
  with the DNS-rebinding check called best-effort in the docs.
  HTTPS MITM hooks can strip auth headers. No byte limits or connection-log format found.
- **Environment.** `shell_environment_policy` with `inherit` (`all` by default), `exclude`, `set` and `include_only`.
- **Form and policy.** A helper binary inside the Rust CLI, not a library; TOML config with permission profiles.
- **Platforms.** Linux with user namespaces, a vendored `bwrap` as fallback; macOS Seatbelt; Windows its own.
- **Maturity and license.** Very active (several releases a day, `rust-v0.174.0` on 2026-12-04), about 137k stars,
  Apache-2.0.

### landrun

Sources: [repo](https://github.com/Zouuup/landrun),
[README](https://raw.githubusercontent.com/Zouuup/landrun/main/README.md),
[`sandbox.go`](https://raw.githubusercontent.com/Zouuup/landrun/main/internal/sandbox/sandbox.go),
[`runner.go`](https://raw.githubusercontent.com/Zouuup/landrun/main/internal/exec/runner.go).

- **Mechanism.** Landlock alone, through go-landlock v0.11.2 with `BestEffort()`; no namespaces, no seccomp.
- **Filesystem.** `--ro`, `--rox`, `--rw`, `--rwx`, `--unix` flags.
- **Network.** Landlock port rules: `--connect-tcp`, `--bind-tcp`, and UDP from ABI 10.
  No host or address filter, no proxy, no log of connections.
- **Environment.** Cleared; `--env` passes a name or sets a value.
- **Logging.** Flags for the Landlock audit records of ABI 7.
- **Form and policy.** CLI, flags only; it `exec`s the program in place.
- **Platforms.** Linux 5.13 for files, 6.7 for TCP rules, 7.2 for UDP rules;
  an explicit option the kernel cannot enforce is refused unless `--best-effort` is given.
- **Maturity and license.** v0.2.0 (2026-11-21), about 2.4k stars, MIT.

### go-landlock

Sources: [repo](https://github.com/landlock-lsm/go-landlock),
[package docs](https://pkg.go.dev/github.com/landlock-lsm/go-landlock/landlock),
[`restrict.go`](https://raw.githubusercontent.com/landlock-lsm/go-landlock/main/landlock/restrict.go),
[`landlock/syscall`](https://raw.githubusercontent.com/landlock-lsm/go-landlock/main/landlock/syscall/landlock.go),
[`go.mod`](https://raw.githubusercontent.com/landlock-lsm/go-landlock/main/go.mod).

- **What it is.** A Go library, not a wrapper: config values `landlock.V1` to `V11`, `BestEffort()` to step down
  on older kernels, and `RestrictPaths`, `RestrictNet`, `RestrictScoped` and `Restrict`.
  Rules `RODirs`, `RWDirs`, `ROFiles`, `RWFiles`, `PathAccess`, with `IgnoreIfMissing`, `WithRefer`, `WithIoctlDev`
  and `WithResolveUnix`; `BindTCP`, `ConnectTCP`, and UDP rules from V10;
  scopes for signals and abstract sockets; the ABI 7 logging flags and the V10 quiet flags.
  `NewRulesetFD` builds a ruleset without applying it.
- **Threads and `no_new_privs`.** From ABI 8 it restricts every thread with `LANDLOCK_RESTRICT_SELF_TSYNC`,
  as tenter does; below ABI 8 it runs the calls on every thread through libcap's `psx`.
  It sets `no_new_privs` itself, through the kernel flag from ABI 11.
  The docs warn that under cgo, on ABI below 8, threads not made by `pthread_create` may escape.
- **No seccomp, no namespaces, no environment handling.**
- **Dependencies.** `golang.org/x/sys` and `kernel.org/pub/linux/libs/security/libcap/psx`.
- **Maturity and license.** Pre-1.0, v0.11.2 (2026-11-10), about ten releases in ten months,
  almost every commit by one author, about 380 stars, MIT.

### bubblewrap

Sources: [repo](https://github.com/containers/bubblewrap),
[README](https://raw.githubusercontent.com/containers/bubblewrap/main/README.md),
[man page source](https://raw.githubusercontent.com/containers/bubblewrap/main/bwrap.xml),
[NEWS](https://raw.githubusercontent.com/containers/bubblewrap/main/NEWS.md).

- **Mechanism.** Always a new mount namespace over a tmpfs root; user, PID, IPC, UTS, net and cgroup namespaces
  by flag; `no_new_privs`; seccomp from a compiled BPF program the caller passes; capability drops.
  No Landlock. Runs unprivileged on user namespaces; its setuid mode is gone.
- **Filesystem.** Only what the caller binds in: `--ro-bind`, `--bind`, `--tmpfs`, `--chmod`.
  A read-only bind over a writable one hides or freezes a subpath.
- **Network.** `--unshare-net` leaves loopback alone; no filtering, proxy or logging.
- **Environment.** `--clearenv`, `--setenv`.
- **Form and policy.** CLI flags; the README says the protection is entirely what the arguments make it,
  so it is a building block: srt, Codex and Flatpak build policy over it.
- **Platforms.** Linux; no stated kernel floor.
- **Maturity and license.** v0.13.1 (2026-10-14), about 9.8k stars, LGPL-2.1-or-later.
  NEWS records a setuid-mode CVE (CVE-2026-41163) and a symlink escape during setup fixed with `openat2`.
  The README warns that `--new-session` is needed against `TIOCSTI`.

### firejail

Sources: [repo](https://github.com/netblue30/firejail),
[man page source](https://raw.githubusercontent.com/netblue30/firejail/master/src/man/firejail.1.in),
[CVE-2022-31214](https://nvd.nist.gov/vuln/detail/CVE-2022-31214).

- **Mechanism.** A setuid binary with namespaces, seccomp, capabilities, AppArmor and SELinux,
  and an experimental Landlock option (ABI 1 only), which its man page calls an extra layer.
- **Filesystem.** `--whitelist`, `--blacklist`, `--read-only`, `--private-*`, and per-application profiles.
- **Network.** `--net=none`, bridged or macvlan interfaces, `--netfilter` IP and port rules,
  `--nettrace` and `--dnstrace`; no host allow list or proxy.
- **Environment.** `--env` and `--rmenv`; no clear-all found.
- **Limits.** `--rlimit-*` and cgroups.
- **Platforms.** Linux 3.x and later.
- **Maturity and license.** 0.9.82.2 (2026-11-03), about 7.8k stars, GPL-2.0.
  Being setuid, a bug can give root, as CVE-2022-31214 in `--join` did;
  its man page advises letting only trusted users run it.

### nsjail

Sources: [repo](https://github.com/google/nsjail),
[README](https://raw.githubusercontent.com/google/nsjail/master/README.md),
[`config.proto`](https://raw.githubusercontent.com/google/nsjail/master/config.proto).

- **Mechanism.** Every namespace kind, the time namespace included; seccomp policies in Kafel;
  `chroot` or `pivot_root`; no Landlock.
- **Filesystem.** Read-only and read-write binds, tmpfs, a private `/proc`.
- **Network.** A new network namespace by default; macvlan as root, or `pasta` for user-space networking;
  no filtering or proxy.
- **Environment.** Set through `envar` in the config.
- **Limits.** rlimits, cgroup v1 and v2 limits, and a wall-time limit.
- **Form and policy.** CLI with a protobuf text config.
- **Maturity and license.** 3.6 (2026-03-18), about 4.2k stars, Apache-2.0, "not an official Google product".

### minijail

Sources: [GitHub mirror](https://github.com/google/minijail),
[`minijail0.1`](https://raw.githubusercontent.com/google/minijail/main/minijail0.1),
[README](https://raw.githubusercontent.com/google/minijail/main/README.md).

- **Mechanism.** A C library and the `minijail0` CLI: namespaces, seccomp policy files compiled to BPF,
  capabilities and Landlock (`--fs-path-rx`, `--fs-path-ro`, `--fs-path-rw`).
- **Filesystem.** chroot, pivot_root, binds, tmpfs, read-only `/proc`.
- **Network.** A new network namespace; no filtering.
- **Environment.** `--env-reset`, `--env-add`.
- **Limits.** rlimits.
- **Maturity and license.** Used in ChromeOS and Android; the mirror's last tag is from 2023, upstream unchecked;
  BSD-3-Clause.
  Its README says it is not designed for safely running malicious code.

### gVisor

Sources: [docs](https://gvisor.dev/docs/), [platforms](https://gvisor.dev/docs/architecture_guide/platforms/),
[filesystem](https://gvisor.dev/docs/user_guide/filesystem/),
[networking](https://gvisor.dev/docs/user_guide/networking/),
[install](https://gvisor.dev/docs/user_guide/install/), [repo](https://github.com/google/gvisor).

- **Mechanism.** A user-space kernel, the Sentry, answers the program's system calls itself,
  under a seccomp filter of its own; the default platform traps calls with seccomp (systrap).
  The program so never reaches most of the host kernel.
- **Filesystem.** An OCI bundle, files served through a Gofer, overlays in memory or on disk.
- **Network.** Its own user-space network stack, or none, or the host's;
  an experimental hook hands packets to an outside proxy, and a token bucket can bound the egress rate.
  No host allow list or connection log.
- **Form and policy.** The `runsc` OCI runtime; policy is the OCI `config.json`.
- **Platforms.** Linux 5.6 and later, amd64 and arm64; system-call-heavy work runs slower.
- **Maturity and license.** A CNCF sandbox project, releases weekly, about 20k stars, Apache-2.0.

### Other agent sandboxes

- **nono** ([repo](https://github.com/nolabs-ai/nono),
  [README](https://raw.githubusercontent.com/nolabs-ai/nono/main/README.md)):
  a single binary for Linux, macOS and WSL2 with JSON profiles,
  domain filtering with HTTP method and path rules, credentials injected by a proxy behind phantom tokens,
  and a signed, tamper-evident audit log.
  Its README does not name its kernel mechanism or kernel floor, so both are unconfirmed.
  v0.83.0 (2026-12-03), about 5k stars, Apache-2.0.
- **Greywall** ([repo](https://github.com/GreyhavenHQ/greywall)):
  bubblewrap, Landlock, seccomp and eBPF monitoring on Linux,
  Seatbelt on macOS; all traffic, DNS included, captured through tun2socks into a transparent proxy
  with a live allow and deny dashboard, a watch-only mode and a learning mode.
  v0.3.7, about 320 stars, Apache-2.0.
- **StrongDM Leash** ([repo](https://github.com/strongdm/leash)): the agent in a container,
  watched by a second container that logs each file access and connection and applies Cedar policy.
  How it watches is not stated. v1.1.7, about 600 stars, Apache-2.0.
- **Gemini CLI** ([sandbox docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/sandbox.md)):
  Docker or Podman, macOS Seatbelt with proxied profiles, gVisor, or LXC; no host allow list documented.

Not covered further: Docker's microVM sandboxes, Dagger's `container-use` and E2B,
since their docs gave too little on local confinement to compare.

## Comparison

| Tool | Mechanism | Filesystem | Network and egress | Egress log | Upload limits | Credentials | Env | Form | Kernel and platforms | License |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| tenter | Landlock ABI 9, seccomp, user, mount, net and PID namespaces; starts without a missing Landlock or namespaces once approved | allow-only grants, read-only paths inside them | `lo` only in its namespace, `CONNECT` proxy to vetted public addresses, no host list | JSON line per tunnel, close, refusal | per host, start, new hosts, day | none | cleared, keep list | CLI and Go package | Linux 7.1, amd64 and arm64 | Apache-2.0 |
| sandbox-runtime | bubblewrap, optional seccomp; Seatbelt | read open, write allow list, deny inside | HTTP and SOCKS5 proxies, domain allow and deny | violations only | none | deny or mask, proxy injects | not cleared | TS library and CLI | Linux, macOS, Windows alpha | Apache-2.0 |
| Codex CLI | bubblewrap, seccomp; Seatbelt | read-only root, writable roots, protected subpaths | proxy with domain rules, off by default | unconfirmed | none found | MITM header hooks | inherit all by default | helper in CLI | Linux, macOS, Windows | Apache-2.0 |
| landrun | Landlock | allow-only | TCP and UDP port rules | Landlock audit | none | none | cleared | CLI | Linux 5.13 | MIT |
| go-landlock | Landlock | allow-only | TCP and UDP port rules | Landlock audit flags | none | none | none | Go library | Linux 5.13 | MIT |
| bubblewrap | namespaces, seccomp by caller | bind mounts over tmpfs | namespace on or off | none | none | none | clear and set | CLI | Linux | LGPL-2.1+ |
| firejail | setuid, namespaces, seccomp, MAC, Landlock v1 | whitelist, blacklist, private | namespace, netfilter rules | traces | none | none | set and remove | CLI with profiles | Linux 3.x | GPL-2.0 |
| nsjail | namespaces, Kafel seccomp, cgroups | binds, private `/proc` | namespace, macvlan or pasta | none | none | none | set | CLI, protobuf config | Linux | Apache-2.0 |
| minijail | namespaces, seccomp, Landlock | binds, chroot | namespace | none | none | none | reset and add | C library and CLI | Linux, Android, ChromeOS | BSD-3-Clause |
| gVisor | user-space kernel | OCI rootfs, overlays | own stack, none or host | none | rate only | none | OCI | OCI runtime | Linux 5.6 | Apache-2.0 |
| nono | unconfirmed | profiles | proxy with domain and path rules | signed audit log | none found | proxy injection | per profile | CLI with FFI | Linux, macOS, WSL2 | Apache-2.0 |

## Conclusions

### Where tenter does better or is more flexible

- **Upload budgets.** No surveyed tool bounds what a program sends: not per host, per start, per new host or per day.
  gVisor's token bucket bounds rate alone.
  tenter's `log` mode, which measures before it enforces, has no counterpart either.
- **A complete, fail-closed connection record.** Every tunnel, close with bytes each way, refusal and budget crossing
  is a line in the caller's file, and a write that fails stops all later traffic.
  sandbox-runtime records violations, not traffic; nono's audit log is the nearest match.
- **Address vetting.** tenter dials only the address it vetted, so a second lookup cannot swap it,
  and judges NAT64 and 6to4 addresses by the IPv4 address inside them and refuses the machine's on-link prefixes.
  sandbox-runtime refuses loopback, link-local, metadata and own addresses;
  Codex calls its rebinding check best-effort.
- **Unix sockets without seccomp.** Landlock ABI 9 gates pathname sockets per grant and scopes abstract ones,
  which is the gap that made Codex drop Landlock and makes sandbox-runtime block unix sockets with seccomp.
- **Nothing to install, nothing setuid.** One Go binary; sandbox-runtime needs bubblewrap, `socat`, `ripgrep` and Node,
  and firejail runs setuid root.
- **A cleared environment by default,** where sandbox-runtime and Codex pass the caller's environment on.
- **The same behaviour on every kernel it runs on.** tenter refuses an old kernel instead of stepping down,
  where landrun's `--best-effort` and go-landlock's `BestEffort()` run with a weaker restriction.
- **Self-protection.** tenter refuses a grant that writes its own policy, events or daily state,
  so a start cannot widen the next start's policy or erase its record.
- **A Go package** that checks a policy before a start and states it as a plain contract; of the others,
  sandbox-runtime, go-landlock and minijail are libraries and nono has an FFI,
  but none states a policy back to the caller.

### Where an existing tool does better

- **Kernel floor.** tenter needs Linux 7.1; firejail runs on Linux 3.x, gVisor on 5.6 and landrun on 5.13,
  and bubblewrap and nsjail state none and need no Landlock.
  A machine on an older kernel cannot run tenter at all.
- **Platforms.** sandbox-runtime, Codex, nono and Gemini CLI also confine on macOS, and some on Windows.
- **A host allow list.** sandbox-runtime, Codex, nono and Greywall let only named domains out;
  tenter reaches any public host on an allowed port and bounds only the bytes.
- **Credential handling.** sandbox-runtime and nono keep a real token out of the sandbox and inject it at the proxy;
  tenter passes a token to the program or not at all.
- **Hiding paths.** bubblewrap, nsjail, Codex and sandbox-runtime use a mount namespace
  to give a private `/proc` and hide a directory.
  tenter's mounts only keep paths read-only, so it shows the host's `/proc` and hides nothing.
- **System-call surface.** gVisor keeps the program off most of the host kernel;
  Codex's seccomp refuses `io_uring` and `AF_VSOCK`, and sandbox-runtime's refuses new namespaces.
  tenter's filter allows all of these.
- **Non-HTTP egress.** sandbox-runtime offers SOCKS5, Codex transparent TCP and Greywall tun2socks;
  tenter's proxy serves `CONNECT` alone.
- **Resource limits.** nsjail, firejail and minijail set rlimits or cgroup limits; tenter sets none.
- **Maturity.** Every other tool here has a release history and users;
  tenter has one early tag and no users beyond its author.

### Should tenter use go-landlock in place of its own system calls?

Not now.
tenter's Landlock code is one file of system calls, `internal/landlock/restrict_linux.go`,
and its few constants missing from `golang.org/x/sys` are written out with the kernel header's values.

The gain of go-landlock:

- maintained constants and struct layouts for every ABI up to 11, kept in step with the kernel by the Landlock project;
- ready support for what tenter would add next: UDP rules (ABI 10), the kernel's own `no_new_privs` flag (ABI 11),
  and the audit and quiet flags;
- a wider user base testing the system-call layer.

The cost of go-landlock:

- a pre-1.0 API that changed across ten releases in ten months, with one main author;
- the `psx` dependency, which below ABI 8 replaces thread handling tenter does not need,
  since tenter applies no ruleset below ABI 9 and gets every thread through `LANDLOCK_RESTRICT_SELF_TSYNC` already;
- an API built around stepping down on old kernels, where tenter applies its whole ruleset or none;
- it does none of the rest of tenter's restriction, which stays tenter's own:
  closing inherited descriptors, the seccomp filter, the namespaces and the order the steps run in.

What tenter keeps by its own calls: a fixed set of handled rights, no dependency beyond `golang.org/x/sys`,
and an exact order of descriptor close, `no_new_privs`, ruleset and seccomp.
Revisit the choice when tenter moves past ABI 9 rights, such as UDP rules:
then go-landlock's maintained layouts outweigh its cost, pinned with `landlock.V10` or later and never `BestEffort()`.

### Ideas worth borrowing

- A host allow and deny list on the proxy, deny winning, beside the budgets (sandbox-runtime, Codex, nono).
- A private `/proc` through a mount namespace, closing the host-`/proc` gap [limits](../limits.md#what-the-restriction-leaves-open) names (bubblewrap, nsjail).
- Refuse `io_uring_setup`, `AF_VSOCK` sockets and new user or mount namespaces in the seccomp filter
  (Codex, sandbox-runtime).
- Refuse the `TIOCSTI` and `TIOCSPGRP` ioctls in the seccomp filter, or start the program in a new session,
  to close the terminal uses [limits](../limits.md#what-the-restriction-leaves-open) leaves open
  (bubblewrap's `--new-session`).
- Turn on Landlock's audit records for denied accesses, so a refusal is logged as the proxy's are (landrun, go-landlock).
- A learning mode that proposes grants from the accesses a run makes, as `log` mode does for budgets (Greywall).
- rlimits or cgroup limits on memory, processes and CPU time (nsjail, firejail).
- A SOCKS5 or transparent TCP path for clients that ignore HTTP proxy variables (sandbox-runtime, Codex).
- Credentials kept out of the program and injected at the proxy behind a placeholder token (sandbox-runtime, nono).

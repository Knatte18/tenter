# Sandlock as a reference for tenter

[Sandlock](https://github.com/multikernel/sandlock) is a sandbox for one process on Linux.
It is written in Rust, under Apache 2.0.
This study compares it with [the v3 design](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/OVERVIEW.md).

```yaml
status:   answered 2026-12-24
outcome:  not built on; what is borrowed is written into the v3 design
date:     2026-12-23
studied:  commit 34f3a7356139a1b54335aca3f695e5cc76ab5918, six commits after v0.9.3
method:   reading only; nothing was built or run
```

## Conclusion

**Do not build on it.** Its walls cannot express tenter's most important rule:
`.git` read-only inside a writable folder, in every worktree, also ones made later.
They can lock a `.git` folder that is listed, with `--chroot` and a read-only `--fs-mount`,
as [a later trial](comparison-trial.md#part-1-the-same-policy-in-each) of v0.9.3 shows.
Each such folder needs an argument of its own, and the `.git` file of a linked worktree cannot be locked so.
[Whether to build on it](#whether-to-build-on-it) gives the other reasons.

**Borrow**, as ideas and never as code. The costs are estimates in lines of Go, without tests.

| What | Why | Cost |
| --- | --- | --- |
| A fixed seccomp filter in the tent | The design has none, and it closes ways out that folders and network do not cover | 150 |
| An empty environment, with a list of what comes in | Variables carry logins past every wall | 30 |
| Closing inherited open files before the start | An open file from outside goes past every path rule | 10 |
| `allow` as method and path, matched exactly | It settles how a knob is written | 50 |
| Checking the request before the login is touched, and one parsed address for check and sending | A refused request never meets the login | 40, inside the proxy |
| Refusing a policy that opens the login file itself | One wide `read` line would undo the `login` door | 20 |
| A refusal that says which line to add | It gives much of what `learn` gives, without watching anything | 20, for network |
| The [list of attacks](#attacks-tenters-tests-should-cover) | Each one worked against a sandbox like this, or was reported to | tests only |

**Avoid:**

| What | Why |
| --- | --- |
| A program outside that judges each file access | Many of its security issues come from this |
| Denying by a fixed path | Renaming a folder above makes the denial stop working |
| Reading the login once, at the start | A renewed Claude login would never be picked up |
| Rules for paths with `*` and decoding | Four fixes to the matching so far, and tenter needs neither |
| Letting the client choose the port | A login can be sent to another program on the same machine |
| Letting through other login headers from the agent | The agent could use somebody else's account on an allowed address |

## How to read the sources

Each claim about sandlock ends with where it comes from:

- *code* means that the code at the studied commit shows it.
  Paths are below `crates/sandlock-core/src/` unless they start with `cli/`, which is `crates/sandlock-cli/src/`.
- *docs* means that only the documentation says so.
- *issue* or *PR* means that the text there says so.
  Where the code was also checked, both are named.
- A bare number in the attack tables is an issue.
  `test_sandbox.rs` lies in `crates/sandlock-core/tests/integration/`.

The files behind the claims were read, as were the security issues and the pull requests that fix them.
The titles of all 118 issues and 289 pull requests were read.
Some code was only skimmed, since tenter has no use for it:
copy-on-write, `chroot`, checkpoints, container images, and the Python, Go and C interfaces.

## How it limits files and network without `sudo`

A start does this in the child, and none of it takes `sudo` (*code*, `context.rs`, `confine_child`):

1. It gives up the right to gain new privileges (`NO_NEW_PRIVS`).
2. It turns on Landlock, a kernel feature where a process limits itself, with a list of folders it may read or write.
3. It turns on a seccomp filter, which refuses some system calls and sends others to a supervisor outside.
4. It waits until the supervisor is ready, closes inherited files, and starts the program.

It uses no AppArmor, and no namespace except when it is asked to show another user id (*code*, `context.rs`).
It needs Linux 6.12 (*docs*, `README.md`).
It stops if a protection is missing, unless told otherwise (*code*, `protection.rs`).

### Files

- **Landlock only adds.** It cannot deny a file inside a folder it has opened
  (*code*, comment in `landlock_policy.rs` line 126).
  Tenter's `.git` under `read` inside a writable hub is exactly that case.
- **`--fs-deny` is therefore done by the supervisor.**
  It opens files on behalf of the program, after comparing with a list of paths and file identities
  (*code*, `seccomp/notif.rs`, `seccomp/state.rs`).
- **The list holds full paths only.** A path is denied when it begins with one of them.
  There is no way to say "every `.git`" (*code*, `seccomp/state.rs`, `is_path_denied`).
- **A denied file can still be seen to exist.**
  Calls such as `stat` are not among those a denial covers (*code*, `seccomp/filter.rs`, `build_fs_denied_path_syscalls`).
  Tenter promises that what is not listed does not exist, so it needs an empty root and not only refusals.

**What suits tenter:** none of the file part.
An empty root with the listed folders in it, and AppArmor for the names, covers more with less code.
AppArmor judges in the kernel, at the moment of access, so there is no gap between check and use.

Landlock on top of that would mostly repeat the same limits. It is not worth its code now.

### Network

- Without network rules, Landlock refuses every TCP connection and the filter refuses UDP (*docs*, `docs/network.md`;
  *code*, `landlock_policy.rs`, `seccomp/filter.rs`).
- With rules, the supervisor makes each connection itself, after checking the address (*code*, `network/connect.rs`).
- Names are looked up once, at the start, and then only the IP addresses count
  (*code*, `network/rules.rs`, `resolve_hosts`).
  Any other site on the same IP address is then open too, and an address that moves stops working.
- A name covers only itself; `*.example.com` is not supported,
  since the host is looked up as it is written (*docs*, `docs/network.md`; *code*, `network/rules.rs`, `resolve_hosts`).

**What suits tenter:** none of it.
A tent with a network of its own, and the proxy as the only way out, needs no supervisor.
The proxy sees names, so `reddit.com` can also cover the addresses below it.

### The fixed filter

This is the part worth taking.
Sandlock refuses a list of system calls that ordinary programs are expected not to need;
for tenter that is an expectation until the trial below is done
(*code*, `sys/structs.rs`, `DEFAULT_BLOCKLIST_SYSCALLS`; `seccomp/filter.rs`, `arg_block`; `netlink/handlers.rs`):

- making new namespaces, mounting, and loading kernel modules or `bpf` programs
- `io_uring`, which can do file and network work without the filter seeing it
- the kernel's key store (`keyctl`)
- typing into the terminal the tent was started from (`TIOCSTI`, `TIOCLINUX`)
- unusual kinds of sockets
- changing how programs are loaded (`personality`), which can turn off address randomization (issue 10)

Terminal typing matters most: the agent would otherwise write a command that the user's own shell runs outside the tent.
The filter needs no supervisor for any of these, so tenter can load it once and forget it.
Sandlock checks the socket family in its supervisor (*code*, `netlink/handlers.rs`, `handle_socket`),
and only raw and some datagram sockets in the filter (*code*, `seccomp/filter.rs`, `arg_block`).
The family is a plain number in the call, so tenter's filter can check it directly.

Sandlock has a second, shorter list for its mode without a supervisor
(*code*, `sys/structs.rs`, `NO_SUPERVISOR_BLOCKLIST_SYSCALLS`).
It leaves `ptrace` open, so it is a reference for tenter's list too.
It also leaves calls such as `mount` and `keyctl` open, so tenter should not copy it whole.

Three details from its history are easy to get wrong:

- `clone3` hides its flags from the filter, so it must answer "not available", and programs then use `clone` (issue 240).
- The other instruction sets of the same processor have their own call numbers, and must be refused first (issue 282).
- `ptrace` is refused by sandlock (*code*, `sys/structs.rs`, `DEFAULT_BLOCKLIST_SYSCALLS`).
  A debugger inside the tent needs it, so tenter should leave it open:
  a tent that has its own processes can only reach those.

**Needs a trial:** load the proposed filter, then start Claude, let it run a command, and run `dotnet test`.
Write down every refused call, and whether the program went on.

## How it swaps in a login

A secret is loaded into the supervisor, from a variable, a file or an open descriptor.
A rule such as `POST api.example.com/v1/* bearer name` says which requests get it (*code*, `credential.rs`).
For each request, the proxy does this (*code*, `transparent_proxy/service.rs`, `handle`):

1. It finds one address for the request, and refuses it when the address line and the `Host` header disagree.
2. It checks that the address matches where the program really connected.
3. It checks method, address and path against the rules.
4. Only then does it put in the secret, replacing the header the program sent.
5. If the secret cannot be put in, it refuses the request instead of sending it without.

For encrypted traffic it makes a certificate of its own,
and puts it into the program's list of trusted ones (*docs*, `docs/network.md`).
Tenter avoids all of that for Claude, since `ANTHROPIC_BASE_URL` points Claude at the proxy.

### Would it work for a Claude login?

**No**, for a login that is renewed while the agent runs:

- The secret is read once, when the sandbox is set up (*code*, `sandbox/builder.rs` line 1209, `credential.rs`).
  The documentation says that a new value counts only from the next start (*docs*, `docs/sandbox-reference.md`).
- The whole file is taken as the secret (*code*, `credential.rs`, `load_secret`).
  Claude's file is JSON with several values.
- It gives the program no false login (*code*, `credential.rs`, first comment, which leaves it for later).

The design's way, where the proxy reads the file at each request, is the right one.
Two cases belong in its tests: the file is half written when it is read, and it is renewed between two requests.

### Holes to close in tenter's proxy

- **The port.** Sandlock remembers the IP address a program connected to, but not the port,
  and sends the request to the port the program wrote in `Host`.
  A program can so have the login sent to another port on an allowed address
  (issue 399, open; *code*, `transparent_proxy/service.rs` lines 23 and 259; a fix waits in PR 401).
  Tenter should send to the knob's `address` and port 443, and never to anything taken from the request.
- **The second request.** The remembered address is removed after the first request,
  and a missing one counts as approved (*code*, `transparent_proxy/service.rs`, `verify_host`).
  Later requests on the same connection are therefore not checked against it.
- **Other login headers.** Only the header the rule names is replaced (*code*, `credential.rs`, `set_header`).
  An agent that adds a second one, such as `x-api-key` with a stranger's key, gets it through.
  It can then store what it has read in the stranger's account, at an address that is allowed.
  Tenter should remove every login header it knows, and refuse a request that does not carry the false login.
- **The login file.** Sandlock refuses to start when a rule opens the file the secret lies in
  (*code*, `sandbox/builder.rs`).
  Tenter should do the same: `read: [~/.claude]` would otherwise show the real login.

## How its rules for requests are written and checked

A rule is `METHOD host/path`, and a path may end in `*` (*code*, `http.rs`, `HttpRule::parse`):

```text
POST api.openai.com/v1/*
```

- `*` alone means any method or any host.
- A refusal is checked before an allowance, and with at least one allowance everything else is refused.
- The path is decoded and tidied before it is compared, so `/a/../b` counts as `/b`.
- What follows `?` is not checked (*code*, `transparent_proxy/service.rs` line 190).

Two things to avoid:

- **Tidying has been hard to get right.**
  Each of these needed a fix: a slash at the end (PR 382), a dot after the host (PR 381),
  a cut-off `%` (PR 387) and an empty host (PR 388).
- **What is checked is not what is sent.**
  The tidied path is compared, but the original is sent on (*code*, `transparent_proxy/service.rs` lines 190 and 253).
  A server that reads the original differently may do something other than what was approved. No issue reports this.

### Proposal for a knob's `allow`

```yaml
knob:
  address: api.anthropic.com
  allow:   [POST /v1/messages]
  login:   ~/.claude/.credentials.json
```

- The method and path must be equal to a line, character for character. There is no `*`.
- What follows `?` is not part of the comparison, and is sent on unchanged.
- A path with `%`, `//` or a `.` or `..` part equals no line, so it needs no rule of its own.
- The port is always 443.

This is about 50 lines and one table test.
A `*` can come later if a real case needs it; taking it away again would break policies.

**Needs a trial:** which paths Claude uses.
Start Claude with a proxy that writes down method and path and lets everything through to the same address.
Then log in, chat, use a tool, make a long conversation shorter, and list the lines.

## How `sandlock learn` works

It runs the program with everything open and a supervisor that writes down what is used (*code*, `cli/learn.rs`):

| What | How it sees it |
| --- | --- |
| Files | The supervisor is told of each open, delete, rename, link and new folder |
| Programs and libraries | It reads the list of loaded files after each program start |
| Network | It is told of each connection, and writes down the IP address and port |
| Web requests | Its proxy writes down method, address and path; encrypted ones only with its own certificate |

Changes to files are kept aside and thrown away at the end, so a watched run changes nothing.
It writes a profile only when the program ends without an error, or at a time limit
(*code*, `cli/learn.rs`, `require_clean_exit` and the time limit branch).

What it teaches:

- **Do not merge files into folders by default.**
  An early plan opened a whole folder once four files in it were used.
  It was dropped, since it opened things nobody had used (issue 72).
- **Name the folders that must never be opened as a whole**, such as `/`, `~` and `~/.ssh`.
  When one is opened anyway, print what else came with it.
  Sandlock skips a write rule for `/` or `~/.ssh`,
  while the home folder only gets a warning for writes, with the list of what else came with it
  (*code*, `cli/learn.rs`, `classify_path`, `print_observed_vs_granted_diff`).
- **IP addresses are no use to tenter.** A pack needs names, so the names must come from the proxy.
- **It does not see questions about files**, such as whether one exists
  (*code*, `seccomp/filter.rs`, `policy_file_event_syscalls`).
  In a tent those answers change, since an unlisted file does not exist. Tenter's version must write them down too.
- **Watching can break the program.** Claude could not start commands under `learn` until a fix (issue 212).

### Proposal for `tenter learn`

1. **First, no watching.** When the proxy refuses an address, it prints the line that would open it.
   This is about 20 lines, and belongs in the proxy from the start.
2. **Then, if it is still missed, `strace`.**
   It is an ordinary program that sees every file question and needs no `sudo`.
   Tenter reads its output, and takes the addresses from its own proxy.
   The proxy then lets everything through and writes down the names.
   This is about 300 lines, and `strace` must be installed.
3. **Not a supervisor of its own.** In sandlock, many security issues come from it.

A missing file cannot be suggested in the same way as an address.
In an empty root it simply does not exist, so nobody is told that it was asked for.

**Needs a trial:** run `strace -f -e trace=%file,%process` on `dotnet test` outside a tent.
Compare its files with the `dotnet` pack, and see how much slower the run is.

## Attacks tenter's tests should cover

Most are closed in sandlock; the open ones are marked.
Tenter is built differently, so many should fail by themselves. A test shows that they do.

The list is a selection.
Closed security issues left out include these:

- 6, a leak of open files in sandlock's supervisor
- 9 and 174, in its Python interface and checkpoints
- 159, in copy-on-write
- 13, a report of 28 attacks whose details lie only in attached files;
  PR 25 took three hardenings from it and declined others

Two rules for all of them, from sandlock's own mistakes:

- **Each refusal needs a partner that succeeds.**
  A group of its tests passed although nothing was refused,
  for example by connecting to a port where nobody listened (PR 103).
- **When a check cannot be made, the answer is no.**
  An error or a time limit in the supervisor used to mean yes (PR 80).

### Files

| Attack | From | Expected in a tent |
| --- | --- | --- |
| Rename a folder above a protected one, then write through the new name | 398, open | `.git` is still read-only, and `./webshop/private` still closed |
| Make a hard link to a protected file, and use the link | 179 | The link is refused, for `.git/config` and `.env` |
| Use a hard link that was there before the start | `test_sandbox.rs` | A known limit, or refused; needs a trial |
| Make a symbolic link to a protected file, also through several links | 111, 112 | The target's rule counts |
| Reach a file through `/proc/self/root`, `/proc/self/fd` or `/proc/self/cwd` | 236 | The same rule as by the ordinary path |
| Swap a path between check and use, from another thread | 27, open, and 111 | Nothing to swap in the tent; test it against the git door |
| Use a file name that is not valid text, such as the byte `0xff` | PR 405, open | The same rule as for other names |
| Rename or move another file onto a protected one, or empty or delete it | `test_sandbox.rs` | Refused |
| Put a pipe where a program outside expects a file | 158, 249 | The git door does not hang |
| Name an open folder by a number with extra high bits set, so a checker outside reads another path than the kernel | 352 | Nothing outside judges the path; the rule holds |

**Needs a trial:** outside the tent, make a hard link in a writable folder to a file named `.env`
and to a file inside `.git`, each under another name.
Start a tent with the name rules loaded, and read and write both links from inside.

### Processes and the machine

| Attack | From | Expected in a tent |
| --- | --- | --- |
| Read about processes outside: command lines, variables, open files | 11, 246 | They do not exist |
| Make a new namespace, also with `clone3` | 240 | Refused |
| Use the processor's other sets of call numbers | 282 | Refused, or the program is stopped |
| Type into the terminal the tent was started from | *code*, `seccomp/filter.rs` | Refused |
| Leave a process running after the end, also with `setsid` | 251, 252 | It is stopped |
| Kill tenter hard, and see whether the agent lives on | 238 | It is stopped |
| Use a file that tenter had open at the start | PR 191 | It is closed |
| Read a variable from outside | 246 | It is not there |
| Read about the hardware and network through `/sys` | 261 | `/sys` does not exist unless listed |
| Turn off address randomization with `personality` | 10 | Refused by the fixed filter |

### Network and logins

| Attack | From | Expected in a tent |
| --- | --- | --- |
| Send the login to another port, through `Host` | 399, open | Sent to 443, or refused |
| Give one address in the request line and another in `Host`, or `allowed@other` | *code*, `transparent_proxy/service.rs` | Refused |
| Write an address another way: `0.0.0.0`, `::`, `::ffff:127.0.0.1`, or a dot at the end | 408, open; PR 151; PR 381 | Refused, or the same rule as the ordinary form |
| Read about the machine's network: addresses, routes, open ports | 12, 237 | Only the tent's own network |
| Reach a unix socket outside, also through a link, or one that has no file | 143, open; PR 95 | Only the one a `socket` door opened |
| Send a huge or cut-off message to a program outside | 8 | The proxy and the doors go on working |

### Cases sandlock does not have

These follow from tenter's own design:

- An allowed name leads to `127.0.0.1` or an address in the local network.
  The proxy runs outside, so it could reach the user's own services. It must check the IP address it then connects to.
- An agent sends a login of its own beside the false one, as described [above](#holes-to-close-in-tenters-proxy).
- Lym deletes a worktree and makes it again while the tent runs, or replaces a file such as `.env` with a new one.
  If a closed file or folder is hidden with a mount, that mount may go away with the old one.
  **Needs a trial:** hide a file and a folder in a tent, replace both from outside, and read them inside.

## Whether to build on it

**No.** The first two reasons are enough by themselves:

- **It cannot protect names.** `.git` and `_tenter` would still need AppArmor, and so the `sudo` step.
  Its main advantage, that it needs no `sudo`, is then gone.
- **Its denials do not hold when folders are renamed** (issue 398, open; *code*, `seccomp/state.rs`).
  Worktrees are renamed and moved all the time.
- **Without `chroot`, what is not listed is refused, not absent**, so `curl` would exist but not start
  (*code*, `landlock_policy.rs`).
  With `--chroot` and `--fs-mount`, a path that is neither in the new root nor mounted is absent
  (*code*, `chroot/dispatch.rs`, `read_and_resolve_existing`).
  The supervisor does this for each call, and `--no-supervisor` turns it off (*docs*, `docs/sandbox-reference.md`),
  so it brings back the part this report advises against.
- **It is large.** Its core's `src` folder is 71,000 lines of Rust, tests inside those files included,
  and its `tests` folder adds about 29,000, against a tool that is to stay small
  (*code*, `crates/sandlock-core`).
  `--no-supervisor` leaves only Landlock and a fixed filter
  (*code*, `context.rs`, `confine_child`; `sys/structs.rs`, `NO_SUPERVISOR_BLOCKLIST_SYSCALLS`).
  That mode has no address list, no `chroot` handling and no `/proc` view (*docs*, `docs/sandbox-reference.md`),
  so what remains is a part tenter can write itself in few lines.
- **It is another language.** From Go it is used through C and a library file that must be shipped too (*code*, `go/`).
- **It is young and moves fast**, with 1,494 commits since March 2026 (the git history at the studied commit),
  so following it would be steady work.

**Could tenter use only its proxy?** No.
It cannot be used from outside the library (*code*, `transparent_proxy/mod.rs`), and it lacks what tenter needs: names with addresses below them, a login read at each request, and a fixed port.

## Open points in the plan

| Open point in [plan.md](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/plan.md) | What sandlock shows |
| --- | --- |
| A policy for tests that run `git init`, with the real `.git` locked | No answer. It has no rules for names |
| Who renews the Claude login without lym | No answer. Renewal is left out on purpose (*docs*, `docs/sandbox-reference.md`) |
| Whether AppArmor can hide a name | No answer. It does not use AppArmor |
| How agents run the few lym commands they need | No answer, but one lesson: a program that acts for the agent is seen as itself, not as the agent (issue 311). A door's receiver must not trust who seems to be calling |
| How a filter is written, for a knob's `allow` | An answer: method and path, [as proposed above](#proposal-for-a-knobs-allow) |
| How a filter is written, for a command | No answer. It has only a function the user writes, that sees the arguments (*docs*, `docs/policy-fn.md`). It also shows why the git door is safer: the door gets its own copy of the arguments, which nobody can change afterwards |
| Whether the git door holds the remote's login, or the proxy swaps it | The proxy can: its rules can add a user name and password (*code*, `credential.rs`, `AuthShape::Basic`). That works only for remotes over `https`, and the proxy must open the encryption. Letting the door hold it is less code |
| Which environment variables come in, and whether a pack lists them | An answer, mostly by its mistake: it lets everything in unless `clean_env` is set (*code*, `child_env.rs`), and then removes only the variables the user has named as logins |

### Proposal for the environment

The tent starts with no variables. Tenter sets `HOME`, `USER`, `PATH`, `TERM` and `LANG`.
A pack or policy lists others by name, and may give a value:

```yaml
env: [EDITOR, DOTNET_CLI_TELEMETRY_OPTOUT=1]
```

A door sets its own, such as `ANTHROPIC_BASE_URL`.

Sandlock's documentation says that its clean start keeps five such variables (*docs*, `docs/sandbox-reference.md`),
while the code starts with none (*code*, `child_env.rs`). Tenter should print the result in `tenter show`.

## The first impressions, checked

| Impression | Result |
| --- | --- |
| Only fixed paths can be denied, not names | Right (*code*, `seccomp/state.rs`) |
| Renaming a folder above a denied one opens it | Right, and still so at the studied commit (issue 398; *code*, `seccomp/notif.rs`). A fix waits in PR 400: it refuses to rename any folder above a denied one, which would stop worktrees from being renamed |
| A login can be sent to another port | Right, and still so (issue 399; *code*, `transparent_proxy/service.rs`) |
| Each host must be listed | Right (*docs*, `docs/network.md`; *code*, `network/rules.rs`, `resolve_hosts`) |
| No git door and no packs | Right. A profile is one file and cannot be put together from others (*code*, `profile.rs`) |
| Large, with much tenter does not need | Right. Copy-on-write, `chroot`, checkpoints and images are 21,000 of the 71,000 lines |

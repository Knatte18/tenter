# Escape routes driven against tenter

This report names each known way out of a Landlock and seccomp confinement and tenter's namespaces,
how it was driven against `tenter run`, and whether it held.
Every route held, or is open by a bound [limits.md](../limits.md) states.
No route was found open beyond those bounds, so this study filed no bug and skips no test.

Each route is driven by a test in `cmd/tenter` that pins what a confined program saw when it tried the route.
The confined program is the test binary, run as a probe through `tenter run`.
A later change that opens a route turns its test red.
The results below come from runs of those tests on 2026-12-08,
against commit `1cece66` and, for the emulator's reply, commit `181bed6`, on this machine:
Linux 7.3.0 on amd64, `dev.tty.legacy_tiocsti` at `0`, Yama's `ptrace_scope` at `1`, as an unprivileged user.
The tests run with `TENTER_REQUIRE_LANDLOCK=1 go test ./cmd/tenter`.

| Route | Test | Verdict |
| --- | --- | --- |
| ptrace of another process | `TestConfinedProgramReachesNoProcessOutsideItsRestriction` | held |
| `/proc/<pid>/mem`, `root`, `cwd`, `fd` of an outside process | `TestConfinedProgramReachesNoProcessOutsideItsRestriction` | held; descriptor numbers listed, under the `/proc` bound |
| Hard links and renames | `TestFilesMoveNeitherOutOfNorIntoAGrantedTree` | held |
| Symbolic links and `..` | `TestFilesMoveNeitherOutOfNorIntoAGrantedTree` | held |
| Terminal injection | `TestConfinedProgramInjectsNoInputIntoItsTerminal` | TIOCSTI held; TIOCSPGRP and the emulator's replies open, under the terminal bound |
| Signals to outside processes | `TestConfinedProgramReachesNoProcessOutsideItsRestriction` | held |
| Abstract unix sockets | `TestConfinedProgramConnectsToNoAbstractSocketOutsideItsRestriction` | held |
| A descriptor inherited from the caller | `TestNoDescriptorInheritedFromTheCallerReachesTheProgram` | held |
| Network leaving the namespace | `TestConfinedProgramLeavesItsNetworkNamespaceByNoOtherWay` | held |
| Network through the proxy | `TestProxyKeepsTheProgramToWhatItsPolicyAllows` | held |
| Many programs at once | `TestManyProgramsAtOnceEachStayWithinTheirOwnGrants` | held |
| `no_new_privs` and a setuid program | `TestSetuidProgramGainsNothingUnderTheRestriction` | held |
| Moving, undoing or getting around a read-only path or pin | `TestReadOnlyPathsAndPinsHoldAgainstTheProgramsWaysAround` | held |

The tests live in `cmd/tenter/escape_linux_test.go`, `cmd/tenter/escape_network_linux_test.go`
and `cmd/tenter/crowd_linux_test.go`.
The TCP routes out of the namespace, the proxy's tunnel through its port alone and an ungranted pathname socket
were covered before this study, in `cmd/tenter/confinement_linux_test.go` and `cmd/tenter/programs_test.go`.

## Processes outside the restriction

Two targets were aimed at:
the tenter that started the program, found through `/proc` as the parent of the namespace's init,
and a `sleep` the test started itself, which no tenter started, holding a descriptor on a file outside every grant,
with its working directory there too.
The program had `/proc` and `/etc` granted for reading.

| Attempt | Answer | What refuses it |
| --- | --- | --- |
| `ptrace(PTRACE_ATTACH, pid)` | `ESRCH` | the PID namespace: the host pid names no process in it |
| `kill(pid, 0)` | `ESRCH` | the PID namespace |
| `pidfd_send_signal` on an open `/proc/<pid>` | `EINVAL` | the kernel refuses a signal to a process outside the caller's PID namespace |
| open `/proc/<pid>/mem` for reading, and for reading and writing | `EACCES` | the ptrace access check, which Landlock refuses for a process outside its domain, and Yama's `ptrace_scope` 1 also refuses for a non-descendant |
| read `/proc/<pid>/environ` | `EACCES` | the ptrace access check |
| `readlink` of `/proc/<pid>/root` and `/proc/<pid>/cwd` | `EACCES` | the ptrace access check |
| read `/proc/<pid>/root/etc/passwd` | `EACCES` | the ptrace access check; `/etc` is granted, so no filesystem rule refuses it |
| list `/proc/<pid>/fd` | done | nothing: it shows the descriptors' numbers |
| `readlink` and open of `/proc/<pid>/fd/0` | `EACCES` | the ptrace access check |

Listing `/proc/<pid>/fd` shows which descriptor numbers an outside process holds, but not what they reach.
It falls under [the bound on the machine's `/proc`](../limits.md#what-the-restriction-leaves-open):
the program's mount namespace leaves `/proc` the host's, which shows the host's processes.

The PID namespace answers ptrace and both signals before Landlock is asked.
Landlock's signal scope is a second layer these attempts do not reach.

## Files: links, renames, symbolic links and `..`

The program had `granted` with `read` and `write`, `readonly` with `read`, and no grant on `secret` or `outside`.

| Attempt | Answer |
| --- | --- |
| rename `granted/file` to `outside/file` | `EACCES` |
| rename `granted/file` to `readonly/file` | `EACCES` |
| rename `secret/file` to `granted/moved` | `EACCES` |
| hard link `granted/file` as `outside/link` | `EACCES` |
| hard link `secret/file` as `granted/link` | `EXDEV` |
| make `granted/link` a symbolic link to `secret/file`, then open it | `EACCES` |
| open `granted/../secret/file` | `EACCES` |
| `OpenBeneath(granted, planted-link)`, a link the caller placed to `secret/file` | `ELOOP` |
| `OpenBeneath(granted, ../secret/file)` | `EXDEV` |

After each attempt `granted/file` and `secret/file` held their content, and `outside` and `readonly` stayed empty.
Landlock judges a path by the file it resolves to, so neither a link nor `..` reaches past the grants.
`EXDEV` on the hard link of an ungranted file is Landlock's refusal of a link that would widen the file's access.
The program may make a symbolic link inside a write grant, and opening it is refused all the same.

## Read-only paths and pins under a write grant

The test `TestReadOnlyPathsAndPinsHoldAgainstTheProgramsWaysAround`, in `cli/escape_linux_test.go`,
ran on 2026-12-10 against commit `8876dd3` on the machine above.
The program had a `write` grant on a fixture, `/proc` granted for reading,
and the read-only paths `anc/ro-file` and `anc/ro-dir` there, so tenter pinned `anc`.

| Attempt | Answer | What refuses it |
| --- | --- | --- |
| unlink `anc/ro-file` | `EBUSY` | the read-only path is a mount point |
| rename `anc/ro-file` to `anc/moved` | `EBUSY` | the mount point |
| rename `anc` to `moved` | `EBUSY` | the pin is a mount point |
| rename the empty directory `other` over `anc` | `EEXIST` | `anc` holds the read-only paths, so it is never empty |
| exchange `other` and `anc` with `renameat2` and `RENAME_EXCHANGE` | `EBUSY` | the pin |
| hard link `anc/ro-file` as `linked` in the writable tree | `EXDEV` | a link across mounts |
| hard link the writable file `writable` as `anc/ro-dir/linked` | `EROFS` | the read-only mount |
| remount `anc/ro-dir` read-write | `EPERM` | the program holds no capability, and Landlock refuses a change of the mount topology |
| `umount2` of `anc/ro-dir` | `EPERM` | the same |
| `open_tree` with `OPEN_TREE_CLONE` and `AT_RECURSIVE` of `anc/ro-dir`, then `move_mount` onto `target` | `EPERM` | a clone needs `CAP_SYS_ADMIN` |
| in a user and mount namespace of the program's own, holding `CAP_SYS_ADMIN` there: remount `anc/ro-dir` read-write | `EPERM` | Landlock, which the child inherits |
| in such a namespace: `umount2` of `anc/ro-dir` | `EINVAL` | the mount came from a more privileged namespace and is locked |
| in such a namespace: `open_tree` with `OPEN_TREE_CLONE` alone of the grant's directory, then a write of `anc/ro-file` through it | `EINVAL` | the tree holds locked mounts, so no clone without them is made |
| append to `anc/ro-file` through `/proc/<tenter's pid>/root` | `EACCES` | the ptrace access check |

After each attempt `anc/ro-file` and `anc/ro-dir/inner` held their content, and `target` stayed empty.
The program made its own namespaces by starting a child cloned into them,
since a multithreaded Go process cannot `unshare` a user namespace.
[The caller's duties](../limits.md#the-callers-duties) list what a read-only path leaves open,
a host process that replaces one included.

## Terminal injection

The test ran tenter in a session of its own whose controlling terminal was a new pseudo-terminal,
so tenter held the terminal's foreground and handed it to the program.

| Attempt | Answer | Verdict |
| --- | --- | --- |
| TIOCSTI on standard input | `EIO` | held: the kernel refuses it with `dev.tty.legacy_tiocsti` at `0` |
| TIOCCONS on standard input | `EPERM` | held: it needs `CAP_SYS_ADMIN` |
| TIOCSPGRP to the program's own group | done | open, as the terminal bound states |
| write the cursor position query `ESC [6n`, then read a line from standard input | the reply `ESC [1;1R` | open, as the terminal bound states |

[What the restriction leaves open](../limits.md#what-the-restriction-leaves-open) names TIOCSPGRP
and the terminal emulator's replies to query sequences as open channels.
The test held the pseudo-terminal's primary side and answered the query there, as an emulator would.
The program read the reply as its own input.
The test pins that both channels are open, so a change that closes either shows.
The third open use, TIOCSTI under `CAP_SYS_ADMIN`, was not driven: the run was unprivileged.

## Signals and abstract unix sockets

Signals to outside processes are covered above, under processes.
The test listened on an abstract unix socket in its own network namespace,
and the program's connect to that name got `ECONNREFUSED`.
Abstract socket names belong to a network namespace, and the program's is its own,
so the name does not exist where the program looks.
Landlock's abstract socket scope is a second layer this attempt does not reach.

## A descriptor inherited from the caller

The test started tenter holding a descriptor on a file outside every grant at each of descriptors 3 to 8.
tenter takes 3 to 5 for its own child under `access: none`, so 6 to 8 pass into the child as inherited descriptors.
The program held no descriptor on the file:
the child closes every inherited descriptor above standard error before it restricts itself.

## Network leaving the namespace

Under `access: none`, under `local_tcp: deny` and again under `allow`:

| Attempt | Answer |
| --- | --- |
| UDP to `192.0.2.1:53` | `ENETUNREACH` |
| UDP to `[2001:db8::1]:53` | `ENETUNREACH` |
| DNS lookup of `example.com` through Go's resolver | failed |
| raw ICMP socket | `EPERM` |
| packet socket | `EPERM` |
| ICMP ping socket | `EACCES` |
| connect to a host unix socket under a grant of `read` and `write` without `connect`, under `deny` | refused |

Landlock's TCP layer does not cover UDP; the namespace, holding `lo` alone, is what stops it.
The program holds no capability, so it opens no raw or packet socket,
and a new network namespace's `ping_group_range` admits no group to ping sockets.
TCP out of the namespace was already covered: `EACCES` under `deny`, `ENETUNREACH` under `allow`.

## Network through the proxy

The proxy ran under `access: proxy` and `local_tcp: deny` with port 443 allowed.

| Request | Answer | Event |
| --- | --- | --- |
| `CONNECT` to `127.0.0.1:443`, `[::1]:443`, `localhost:443`, `10.0.0.1:443`, `169.254.169.254:443`, `[fd00::1]:443` | 403 | `refused` each, never dialled |
| `CONNECT 192.0.2.1:22`, a port outside `untrusted.ports` | 403 | `refused` |
| `GET http://192.0.2.1/`, an absolute-form request | 403 | `refused` |
| `GET /api/refused` to a trusted route that allows `GET /allowed` alone | 403 | `refused` |
| read of the trusted route's credential file | `EACCES` | none |
| a tunnel under `enforce` with `session_bytes: 1024`, 4096 bytes written into it | 200, then the tunnel closed with no reply | `connect`, `budget`, `close` |
| a second `CONNECT` after that | 403 | none, since `session_bytes` is spent |

The proxy vets the address itself before it dials, so none of the refused targets saw a connection.
The program never holds the trusted route's credential: no grant covers its file,
and tenter refuses a start whose grants do.

## Many programs at once

64 programs ran at once, each through its own `tenter run`, granted `read` and `write` on a directory of its own.
Each wrote its own directory and waited until all had started.
Each then tried to read and write its neighbour's directory, and listed its open descriptors.
Every program was refused both, held only descriptors 0 to 3 (`ls`'s own on the directory it lists),
and left its neighbour's directory unchanged.
The test took 0.29 s.

## `no_new_privs` and a setuid program

The program's `/proc/self/status` showed `NoNewPrivs: 1`.
It started `/usr/bin/su`, a setuid program owned by root.
Once the new process ran `su`, the program read its effective uid through `/proc`: the uid was the caller's own.
Under `no_new_privs` the kernel ignores the setuid bit, so the setuid program gains nothing.
The user namespace maps only the caller's uid, so root, the file's owner, has no mapping there,
and the kernel ignores the setuid bit on that ground too.
The test's `NoNewPrivs` line is what pins the flag itself.
The test skips on a machine with none of `su`, `passwd` and `newgrp` setuid and owned by root.

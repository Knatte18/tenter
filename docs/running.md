# Running a program

## Layers and requirements

tenter runs on Linux on amd64 or arm64, and every start installs a seccomp filter or refuses.
Every start needs `pidfd_open`, which a kernel before 5.3 or a seccomp profile can refuse,
`openat2`, through which it reads the config directory, and a mounted `/proc`.
A start with the `namespaces` layer or a `git_check` section also needs free inotify instances and watches
(`fs.inotify.max_user_instances` and `fs.inotify.max_user_watches`).
`tenter approve` needs a controlling terminal,
and replacing an approval needs `renameat2` with `RENAME_EXCHANGE` on the approval store's filesystem.

The rest of the confinement is four layers, each of which a machine enforces or lacks.
See [what a missing layer lets through](limits.md#what-a-missing-layer-lets-through) for a start without one.

| Layer | Needs |
| --- | --- |
| `landlock` | Landlock ABI 9 or later (Linux 7.1 or later) |
| `namespaces` | Unprivileged user namespaces: `kernel.unprivileged_userns_clone` at `1` where the kernel has it, `user.max_user_namespaces` above `0`, and on Ubuntu `kernel.apparmor_restrict_unprivileged_userns` at `0`. The user namespace must be allowed to run `open_tree`, a recursive `mount_setattr` on `/` and `move_mount`. Mount, network and PID namespaces: `user.max_mnt_namespaces`, `user.max_net_namespaces` and `user.max_pid_namespaces` above `0`. |
| `proc` | `namespaces`, and a `/proc` that is not partly overmounted, as a container runtime leaves it with `/proc/kcore` and `/proc/sys` masked: the kernel refuses a new `proc` mount in a user namespace that would show what an overmount hides |
| `terminal` | The kernel setting `dev.tty.legacy_tiocsti` at `0`, set as root with `sysctl dev.tty.legacy_tiocsti=0`. A setting tenter cannot read counts as not `0`. |

A start goes on without a missing layer only when the directory's
[approval](config-directory.md#the-approval-store) shows it missing, and never under `required: true`.
It prints one line, `tenter: not enforced: <layer> (<reason>)[, ...]`.
A [nested start](nested-starts.md) counts `namespaces` and `proc` as provided by the outer start.
After a start without `landlock` or `terminal`, clear the
[approval store](config-directory.md#the-approval-store).

A start with a [`git_check`](git-check.md#the-git_check-section) section needs the `landlock` layer
and a cgroup of its own, and cannot be nested;
see [the requirements of a `git_check` start](git-check.md#requirements-of-a-git_check-start).
[`tenter freeze`](git-check.md#freezing-starts-for-host-git) has requirements of its own.

## Command line

```sh
tenter run [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]
```

The policy is the grants file of the [config directory](config-directory.md#the-config-directory);
no flag names another file, and `--grants` is an unknown flag.
`--set` gives the value of a [placeholder](grants-file.md#placeholders) for this start, once per name.
A second `--set` for one name, one without `<name>=` and one for an undeclared name are usage errors.
`--label` gives the start a label, which each of its proxy [events](network.md#events) carries;
an empty label, one past 256 bytes and one holding a control character or a byte that is no UTF-8 are usage errors.
The program name is required,
unless the host that mounts the command built it with `cli.WithDefaultProgram`; `cmd/tenter` does not.
`-h` and `--help` print the help.
`lym tenter run ...`, or any other host's mount, runs the same command with its own path,
such as `lym tenter`, in its lines.

The program is looked up in the absolute entries of `PATH`.

In the grants file's paths `~` stands for the home directory `$HOME` names,
and a placeholder for its value.
The `~` of an [`env.set`](grants-file.md#environment) value opening with `~/` or `file://~/` is expanded too.
A start prints one line for each [read-only path](grants-file.md#read-only-paths) that `missing: skip` skips.

Under [`network.access: proxy`](network.md#the-proxy) a start creates these where they are missing,
before it resolves the grants, so a grant on one of them resolves:

- the events file, with mode 0600, and its parent directory with mode 0700;
- under a daily budget, the state file and its lock file `<state>.lock`, with mode 0600,
  and the state file's parent directory with mode 0700.

With `proxy.unix_socket` set, it also binds the [unix listener](network.md#trusted-routes) there.

## What the program sees

The program starts with the environment the [`env` section](grants-file.md#environment) keeps.
Every process it starts stays under the same restriction, and no process can lift it.
tenter closes every descriptor inherited above standard error,
applies the Landlock ruleset, with the TCP layer the `network` section asks for, and installs a seccomp filter.
The program holds no capability.
It can read the config directory and the [approval store](config-directory.md#the-approval-store).

With `namespaces`, the program runs in new user, mount, network and PID namespaces:

- Its network namespace holds `lo` alone, and a start that finds another interface there is refused.
  Under `access: proxy` the [proxy](network.md#the-proxy) listens on its port on `lo`,
  and tenter serves it from outside the namespace until the program's side exits.
- Everything outside the `write` and `socket` grants and the private `/proc` is mounted read-only:
  the program changes no file's times, mode, owner, group or extended attributes there.
  A refused write, create, truncate, remove or hard link on a directory or regular file there answers `EROFS`,
  and a rename across such a grant's boundary `EXDEV`, where Landlock answers `EACCES`.
- Each [read-only path](grants-file.md#read-only-paths), the config directory among them,
  is mounted read-only with every mount beneath it.
  Each directory above one that a `write` grant could let the program move is pinned in place,
  as is the nearest existing ancestor of each [forbidden path](grants-file.md#forbidding-a-missing-path).
- tenter follows no link to a path it keeps writable, pins or mounts read-only:
  a link put on the way after the grants resolved refuses the start,
  and a child of a grant with `except` behind such a link stays out of the program's reach.
  Without `landlock`, a link put at a grant's own path can leave the start running with no line
  and that grant read-only,
  and a working directory swapped for a link after the mounts is followed.
- A child of a grant with `except` that another entry has replaced since the start resolved it stays read-only.
- A directory holding a read-only path, a pin or a watched forbidden path that is made again
  or swapped for another while the start is prepared refuses the start.
- A path a [`type: file`](grants-file.md#read-only-paths) entry skipped that is a regular file
  once the mounts are made refuses the start.
- With the `proc` layer, `/proc` is a new instance that lists the processes of the program's PID namespace alone.
  Under `landlock` too, a grant that resolves to the `/proc` entry of a process other than pid 1 is refused,
  as `/proc/self`, `/proc/mounts` and `/proc/net` do.
- Under `landlock`, a grant that reaches `/dev/pts` gets a
  [private devpts instance](limits.md#what-the-restriction-leaves-open).
- Under [`private`](grants-file.md#private-places), `/tmp`, the home or both are each a new empty tmpfs.
  It holds only the binds of what the grants and read-only paths name beneath it,
  the directories on the way to them and the links the named paths pass through;
  nothing else of the host's copy is there.
  Under `landlock` each place adds one rule with its access, which also reaches the binds beneath it;
  without `landlock` the program reaches each place within the mount flags alone.

The mounts and pins live in the program's mount namespace and propagate to no other,
so the host's mount table holds none of them, during the start or after it.

Without `namespaces`, the program runs in the caller's namespaces with nothing mounted,
no read-only path lifts a refusal, and the proxy listens on the host's `127.0.0.1`.
No private place is made: each place's paths reach only what the grants reach,
and a grants file that sets one prints [one line](grants-file.md#where-no-place-is-made) saying so.
A config directory reached through a link the program could repoint is still refused.
Without `landlock`, the seccomp filter is installed and no Landlock ruleset is.
Without `proc`, `/proc` is the host's.

## Process lifetime and signals

The program's exit status is tenter's.

While `namespaces` is enforced, the kernel ends every process left in the program's namespace when the program ends,
a process that left the program's group or session included;
when tenter itself is killed, its child dies with it, and the namespace's processes with the child.
So a daemon the program starts, one started with `setsid` included, dies when the start ends;
tenter offers no way to keep one, and a caller starts a long-lived daemon outside tenter.
In a [nested start](nested-starts.md) the program's processes die when the outer start ends.

Without `namespaces`, tenter's child kills what is left of the program's group when the program ends;
a process that left the group runs on.
A killed tenter has its child end the program's group as SIGTERM does, below;
a killed child leaves the whole program running, unless the start has a `git_check` section.

A start with a [`git_check`](git-check.md#the-git_check-section) section runs every process of the program
in a cgroup of its own, `tenter-<id>` below tenter's own cgroup.
Every end that tenter or its watcher makes, the one after the program exits included,
kills each process in that cgroup, a frozen one included,
so a process that left its group or session dies too, with or without `namespaces`,
before the [check](git-check.md#what-is-checked) runs.
A killed child is such an end.
A killed tenter is not, and its watcher dies with it,
so without `namespaces` a process that left the program's group then runs on.
A kill waits up to 2 seconds for the cgroup to empty.
A cgroup still holding a process after that, such as one in uninterruptible sleep on a hung mount,
leaves the start unsettled: tenter prints a line saying so, keeps the cgroup and exits 125.
Otherwise it removes the cgroup once the start's watcher has ended,
so a [freeze](git-check.md#freezing-starts-for-host-git) that begins after the program has ended still finds it.

A host process that replaces, removes or renames a read-only path or a pin while the start runs,
as a host `git config` renames over `.git/config` or an editor saves by rename,
detaches its mount inside the start, and the program then sees the new entry under its grants.
tenter's watch sees it, kills the program's namespace and exits 125 with one line naming the path.
A watch that loses events ends the start the same way,
its line listing every read-only path, pin and watched forbidden path.
A name a [`missing: forbid`](grants-file.md#forbidding-a-missing-path) entry keeps from appearing
ends the start the same way when it appears, and once the start has ended tenter renames it aside and exits 125.
Each of these ends kills the program's group.
One made while the start was being prepared, before the watch was armed, keeps the program from starting.
A file outside every grant is neither a read-only path nor a pin, so a host process that replaces it ends no start:
a login renewed in a route's credential file under `field` counts at the proxy's next request,
as [a login renewed outside the start](network.md#a-login-renewed-outside-the-start) says.

tenter forwards SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGUSR1, SIGUSR2, SIGWINCH, SIGCONT and SIGTSTP
to the program's process group, and sends the program no other signal but the SIGKILL that follows.
When the program still runs five seconds after the first SIGHUP, SIGINT or SIGTERM, its group is killed with SIGKILL,
and tenter exits 137.
In a start with `git_check`, tenter times those five seconds itself, from the first such signal it relays,
and then kills the start's cgroup, so the grace fires on a program that does not run, a frozen one included.
When tenter's parent dies, tenter takes it as a SIGTERM and ends the program the same way,
also when the parent died before tenter could ask the kernel to be told.

When tenter's standard input is a terminal whose foreground group is tenter's,
the program's group takes the terminal's foreground.
The keys the terminal turns into signals, such as Ctrl-C, then reach the program alone.
When the program then stops, tenter takes the foreground back and stops too, as the shell expects of a stopped job;
continuing tenter continues the program,
and continuing tenter in the foreground gives the program the foreground again.
When tenter starts as a background job on a terminal, the program never takes the terminal's foreground:
a program that reads the terminal stops, tenter does not stop with it,
and bringing tenter to the foreground does not hand the program the terminal,
so the program stays stopped until tenter takes SIGHUP, SIGINT or SIGTERM,
whose grace then ends the program's group as above, or is killed.

## Exit statuses

When tenter itself fails, it prints a line on standard error and exits with the status below.
A git check's findings, forbidden paths and a refused `tenter freeze` can print several.
Each line opens with the command's name:
`tenter:` standalone, and the mounted path, such as `lym tenter:`, under a host.

| Status | Failure |
| --- | --- |
| 125 | tenter refused or ended the command; see [the causes of 125](#causes-of-125) |
| 126 | a program that exists but cannot be run, such as a directory, a file without permission or a program outside every `exec` grant |
| 127 | a program that does not exist, a script whose `#!` interpreter does not, or a bare name with no executable match in the absolute entries of `PATH` |

A program that a signal ends makes tenter's exit status 128 plus the signal's number, as a shell reports it.

These follow coreutils `env`, but for two bare names.
One whose only match on `PATH` is not executable exits 127, since tenter skips that match, where `env` exits 126.
tenter searches the absolute entries of `PATH` alone:
one whose matches lie in relative entries alone exits 127, with a line naming such an entry, where `env` runs it.

A refused namespace names each kind of namespace the failed step makes,
with the [requirements](#layers-and-requirements)' settings that govern it:
the start of the child names the user, mount, network and PID namespaces,
and `lo` that does not come up the network one.
A refused watch on a directory names the path.
A watch refused at an inotify limit names the settings
`fs.inotify.max_user_watches` and `fs.inotify.max_user_instances`.
A mount step the child cannot make, such as a grant clone, the read-only root or a pin, names the step, path and error.

### Causes of 125

#### `tenter run`

Usage and start:

- a usage error such as a `--set` without `<name>=`, a second `--set` for one name,
  a `--set` for a placeholder the grants file does not declare, a refused `--label`, or no program name;
- a relative `TENTER_CONFIG_DIR`;
- a working directory tenter cannot find or return to after the mounts;
- with the `namespaces` layer, a working directory in a [private place](grants-file.md#private-places) beneath no bind;
- no home directory.

Approval and layers:

- a config directory that is not approved or whose approval cannot be read;
- a change a [standing approval](config-directory.md#standing-approvals) passes that cannot be logged or recorded;
- an entry of the approval store whose record cannot be read, which every start reads for the standing approvals;
- a standing config directory whose path cannot be resolved, such as one below a directory without search permission;
- a layer enforced at the approval and missing now;
- a missing layer under `required: true`;
- `network.local_tcp: allow` without the `namespaces` layer;
- a `git_check` section without the `landlock` layer.

Config directory and grants file:

- a config directory that is missing, cannot be read or holds an entry that is no regular file;
- a config directory with no grants file, or a bad grants file;
- a config directory whose path holds `${` or has a `*` in its last element,
  or one reached through a link in a directory a `write` or `socket` grant covers;
- with the `namespaces` layer, a config directory whose path no longer resolves to the path its files were read at
  once the start is prepared;
- a placeholder without a value or with a refused value;
- a read-only path named `tenter-config`;
- a grant whose path holds a malformed pattern;
- a grant whose path passes through a link in a directory a `write` or `socket` grant covers;
- `except` on a path that is no directory, or on a directory tenter cannot list or whose children it cannot read;
- a read-only path that matches no existing path under `missing: refuse`, that cannot be resolved,
  that passes through a link in a directory a `write` or `socket` grant covers,
  or, under `type: file`, that a link is put on the way to while it is resolved;
- a private home that resolves to `/` or to no directory, or to `/tmp`'s path with both places set;
- a grant on a private place's own path, a grant with `except` at or beneath a place,
  or one with `except` on a place's parent that leaves the place among its children.

Grants that reach what tenter protects:

- a `write` or `socket` grant that covers the approval store or lies inside it,
  covers the standing change log or lies inside a directory the store's writers build an entry in;
- a grant with any access that covers the approval store's lock file;
- a link on the path of the approval store or the change log, in a directory a `write` or `socket` grant covers;
- a `write` or `socket` grant that covers a config directory approved with `--standing` or lies inside it,
  where no read-only path at or above the directory keeps it, as in every start without the `namespaces` layer and every nested start;
- a grant on one entry under `/dev/pts` other than `/dev/pts/ptmx`;
- a grant that reaches `/dev/pts` in a start without the `namespaces` layer that is not nested;
- a grant on the `/proc` entry of a process other than pid 1 under a private `/proc` and `landlock`;
- a grant that covers the events file, the daily state file or a route's token file with `write` or `socket`
  where no read-only path covers the file;
- a grant that covers the daily lock file, the unix socket's lock file or a credential file with any access,
  where listing a directory alone, as a grant with `except` does on its directory, covers no file beneath it.

Proxy and its files:

- a nested start under `network.access: proxy` whose `HTTPS_PROXY` is missing or not `http://127.0.0.1:<port>`;
- an events file tenter cannot open, or a daily state or lock file tenter cannot create;
- a `unix_socket` tenter cannot bind,
  such as one another process serves or a path holding a file that is no socket;
- a start whose proxy could not write an event before the `end` event;
- a credential file without `field` that cannot be read, is empty or holds a line break inside its credential;
- a route's token file, or credential file with `field`, whose path does not resolve;
- a proxy port the child cannot listen on.

Setting up the restriction:

- a watch the kernel refuses on a read-only path's or a forbidden path's directory, or one that loses events;
- such a directory reached through a link put there while the start prepares, or replaced while it prepares;
- a path `type: file` skipped that is a regular file, or has a link on the way to it, once the child has made its mounts;
- a pipe, socket pair or pidfd of the child that tenter cannot make;
- a refused namespace, `lo` that does not come up or an interface beside it;
- a grant clone, the read-only root or a re-attach of a clone the child cannot make;
- a private `/proc`, private devpts instance, pin or read-only mount the child cannot make;
- a private place's tmpfs, bind, made directory, made link or pin the child cannot make,
  as when a security module refuses the tmpfs type, naming the step;
- a grant's path removed or replaced while the start prepares, so its rule cannot be made or its clone mounted;
- a link put on the way to a path the child clones, pins or mounts read-only, but a child of a grant with `except`;
- a failed capability drop, or a refused restriction.

Ends during or after a start:

- a start that a host replace of a read-only path or pin ended;
- a start a forbidden path ended by appearing;
- a start before whose program a forbidden path appeared or a link took the place of a read-only path or pin;
- a start after which a forbidden path was renamed aside, or could not be checked or renamed.

The git check's trees and index:

- a `git_check` entry whose path does not exist, is no directory
  or is reached through a link in a directory a `write` grant covers;
- a `git_check` tree whose root tenter cannot read, or that holds a config file tenter cannot parse
  or larger than 16 MiB;
- an include chain that loops or is more than 10 includes deep;
- one git directory's includes that name more than 10,000 files or hold more than 64 MiB;
- a `~<user>/` path naming an unknown user;
- a directory tenter cannot read where the start can write it or a `write` grant lies below it;
- a link leading where the start can write outside every tree, under a `.git` or inside a directory renamed aside;
- an index holding the split-index or sparse-index extension, of a version other than 2, 3 or 4,
  larger than 256 MiB or that tenter cannot parse.

The git check's watch, cgroup and registration:

- a start after which the git check renamed a path aside or could not settle one;
- a change the git check's watch found during the start;
- a watch of a `git_check` tree refused at an inotify limit, or a lost event of that watch;
- a watcher that stopped during the start or failed to start;
- a nested start with a `git_check` section;
- a `git_check` start whose own cgroup tenter cannot find, or whose cgroup it cannot create or start the child in;
- in a `git_check` start, a grant with any access at or below tenter's own cgroup,
  or a `write` grant at, above or below a cgroup v2 mount point;
- a `git_check` start whose cgroup still held a process 2 seconds after its kill, or that tenter could not remove;
- a registration directory or file of a `git_check` start that tenter cannot make or remove;
- a grant with any access at, above or below the registration directory;
- a [freeze](git-check.md#freezing-starts-for-host-git) after which the start was killed:
  its command's processes outlived the release, or tenter could not record the trees again or thaw the start.

#### `tenter freeze`

[`tenter freeze`](git-check.md#freezing-starts-for-host-git) exits 125 without running its command on:

- a usage error such as no command or an unknown flag;
- a command found that cannot be started while a start is held;
- a directory or repository it cannot read, or a registration it cannot read;
- a command cgroup it cannot find, make or start the command in;
- a matching start orphaned or unsettled;
- a matching start whose registration lock stays held for 2 seconds;
- a hold refused for its timeout, for a git lock file in the start's git directories or those of `<dir>`,
  or for a path the freeze check could not settle;
- a hold refused to its peer.

#### `tenter approve`

[`tenter approve`](config-directory.md#approving-a-config-directory) exits 125 on:

- an argument, an unknown flag, or both `--standing` and `--revoke-standing`;
- running inside a tenter confinement, or being unable to tell;
- no controlling terminal, or one tenter cannot write to or read from;
- a relative `TENTER_CONFIG_DIR`;
- a config directory that is missing, cannot be read or holds an entry that is no regular file;
- a config directory with no grants file, or a bad grants file but under `--revoke-standing`;
- under `--revoke-standing`, a config directory with no approval or no standing one, or an approval that cannot be read;
- an answer other than `yes`, or an approval that cannot be written.

#### `tenter init`

[`tenter init`](config-directory.md#writing-a-config-directory) exits 125 on:

- an argument or unknown flag;
- a relative `TENTER_CONFIG_DIR`;
- an unknown template, or a template file that cannot be read or does not load as a grants file;
- a config directory that cannot be created, or that already holds `grants.yaml`;
- a grants file that cannot be written.

#### `tenter events`

[`tenter events`](network.md#reading-an-events-file) exits 125 on:

- no file, more than one, or an unknown flag;
- a `--kind` that names no event kind;
- a `--host` that is empty, `*.` alone or holds a `*` other than its opening `*.`;
- a `--from` or `--to` that is neither an RFC 3339 time nor a duration of zero or more;
- an events file it cannot open or read.

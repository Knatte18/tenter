# tenter

tenter confines a process tree on Linux with Landlock, in user, mount, network and PID namespaces of its own.
What this page states holds where the machine enforces every [layer](#requirements);
a start can go on without one the approval of its config directory shows missing.
It starts the program it was given under a ruleset built from the caller's list of grants,
with the environment variables the caller keeps and the network the caller allows,
so the program and every process it starts stay inside what the grants allow.
The program reaches the network through a proxy tenter runs outside the restriction, or not at all.
The proxy records the connections in a file the caller names, as [events](#events) says,
and holds what the program uploads to untrusted hosts to budgets.
Its trusted routes add TLS and the caller's credential, or forward a pinned token of the program's own,
and let through only the methods, paths, headers and bodies the caller allows.
Those guards are the route's alone:
an untrusted tunnel to the same host, where the ports allow one, passes without them.

The grants file in the caller's [config directory](#config-directory) is the only source of what a program may reach:
tenter allows nothing the file does not list,
beyond reading that directory and the [approval store](#the-approval-store).
[`tenter init`](#writing-a-config-directory) writes one from a template.

[docs/overview.md](docs/overview.md) maps the packages, the steps that start a restricted program,
what the restriction confines and how tenter is tested.

## Go package

Go code imports `github.com/Knatte18/tenter/tenter`, the module's public package for checking a policy,
beside `github.com/Knatte18/tenter/cli`, its public package for [mounting the command](#mounting-the-command).
The types of `tenter` are aliases for the implementation's under `internal/`, split by area:
`landlock` checks the kernel and applies the restriction, `grants` loads and resolves a grants file,
`contract` states a ruleset and a network policy as a plain contract, `proxy` serves the proxy and writes its events,
`gitcheck` records, watches and checks a `git_check` tree, `approval` keeps the approvals,
`configdir` finds the config directory, and `beneath` opens paths without following links.
The `tenter` command's code lives in `cli/` and its `main` in `cmd/tenter`.
`github.com/Knatte18/tenter/templates` carries the [templates](#templates) `tenter init` writes:
`Names` lists them, and `Lookup` answers a template's bytes by its name.

A Go caller can check a policy before it starts tenter:
`LoadPolicy` loads and checks a grants file, `ParsePolicy` checks the content of one the caller has read,
and `CheckEnv` and `CheckNetwork` check sections the caller builds itself.
`FillPlaceholders` answers the values of a policy's [placeholders](#placeholders) for one start
from the values the caller gives and a start root, and refuses a value `tenter run` refuses;
a value for an undeclared placeholder fails with an error that matches `ErrUndeclaredPlaceholder`.
`Placeholder` is the type of a declaration, with the kinds `PlaceholderKindDir` and `PlaceholderKindFile`
and the default `PlaceholderDefaultStartRoot`.
`ExpandEnvSet` expands the `~/` opening of a policy's [`env.set`](#env) values.
`ProtectedFiles` lists the files of a policy the program must not write or remove,
such as the events file, or must not open at all, such as a lock file or a credential file;
`CheckProtectedFiles` refuses a grant that reaches one.
`ResolveReadOnlyPaths` resolves a policy's [read-only paths](#read_only) into the mounts and pins a start makes,
and `CheckProtectedFilesUnderReadOnlyPaths` is the protected-file check of a start that mounts them:
a read-only path over a write-protected file lifts its `write` and `socket` refusal, where [Refusals](#refusals) says.
The grants file is no protected file: `tenter run` keeps the [config directory](#config-directory) read-only by a mount
and binds it by its approval.
That check holds only for a start that mounts the paths, as `tenter run` does;
`CheckProtectedFiles` takes no read-only path and lifts no refusal.
`ApprovalStorePath` answers the [approval store](#the-approval-store)'s directory,
and `CheckApprovalStore` refuses a resolved grant with `write` or `socket` over it or inside it.
`CheckDevptsWithoutNamespaces` refuses a resolved grant that reaches `/dev/pts`.
It is for a process restricted without namespaces, where no private devpts instance can be shown.
`CheckApproval` answers the approval check a start from a working directory makes, and writes nothing:
its refusal matches `ErrNotApproved` for a config not approved,
and `ErrLayerDropped` for a layer enforced at the approval and missing now.
Inside another start it counts `namespaces` and `proc` as provided by the outer start,
as `tenter run` does for a [nested start](#nested-starts).
`Confined` reports whether the calling process already runs under a restriction, one `Restrict` applied included;
an error is never to be read as unconfined.
Both run the caller's own binary again as a probe, so both take the command path of the mounted command:
the names from the host root's child down to the `tenter` command,
empty for a binary whose root is that command and `[tenter]` under `lym tenter`.
tenter does not check the path; one that reaches no probe makes `Confined` answer an error
and counts the `namespaces` and `proc` layers as missing.
Under a restriction that does not let the caller execute its own binary, `Confined` answers an error, not true,
so a caller restricted by `Restrict` grants `exec` on its binary.
`ReadCredential` reads a trusted route's credential file as tenter does.
`NewBudgetCounter` and `NewDailyCounter` count a proxy's uploads against the [budgets](#budgets).
`Restrict` and `RestrictWithTCPFence` restrict the calling process, but `Restrict` confines no network,
`RestrictWithTCPFence` confines TCP alone, and neither keeps a read-only path read-only:
the namespaces and the mounts come only from a confined child's start,
a Go host starts one only by executing `cli.Command`, and no lower-level start is exported.
`ContractOf` states the network reach of the policy it is given,
which holds only for a start through `tenter run` that enforces every layer.
It reads the rules alone, so it lists a path under a read-only path under `Write` when a rule grants write there.

### Mounting the command

`cli.Command` answers a fresh `tenter` command, which a host mounts with Cobra's `AddCommand`,
as lym mounts it as `lym tenter`.
The command's verbs and roles return a `*cli.ExitError` for every exit status other than 0.
`cli.Command` takes options: `cli.WithDefaultProgram` names the program `tenter run` runs when its command line names none.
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

tenter runs on Linux on amd64 or arm64, and every start installs a seccomp filter or refuses.
Every start needs `pidfd_open`, which a kernel before 5.3 or a seccomp profile can refuse,
`openat2`, through which it reads the config directory, and a mounted `/proc`.
A start with the `namespaces` layer or a `git_check` section also needs free inotify instances and watches
(`fs.inotify.max_user_instances` and `fs.inotify.max_user_watches`).
`tenter approve` needs a controlling terminal,
and replacing an approval needs `renameat2` with `RENAME_EXCHANGE` on the approval store's filesystem.
The rest of the confinement is four layers, each of which a machine enforces or lacks:

| Layer | Needs | A start without it lets through |
| --- | --- | --- |
| `landlock` | Landlock ABI 9 or later (Linux 7.1 or later) | The program reads every file you can and connects to any unix socket, so through a service there that runs commands, such as your session bus, it can rewrite the [approval store](#the-approval-store) and approve its own change. Without `namespaces` too, it writes every file you can, the store included, every TCP connect and bind is open, and it can signal every process you run and connect to every abstract unix socket of the machine. |
| `namespaces` | Unprivileged user namespaces: `kernel.unprivileged_userns_clone` at `1` where the kernel has it, `user.max_user_namespaces` above `0`, and on Ubuntu `kernel.apparmor_restrict_unprivileged_userns` at `0`. The user namespace must be allowed to run `open_tree`, a recursive `mount_setattr` on `/` and `move_mount`. Mount, network and PID namespaces: `user.max_mnt_namespaces`, `user.max_net_namespaces` and `user.max_pid_namespaces` above `0`. | The program can change the times, mode, group and extended attributes of every file you own outside its grants. No read-only path is mounted, the config directory included: a grant that writes it lets the program change it, and, while `landlock` keeps the approval store, the next start refuses until you approve the change, unless the program put a link to another approved config directory in its place. Processes that leave the program's group can outlive tenter, and a killed child leaves the whole program running, unless the start has a `git_check` section, where tenter kills the start's cgroup once the child exits. UDP to the host and the internet is open. Under `access: proxy` the program's TCP connects reach the proxy's port number on any address, and the proxy listens on the host's `127.0.0.1`, where every local process reaches it and its trusted routes; a second such start on one port is refused. |
| `proc` | `namespaces`, and a `/proc` that is not partly overmounted, as a container runtime leaves it with `/proc/kcore` and `/proc/sys` masked: the kernel refuses a new `proc` mount in a user namespace that would show what an overmount hides | `/proc` is the host's: the program lists every process of the machine and the descriptor numbers each holds, and a pid from `getpid` or `$$` names another process's entry. |
| `terminal` | The kernel setting `dev.tty.legacy_tiocsti` at `0`, set as root with `sysctl dev.tty.legacy_tiocsti=0` | The program can push input into your shell through TIOCSTI. |

A start goes on without a missing layer only when the directory's approval shows it missing,
and never under `required: true`.
It prints one line, `tenter: not enforced: <layer> (<reason>)[, ...]`.
A [nested start](#nested-starts) counts `namespaces` and `proc` as provided by the outer start.
After a start without `landlock` or `terminal`, clear the [approval store](#the-approval-store).

A start with a [`git_check`](#git_check) section needs the `landlock` layer.
Without it the start refuses with 125 before the program runs, in one line naming the layer
and saying that the program could leave the start's cgroup and stop or kill the git check's watcher:
Landlock's signal scope keeps the program from signalling the watcher,
and only Landlock bounds what the program reaches of another cgroup's `cgroup.procs`.
A config approved with `git_check` on a machine without `landlock`, which started with the `not enforced` line, now refuses.

Such a start also needs a cgroup of its own:

- tenter's own cgroup, the cgroup v2 one `/proc/self/cgroup` names, must be writable, so tenter can create
  `tenter-<id>` below it; a systemd unit or scope that runs such a start needs `Delegate=yes`,
  since systemd promises to leave a sub-cgroup alone only under delegation;
- `clone3`, which starts the child inside that cgroup, must be allowed:
  a seccomp profile around tenter that refuses it refuses every such start;
- a cgroup v2 mount must show that cgroup, and the parent of the registration directory below must exist;
- a [nested start](#nested-starts) makes no cgroup, so a nested start with `git_check` is refused.

Each of these refuses the start with 125 before the program runs, in one line naming the cgroup, the error
and the way forward: run the start where tenter's own cgroup is writable, or drop `git_check`.
In such a start the seccomp filter also refuses `io_uring_setup` with `ENOSYS`,
since an io_uring worker runs a queued operation to its end in a frozen cgroup.

Such a start registers in `$XDG_RUNTIME_DIR/tenter` (`/run/user/<uid>/tenter` without it), a directory of mode 0700
that the user owns, for the freeze verb; a grant with any access at, above or below that directory refuses the start with 125.

[`tenter freeze`](#freezing-starts-for-host-git) with a matching start needs a cgroup of its own too:
the cgroup v2 one `/proc/self/cgroup` names for the verb must be writable, so the verb can create the command's cgroup below it,
and the host's seccomp profile must allow `clone3`, which starts the command inside that cgroup.

## Running a program

```sh
tenter run [--set <name>=<value>]... [--] [<program> [<args>]]
```

The policy is the grants file of the [config directory](#config-directory); no flag names another file,
and `--grants` is an unknown flag.
`--set` gives the value of a [placeholder](#placeholders) for this start, once per name.
A second `--set` for one name, one without `<name>=` and one for an undeclared name are usage errors.
The program name is required,
unless the host that mounts the command built it with `cli.WithDefaultProgram`; `cmd/tenter` does not.
`-h` and `--help` print the help.
`lym tenter run ...`, or any other host's mount, runs the same command with its own path, such as `lym tenter`, in its lines.
tenter takes these steps in order:

1. It finds the [config directory](#config-directory) and reads its files once.
   It finds which [layers](#requirements) the machine enforces; a `legacy_tiocsti` setting it cannot read counts as not `0`.
   It decides whether the start is [nested](#nested-starts) in another tenter start.
   It refuses a directory whose files are not [approved](#the-approval-store),
   and a layer the approval shows enforced that is missing now.
2. It loads the grants file from the bytes it read.
   Under `required: true` it refuses any missing layer,
   without `landlock` it refuses a [`git_check`](#git_check) section,
   and without `namespaces` it refuses `network.local_tcp: allow`.
   Otherwise it prints the `not enforced` line for the missing layers.
   It fills the file's [placeholders](#placeholders) and expands the `~/` opening of its [`env.set`](#env) values.
   Under `network.access: proxy` it opens the events file, creating it with mode 0600 when it is missing,
   and a missing parent directory of the events file with mode 0700.
   Under a daily budget it also creates the state file and its lock file `<state>.lock` with mode 0600 where missing,
   and a missing parent directory of the state file with mode 0700.
   With `proxy.unix_socket` set it binds the [unix listener](#trusted-routes) there.
3. It resolves the grants and the [read-only paths](#read_only) on the machine,
   with `~` standing for the home directory `$HOME` names and a placeholder for its value,
   so a grant on a file or socket step 2 created resolves.
   The config directory is one more read-only path, whatever the grants say.
   A read-only path `missing: forbid` finds missing yields the name the start keeps from appearing.
   It refuses a grant that covers the events file, the daily state file or a route's token file
   with `write` or `socket`, unless a read-only path covers the file,
   and one that covers the daily lock file, the unix socket's lock file or a credential file with any access.
   It refuses a `write` or `socket` grant that covers the [approval store](#the-approval-store) or lies inside it.
   It resolves the [`git_check`](#git_check) trees, and for them finds its own cgroup,
   refuses a grant that reaches it and makes the [registration directory](#requirements).
   It then reads each trusted route's credential file.
   With the `proc` and `landlock` layers it refuses a grant that resolves to the `/proc` entry of a process other than pid 1,
   as `/proc/self`, `/proc/mounts` and `/proc/net` do, since the program's `/proc` holds no such entry.
   Once all of this has passed, it prints one line for each read-only path `missing: skip` skips.
4. It looks the program up in the absolute entries of `PATH`.
5. It records the [`git_check`](#git_check) trees.
   It watches the directory of each read-only path and pin, and where a forbidden name would appear.
   For a `git_check` start it creates the start's cgroup, starts the git check's watcher and registers the start.
   It then starts itself again as a child in new user, mount, network and PID namespaces, and stays as the child's parent.
6. The child brings up `lo`, the one interface its network namespace holds.
   It refuses the start when it finds another.
   Under `access: proxy` it listens on the proxy's port on `lo` and hands the listening socket to tenter,
   which serves the [proxy](#the-proxy) on it, and on the unix listener, from outside the namespace until the child exits.
7. The child clones the tree of each `write` or `socket` grant on a directory or regular file,
   with every mount beneath it, makes `/` read-only with every mount beneath it,
   and attaches each clone back on its path with the flags its mounts had.
   A grant beneath another's path is carried by the outer clone.
   Everything outside those grants and the private `/proc` is then read-only:
   the program changes no file's times, mode, owner, group or extended attributes there.
   A refused write, create, truncate, remove or hard link on a directory or regular file there answers `EROFS`,
   and a rename across such a grant's boundary `EXDEV`, where Landlock answers `EACCES`.
   The child then mounts a new `proc` instance over `/proc`, which lists the processes of its PID namespace alone.
   It pins each directory above a read-only path that a `write` grant could let the program move,
   and the nearest existing ancestor of each forbidden name,
   mounts each read-only path read-only with every mount beneath it,
   and changes to its working directory again, so the directory sits on the new mounts.
   Where a grant reaches `/dev/pts`, under `landlock`, it then mounts a
   [private devpts instance](#what-the-restriction-leaves-open).
   It holds `CAP_SYS_ADMIN` in its own user namespace for these mounts alone.
   It then drops every capability, on every thread, by running its own binary again,
   and restricts itself to the grants and to reading the config directory and the approval store:
   it closes every descriptor it inherited above standard error,
   applies the Landlock ruleset with the TCP layer the `network` section asks for and installs a seccomp filter.
8. The child starts the program with the environment the `env` section keeps,
   and stays as the PID namespace's first process until the program ends.

Without `namespaces`, step 3 resolves the config directory's entry alone, for the refusal of a link,
no read-only path lifts a refusal,
step 5 starts the child in the caller's namespaces, the child skips `lo` and the mounts,
and it listens on the proxy's port on the host's `127.0.0.1`.
Without `landlock`, step 7 applies no ruleset and installs the seccomp filter alone.
Without `proc`, step 7 leaves the host's `/proc` in place.

The program's exit status is tenter's, and every process the program starts stays under the same restriction.
No process can lift it.
While `namespaces` is enforced, the kernel ends every process left in the program's namespace when the program ends,
a process that left the program's group or session included;
when tenter itself is killed, its child dies with it, and the namespace's processes with the child.
So a daemon the program starts, one started with `setsid` included, dies when the start ends;
tenter offers no way to keep one, and a caller starts a long-lived daemon outside tenter.
In a [nested start](#nested-starts) the program's processes die when the outer start ends.
Without `namespaces`, the child kills what is left of the program's group when the program ends;
a process that left the group runs on.
A killed tenter has its child end the program's group as SIGTERM does, below;
a killed child leaves the whole program running,
unless the start has a `git_check` section, where tenter kills the start's cgroup once the child exits, so the program ends with it.
tenter's own end of a start, on a host replace or a forbidden path appearing, kills the program's group.

A start with a [`git_check`](#git_check) section runs the child, and so every process of the program,
in a cgroup of its own, `tenter-<id>` below tenter's own cgroup, from the child's start on.
Every end that tenter or its watcher makes writes the cgroup's `cgroup.kill`,
which kills each process in it, a frozen one included:
the watcher's end, tenter's own ends, the termination grace's `SIGKILL`, and the end once the program has exited.
A killed tenter writes nothing, and its watcher dies with it,
so without `namespaces` a process that left the program's group then runs on.
A kill waits up to 2 seconds for the cgroup to hold no process.
So once the program has ended, a process that left its group or session dies too, with or without `namespaces`,
before the [check](#git_check) runs.
A cgroup still holding a process after the wait, such as one in uninterruptible sleep on a hung mount,
leaves the start unsettled: tenter prints a line saying so, keeps the cgroup and exits 125.
Otherwise it removes the cgroup once the start's watcher has ended, so a [freeze](#freezing-starts-for-host-git)
that begins after the program has ended still finds it.
The mounts and pins live in the program's mount namespace and propagate to no other,
so the host's mount table holds none of them, during the start or after it.

A host process that replaces, removes or renames a read-only path or a pin while the start runs,
as a host `git config` renames over `.git/config` or an editor saves by rename,
detaches its mount inside the start, and the program then sees the new entry under its grants.
tenter's watch sees it, kills the program's namespace and exits 125 with one line naming the path.
A watch that loses events ends the start the same way,
its line listing every read-only path, pin and watched forbidden path.
A name a [`missing: forbid`](#missing-forbid) entry keeps from appearing ends the start the same way when it appears,
and once the start has ended tenter renames it aside and exits 125.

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

### Exit statuses

When tenter itself fails, it prints a line on standard error and exits with the status below.
A git check's findings, forbidden paths and a refused `tenter freeze` can print several.
Each line opens with the command's name:
`tenter:` standalone, and the mounted path, such as `lym tenter:`, under a host.

| Status | Failure |
| --- | --- |
| 125 | a usage error such as a `--set` without `<name>=`, a second `--set` for one name, a `--set` for a placeholder the grants file does not declare, or no program name, a relative `TENTER_CONFIG_DIR`, a working directory tenter cannot find or return to after the mounts, a config directory that is not approved or whose approval cannot be read, a layer enforced at the approval and missing now, a missing layer under `required: true`, `network.local_tcp: allow` without the `namespaces` layer, a `git_check` section without the `landlock` layer, a nested start under `network.access: proxy` whose `HTTPS_PROXY` is missing or not `http://127.0.0.1:<port>`, a config directory that is missing, cannot be read or holds an entry that is no regular file, a config directory with no grants file, a bad grants file, a placeholder without a value or with a refused value, no home directory, a `write` or `socket` grant that covers the approval store or lies inside it, a grant on one entry under `/dev/pts` other than `/dev/pts/ptmx`, a grant that reaches `/dev/pts` in a start without the `namespaces` layer that is not nested, an events file tenter cannot open, a daily state or lock file tenter cannot create, a `unix_socket` tenter cannot bind, such as one another process serves or a path holding a file that is no socket, a start whose proxy could not write an event before the `end` event, a grant whose path holds a malformed pattern, a read-only path that matches no existing path under `missing: refuse` or passes through a link in a directory a `write` grant covers, a read-only path named `tenter-config`, a config directory whose path holds `${` or has a `*` in its last element, or one reached through a link in a directory a `write` grant covers, a grant that covers the events file, the daily state file or a route's token file with `write` or `socket` where no read-only path covers the file, or the daily lock file, the unix socket's lock file or a credential file with any access, a credential file that cannot be read, is empty or holds a line break inside its credential, a route's token file whose path does not resolve, a watch the kernel refuses on a read-only path's or a forbidden path's directory or that loses events, a pipe, socket pair or pidfd of the child that tenter cannot make, a refused namespace, `lo` that does not come up or an interface beside it, a proxy port the child cannot listen on, a grant on the `/proc` entry of a process other than pid 1 under a private `/proc` and `landlock`, a grant clone, the read-only root or a re-attach of a clone the child cannot make, a private `/proc`, private devpts instance, pin or read-only mount the child cannot make, a failed capability drop, a refused restriction, a start that a host replace of a read-only path or pin ended, a start a forbidden path ended by appearing, or a start after which a forbidden path was renamed aside, or could not be checked or renamed, a `git_check` entry whose path does not exist, is no directory or is reached through a link in a directory a `write` grant covers, a `git_check` tree whose root tenter cannot read or that holds a config file tenter cannot parse or larger than 16 MiB, an include chain that loops or is more than 10 includes deep, one git directory's includes that name more than 10,000 files or hold more than 64 MiB, a `~<user>/` path naming an unknown user, a directory tenter cannot read where the start can write it or a `write` grant lies below it, or a link leading where the start can write outside every tree, under a `.git` or inside a directory renamed aside, an index holding the split-index or sparse-index extension, of a version other than 2, 3 or 4, larger than 256 MiB or that tenter cannot parse, a start after which the git check renamed a path aside or could not settle one, a change the git check's watch found during the start, a watch of a `git_check` tree refused at an inotify limit, a lost event of that watch, or a watcher that stopped during the start or failed to start, a nested start with a `git_check` section, a `git_check` start whose own cgroup tenter cannot find, whose cgroup it cannot create or start the child in, a grant with any access at or below tenter's own cgroup or a `write` grant at, above or below a cgroup v2 mount point in a `git_check` start, or a `git_check` start whose cgroup still held a process 2 seconds after its kill, or that tenter could not remove, a registration directory or file of a `git_check` start that tenter cannot make or remove, a grant with any access at, above or below the registration directory, or a [freeze](#freezing-starts-for-host-git) after which the start was killed: its command's processes outlived the release, or tenter could not record the trees again or thaw the start |
| 125 | from [`tenter freeze`](#freezing-starts-for-host-git), without running its command: a usage error such as no command or an unknown flag, a command found that cannot be started while a start is held, a directory or repository it cannot read, a registration it cannot read, a command cgroup it cannot find, make or start the command in, a matching start orphaned or unsettled, a matching start whose registration lock stays held for 2 seconds, a hold refused for its timeout, for a git lock file in the start's git directories or those of `<dir>` or for a path the freeze check could not settle, or a hold refused to its peer |
| 125 | from [`tenter approve`](#approving-a-config-directory): an argument or flag, running inside a tenter confinement or being unable to tell, no controlling terminal or one tenter cannot write to or read from, a relative `TENTER_CONFIG_DIR`, a config directory that is missing, cannot be read or holds an entry that is no regular file, a config directory with no grants file, a bad grants file, an answer other than `yes`, or an approval that cannot be written |
| 125 | from [`tenter init`](#writing-a-config-directory): an argument or unknown flag, a relative `TENTER_CONFIG_DIR`, an unknown template, a template file that cannot be read or does not load as a grants file, a config directory that cannot be created, a config directory that already holds `grants.yaml`, or a grants file that cannot be written |
| 126 | a program that exists but cannot be run, such as a directory, a file without permission or a program outside every `exec` grant |
| 127 | a program that does not exist, a script whose `#!` interpreter does not, or a bare name with no executable match in the absolute entries of `PATH` |

These follow coreutils `env`, but for two bare names.
One whose only match on `PATH` is not executable exits 127, since tenter skips that match, where `env` exits 126.
tenter searches the absolute entries of `PATH` alone:
one whose matches lie in relative entries alone exits 127, with a line naming such an entry, where `env` runs it.

A refused namespace names each kind of namespace the failed step makes,
with the [requirements](#requirements)' settings that govern it:
the start of the child names the user, mount, network and PID namespaces, and `lo` that does not come up the network one.
A refused watch on a directory names the path.
A watch refused at an inotify limit names the settings `fs.inotify.max_user_watches` and `fs.inotify.max_user_instances`.
A mount step the child cannot make, such as a grant clone, the read-only root or a pin, names the step, path and error.

A program that a signal ends makes tenter's exit status 128 plus the signal's number, as a shell reports it.

## Nested starts

A `tenter run` inside another start stacks under it.
tenter takes a start as nested when both hold:

- the confinement probe that [`tenter approve`](#approving-a-config-directory) runs finds a tenter restriction;
- `/proc/self/uid_map` holds anything but the initial user namespace's identity map, `0 0 4294967295`.
  Inside a start it reads `<uid> <uid> 1`.

tenter decides this before the approval check, and a nested start:

- makes no namespace and no mount, and starts the program in a process group of its own,
  as a start without the `namespaces` layer does;
- applies its own grants as a Landlock domain, and its seccomp filter, on top of the outer start's,
  so the program gets an access only where both starts allow it;
- counts the `namespaces` and `proc` layers as provided by the outer start:
  neither counts as dropped against its approval, neither appears in the `not enforced` line,
  and `required: true` passes on them;
- resolves no `read_only` entry, and still refuses a config directory reached through a link
  in a directory a `write` grant covers, and a grant over a protected file that exists;
- refuses a `write` or `socket` grant over or inside the [approval store](#the-approval-store) with 125, as every start does;
- refuses a grant on one entry under `/dev/pts` with 125, as every start does,
  and keeps a grant that reaches `/dev/pts`, since its `/dev/pts` is the outer start's;
- opens and creates no events, daily state or lock file, binds no unix listener and reads no credential file;
- skips the refusal of a grant on another process's `/proc` entry, since its `/proc` is the outer start's,
  which holds an entry for every process of the outer start;
- refuses a `git_check` section with 125, since the outer start's seccomp filter refuses the `clone3`
  that starts a child in a cgroup of its own;
  a nested start inside a `git_check` start is killed with the outer start's cgroup;
- prints one line: `tenter: this start is nested in another tenter start: the outer start's namespaces, mounts and network hold, and this start adds its grants under Landlock and seccomp`.

A nested start serves no proxy.
Under `network.access: proxy` it reads the outer start's proxy port from its own `HTTPS_PROXY`,
which must be `http://127.0.0.1:<port>`;
a missing value, or any other shape, refuses the start with 125, naming the variable.
The program gets `HTTP_PROXY`, `HTTPS_PROXY` and their lowercase forms naming that port,
with `NO_PROXY` and `no_proxy` as [the proxy](#the-proxy) sets them,
and under `local_tcp: deny` connects to no other TCP port.
Under `access: none` and `local_tcp: deny` it connects to no TCP port.
Under `local_tcp: allow` the nested start adds no TCP rule of its own,
so the outer start's fence alone decides what the program binds and connects to;
the program shares the outer start's loopback, since a nested start makes no network namespace.

A start whose probe finds a restriction while `uid_map` shows the initial user namespace is no nested start:
it runs as any other start, its missing layers refused or reported as usual.

What a nested start leaves to the outer one:

- Its `read_only` entries, its config directory's read-only mount and its proxy's routes, budgets and events do not apply.
  Its read-only paths hold only where the outer start keeps them read-only,
  and the outer proxy's routes and budgets apply to the program instead.
- A grant that writes its events, daily state or token file is still refused where the file exists,
  though the nested start serves no proxy, since no read-only path lifts the refusal.
- A nested config whose `write` grant covers the approval store, such as one on `/` or the home directory, is refused.
- Under `local_tcp: allow` the program reaches every loopback port the outer start's fence allows.
- The program and its children live in the outer start's PID namespace.
  The nested tenter ends the program's process group as a start without `namespaces` does,
  so a process that left the group, or the whole program once the nested child is killed,
  runs until the outer start ends.
- [`tenter approve`](#approving-a-config-directory) refuses inside a start,
  so a nested start runs only a config directory approved outside every start.

The two conditions prove no outer tenter start.
An unprivileged user namespace makes the `uid_map` condition true,
and a seccomp filter of the caller's own that kills the probe's `prctl` makes the probe find a restriction.
So does the seccomp filter of an outer start without `namespaces` inside a user namespace below the initial one,
such as a rootless container's.
Outside every start, tenter then counts `namespaces` and `proc` as provided, leaves them out of the `not enforced` line,
passes `required: true`, and lets the program connect to whatever port `HTTPS_PROXY` names.
For a start taken as nested, `required: true` and the approval guarantee only the Landlock domain and seccomp filter
the nested start applies itself;
its namespaces, mounts, network and proxy are whatever the caller's environment provides, a foreign sandbox included.

## Config directory

A start reads its policy from one config directory:
the directory `TENTER_CONFIG_DIR` names when it is set and not empty, else `_tenter/` in the start root.
`TENTER_CONFIG_DIR` must be an absolute path to an existing directory.
The start root is the first directory up from the working directory that holds a `.git` entry, a directory or a file,
or the working directory when none up to `/` does.
tenter runs no git to find it.
One directory applies, and a `_tenter/` elsewhere is ignored.

The directory holds `grants.yaml`, and may hold other regular files, such as notes.
A subdirectory, a symbolic link or another entry that is no regular file refuses the start.
tenter reads each file once, at the start.
A missing directory or grants file refuses the start with a line that names the path it looked at,
`TENTER_CONFIG_DIR` and `tenter init`.

Inside a start the config directory is readable and read-only.
With `namespaces`, tenter mounts it read-only as a [`read_only`](#read_only) entry named `tenter-config`
with `missing: refuse`, whatever the grants say;
a grants file that names an entry `tenter-config` refuses the start, with `namespaces` or without.
So does a directory whose path holds `${` or has a `*` in its last element,
and one reached through a link that lies in a directory a `write` grant covers,
since the program could point the link at another approved directory.
Every start's rules let the program read the directory and the [approval store](#the-approval-store).
A `write` grant over the directory, such as a template's on its work directory, therefore writes nothing in it,
and a `tenter run` nested in the program reads both.
Without `namespaces` nothing is mounted, and the directory stays as writable as the grants leave it;
a change the program makes there changes the directory's files, so the next start refuses until you approve it,
as long as `landlock` keeps the store out of the program's reach.
A program that can write the directory's parent can instead put a link to another approved directory in its place,
and the next start follows it unless that directory's grants write the link's directory.

git inside tenter cannot write `_tenter/` either.
A `git checkout` that changes `_tenter/` prints `unable to unlink old`, exits 0, switches the branch
and leaves the directory's old content in the work tree, which `git status` shows modified;
a later `git commit -a` inside tenter commits that old content onto the new branch.
Change the directory in this order: edit it outside tenter, commit it, run `tenter approve`, then start tenter again.

## Writing a config directory

```sh
tenter init [--template <name or file>]
```

`tenter init` writes a grants file from a template into the [config directory](#config-directory) a start would find,
the one `TENTER_CONFIG_DIR` names included, and creates that directory when it is missing.
`--template` takes the name of a template tenter carries, `minimal` by default,
or a path holding a `/` to a file of your own.
It writes the template's bytes unchanged and fills no path:
the templates name the work directory through the placeholder `workdir`, which a start fills with its start root,
so a committed `_tenter/` holds on every clone.
It refuses with 125, writing nothing, when the directory already holds `grants.yaml`,
and when the template is unknown, cannot be read or does not load as a grants file.
It prints the file it wrote and the order that follows:
edit the file, commit it, run [`tenter approve`](#approving-a-config-directory), then `tenter run`.
It writes no approval, so no start runs on a new file before `tenter approve`.

### Templates

The templates live in `templates/`, each a commented grants file that the binary embeds.
Each declares `workdir` as `kind: dir` with `default: start-root`,
grants the system directories for executing and reading, `${workdir}` for writing and `/dev/null`,
and keeps `PATH`, `HOME`, `TERM` and `LANG`.
Each lists the work directory's own git paths under `read_only` with `missing: forbid`:
`${workdir}/.git` with `type: file`, and `.git/hooks`, `.git/config`, `.git/commondir`, `.git/config.worktree`,
`.git/worktrees` and `.git/modules` beneath it, and `${workdir}/HEAD`;
[the templates' git entries](#the-templates-git-entries) says what they keep and what they leave open.
Each also names `${workdir}` under [`git_check`](#git_check),
so a start on any of them needs the `landlock` layer and a cgroup of its own, and cannot be nested.

| Template | For | Adds |
| --- | --- | --- |
| `minimal` | any program, with no network | nothing more: `network.access: none` |
| `claude-code` | Claude Code's native install, on a subscription login | executing `~/.local/share/claude` and `~/.local/bin`, writing `~/.claude`, reading `/proc` and `/dev/urandom`, and `/dev/tty` with `ioctl`; `~/.claude/.credentials.json` read-only, `~/.claude/settings.json` read-only with `missing: forbid`, and `${workdir}/.claude` read-only with `missing: skip`; `env.set` of `CLAUDE_CONFIG_DIR`, `ANTHROPIC_BASE_URL` on the route, `DISABLE_AUTOUPDATER` and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`; the trusted route `anthropic` to `api.anthropic.com` |
| `codex` | Codex's standalone install, on a ChatGPT login | executing `~/.codex/packages` and `~/.local/bin`, writing `~/.codex`, and the `/proc`, `/dev/urandom` and `/dev/tty` grants of `claude-code`; `~/.codex/auth.json` and `~/.codex/packages` read-only, and `~/.codex/config.toml` read-only with `missing: forbid`; the trusted route `chatgpt` to `chatgpt.com` |

`claude-code` and `codex` reach the network through the proxy on port 3128,
and keep its events and daily state under `~/.local/state/tenter/`, which none of their grants covers.
Their untrusted mode is `log` with every budget set: watch the events, set the figures, then switch to `enforce`.
Neither uses an API key.
Each route has no `credential` and forwards the program's own `Authorization`,
pinned by `authorization_tokens` to the access token of the program's login file, which stays read-only.
A session therefore lasts until that token expires:
the program then refreshes it in memory, and the route refuses the new token, which the file does not hold,
or it sends the expired one, which the upstream refuses.
Refresh the login by running the program once outside tenter, then restart the confined program.
That run outside tenter runs what a confined session could write under `~/.claude` or `~/.codex`,
such as hooks and scripts there, as [the caller's duties](#the-callers-duties) say.
Without the `namespaces` layer no read-only path is mounted, so both refuse to start:
their `write` grant covers the login file the route pins.

Start Codex with its model requests on the route and its own sandbox off,
since that sandbox cannot start inside tenter:

```sh
tenter run -- codex --sandbox danger-full-access -c openai_base_url=http://127.0.0.1:3128/chatgpt/backend-api/codex
```

Codex opens its model requests on a websocket first, which the route refuses with 403.
It retries the handshake `stream_max_retries` times, 5 by default,
and then sends the session's model requests over HTTP, so a session's first model request waits through those retries.
Codex's other ChatGPT calls, which `chatgpt_base_url` steers, stay untrusted tunnels to `chatgpt.com`
under the untrusted budgets.
Each template's comments state the rest.

## Approving a config directory

```sh
tenter approve
```

A start runs only an approved config directory, and `tenter approve` is how a person approves one.
It takes no flag and no argument, and `lym tenter approve`, or any other host's mount, is the same command.
It takes these steps in order, and writes nothing when one refuses:

1. It refuses to run inside a tenter confinement, and when it cannot tell whether it does.
2. It opens the controlling terminal, `/dev/tty`, and refuses without one.
3. It finds the [config directory](#config-directory) as `tenter run` does, reads its files directly, never through git,
   and loads the grants file.
4. It writes to the terminal:
   - the unified diff of every file against the approved copy, or against nothing on a first approval;
     an approval that cannot be read is named and counts as none;
   - the commits from the approved commit to `HEAD` that touch the directory, when both exist;
   - what the machine enforces now, one line per [layer](#requirements),
     with the step that clears the [approval store](#the-approval-store) for a missing `landlock` or `terminal`.
5. It discards the input typed so far, asks `Type yes to approve: ` and writes the approval on `yes` alone.

A file that holds a NUL byte or is not valid UTF-8 shows as the hashes of its two sides.
In the files' lines and names, the directory's path and the commit lines,
control characters, Unicode format characters and invalid bytes show as `\xNN`, and a backslash as `\\`;
the tabs and line breaks of the files' lines and commit lines pass through.

The commit list comes from `git --no-pager --no-lazy-fetch log --oneline --no-show-signature --no-color`,
with `log.showSignature` and `core.fsmonitor` off.
These close three ways a repository's config makes that `git log` run a command:
signature display, fsmonitor and lazy fetch.
git still reads the repository's config, which a program with a `write` grant on `.git` can change.
Neither that `git log` nor the `git rev-parse` that reads `HEAD` gets `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`,
`GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY` or `GIT_NAMESPACE`, so no variable points either at another repository.
When git fails, as under a git without `--no-lazy-fetch`, the list of an approval that recorded a commit is left out
and a line says why:
the approval covers the directory's files, not its history.

The approval holds only while the `landlock` and `terminal` layers hold;
see [the approval store](#the-approval-store).

## Grants file

A grants file is YAML with three required top-level keys:
`grants`, mapping each grant's name to the grant; `env`, the environment the program keeps and is given; and `network`.
Four more are optional:
[`read_only`](#read_only), [`git_check`](#git_check), [`placeholders`](#placeholders) and `required`.
`required: true` refuses the start when the machine lacks any [layer](#requirements),
whatever the approval shows.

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
- `path` is absolute or opens with `~` for the home directory or with a [placeholder](#placeholders), `${<name>}`.
  A `*` in its last element matches files and directories, such as `~/.ssh/*.pub`.
  A path that does not exist on the machine gets no rule.
- `access` lists some of:
  - `read`: read files and list directories;
  - `write`: every filesystem right but executing and connecting;
  - `exec`: read and execute;
  - `ioctl`: ioctl on devices;
  - `connect`: connect to unix sockets.
    Landlock gates a connect to a pathname unix socket that a process outside the start made
    by this right on the socket's path or a directory above it;
    a socket a process of the start made accepts its connect without it.
    A socket under a [read-only path](#read_only) still accepts a connect, and the program cannot remove,
    rename or replace it there, so `connect` on a directory also listed under `read_only`
    serves sockets that other processes keep in place;
  - `socket`: create unix sockets and remove files in a directory, and nothing else there:
    no regular file, directory, symlink, fifo or device is created, and no file is read or written.
    Add `connect` to also connect to the sockets.
    On a single file `socket` grants nothing.

### `placeholders`

`placeholders` declares names a grant's `path`, a `read_only` entry's `path`, a `git_check` entry's `path`
and a trusted route's [`authorization_tokens`](#the-programs-own-authorization) `file` may open with,
so one grants file serves every checkout or file a start names:

```yaml
placeholders:
  repo: {kind: dir, default: start-root}
  notes: {kind: file}
grants:
  project:
    kind: path
    path: ${repo}/src
    access: [read, write]
```

- A name matches `[a-z][a-z0-9_]*`.
- `kind` is `dir` or `file`, required.
- `default` is `start-root`, optional: a start given no value fills the placeholder with the start root.
- A path opens with `${<name>}`, alone or followed by `/` and more path.
  That path holds no `.` or `..` element.
  A `${` anywhere else in the file, a key name, another key's value or inside a path, refuses the load,
  as does a name the file does not declare.

A start takes a placeholder's value from `--set <name>=<value>`, else from `default: start-root`;
with neither it refuses, naming the placeholder.
A value is cleaned of `.` and `..` elements first.
It must be absolute, hold no `${`, no line break and none of `*`, `?`, `[` and `\`, and not be `/`.
A checkout whose path holds one of those four characters is refused as a value, even where no grant holds a `*`.
It must resolve, through every link, to an existing entry of the declared kind and not to `/`.
The protected-file check runs after the values are filled.

A token file that opens with a placeholder follows the value the start gives,
such as `${account_dir}/.credentials.json` for a caller that runs each start under a login directory of its own.
The route then trusts the token of whatever file the caller's `--set` names, as the caller names every grant's path.
The file must exist at the start,
and a `write` grant covering it, or a `socket` grant on a directory above it,
refuses the start unless a read-only path covers it, as for any token file.

### `read_only`

`read_only` maps a name to a path that stays read-only inside the start,
even where a `write` grant covers the tree around it:

```yaml
read_only:
  git-hooks:
    path: ~/src/project/.git/hooks
  envrc:
    path: ~/src/project/.envrc
    missing: skip
```

- `path` takes the forms a grant's `path` takes:
  absolute or opening with `~` or a placeholder, with a `*` in its last element matching files, directories and links.
- `missing` is `refuse`, the default, `skip` or `forbid`.
  Under `refuse` a path that does not exist, or a pattern that matches nothing, refuses the start with 125.
  Under `skip` tenter prints one line opening `tenter:` that names the entry and the path, and starts without it;
  the path then stays as writable as the grants make it.
  Under `forbid` a path that exists is mounted read-only as under `refuse`,
  and one that does not is kept from appearing, as [below](#missing-forbid) says.
  `forbid` on a path holding a `*` refuses the grants file with 125.
- `type` is optional, and its one value is `file`: the entry then covers its path only where it is a regular file.
  An existing path of another type skips the entry, with no line; a missing path follows `missing`.
  A skipped entry protects nothing.

An entry grants nothing: the program reaches the path only through a grant that covers it.
tenter mounts each path read-only in the program's mount namespace, with every mount beneath it.
A start without the `namespaces` layer resolves and mounts none,
so there `missing: refuse` refuses nothing, `skip` prints no line and no link is refused.
A mounted read-only path wins over every grant beneath it:
under a read-only `.git`, a `write` grant on `.git/objects` writes nothing.
Writing, truncating, creating, removing and renaming inside the path fail with `EROFS`.
Every path outside the `write` and `socket` grants is read-only at the mount level already, as step 7 makes it;
an entry adds the refusal under such a grant.
A pattern covers the names it matched at the start;
a name the program creates later under the same pattern is writable.

The mount sits on the path with its links resolved.
tenter refuses the start with 125, naming the entry and the link,
when a link on the way to the path lies in a directory a `write` grant covers:
the program could replace that link and leave the mount behind on its old target.
A directory a `write` grant covers is the grant's path, with its links resolved, or a directory beneath it.

Each directory above a read-only path that lies in a directory a `write` grant covers is pinned: bound over itself.
A pinned directory cannot be removed or renamed from inside the start, and nothing can be renamed over it,
so the program cannot move `.git` aside and make a new `.git` with hooks of its own.
Its contents stay as writable as the grants make them.
The program can no longer remove a pinned directory such as `<common dir>/worktrees/<name>`,
which `git worktree prune` would remove.
A rename or hard link across a pin's or a read-only path's boundary fails with `EXDEV`.

#### `missing: forbid`

No mount keeps a name from appearing in a writable directory, so `forbid` watches for it instead.
For a path that does not exist at the start, tenter resolves every link on the way,
and takes its element: the first name on the way that does not exist.
A link on the way that lies in a directory a `write` grant covers refuses the start with 125, as for an existing path.

- The element's nearest existing ancestor is pinned, whatever its parent, so a watched directory stays in place,
  and so is each directory above it that lies in a directory a `write` grant covers.
  The ancestor may be a file, such as a linked worktree's `.git` above `.git/commondir`;
  where `.git` is missing, the ancestor of `${workdir}/.git` is `${workdir}` itself.
  An ancestor that is itself a read-only path keeps its read-only mount over the pin.
- Where a `write` or `socket` grant covers the ancestor, a directory,
  tenter watches it with inotify from outside the program's namespaces, armed before the program starts.
  The element appearing by a create, mkdir, mknod, link, symlink or rename ends the start with 125 at once,
  with a `tenter:` line naming the element and every entry that forbids it.
  A watch that loses events ends the start with 125 too,
  its line listing every read-only path, pin and watched forbidden path.
  An ancestor outside those grants is read-only at the mount level already, so tenter watches nothing there.
- Once the start has ended and no confined process remains, however it ended,
  a failed child start or proxy included, tenter checks each element again.
  It renames one that exists, once however many entries share it,
  to `<element>.tenter-forbidden-<random hex>` in the same directory, never over an existing name,
  prints a `tenter:` line naming the entries and both names, and exits 125.
  When the rename fails, or tenter cannot tell whether the element exists,
  the line names the element and says to run no git where it leads, and tenter exits 125.

Entries that share an element share one watch.
A start without the `namespaces` layer pins and watches nothing for `forbid` and runs no end check:
without a PID namespace nothing shows that no confined process remains.

`forbid` leaves open:

- the moment between the element's create and the start's end, and the time tenter stays stopped with the program:
  a host process that reads the element then follows it;
- a host process that creates the element during a start, such as host `git worktree add` creating `.git/worktrees`:
  it ends the start the same way and has its work renamed aside;
- a killed tenter, which runs no end check:
  the element keeps its name, and a later start mounts it read-only as an existing path, with no line;
- what the rename keeps: a git directory renamed aside stays one, and git run inside it follows its config.

tenter checks each path at the start, and each forbidden element again once the start has ended,
as [`missing: forbid`](#missing-forbid) says.
[Keeping git's hooks and config read-only](#keeping-gits-hooks-and-config-read-only) names the paths to list for git,
and [the caller's duties](#the-callers-duties) what a read-only path leaves open.

### `git_check`

`git_check` maps a name to a tree whose git places tenter records before the program starts,
watches during the start and checks again once the start has ended:

```yaml
git_check:
  workdir:
    path: "${workdir}"
```

- `path`, the entry's one key, takes the forms a grant's `path` takes but a `*`:
  absolute, or opening with `~` or a placeholder.
- The path must exist and be a directory.
  A missing path, one that is no directory,
  and one reached through a link that lies in a directory a `write` grant covers each refuse the start with 125,
  naming the entry: the program could replace that link and point the check elsewhere.
- A grants file without the section checks nothing.

The section works with the `read_only` git entries, not in their place:
those keep the work directory's own git paths from being written during the start, which a check at the end cannot.

**What tenter records.**
Before the program starts, tenter walks each tree, following no symbolic link and not descending into a `.git`.
It records:

- the tree's git places: each `.git` entry of any type,
  and each directory git would take for a bare repository, one holding a `HEAD` and either both `objects` and `refs`
  or a `commondir`;
- the git directories those places name: a `.git` directory or a bare layout names itself,
  a `.git` file the directory its `gitdir:` line names, and a `.git` link its target,
  or, where the target is a file, the directory that file's `gitdir:` line names;
  each git directory's `commondir` names its common directory, which may name another in turn, up to 40 files;
- each git directory's redirect paths: its `config`, `config.worktree`, `commondir` and `hooks`, each entry in `hooks`,
  a linked `hooks` followed, and the paths its config names, as below;
- the gitlink entries, mode `160000`, of the `index` of each git directory that is a `.git` entry's own,
  the first it names, by path;
  a gitlink's path is resolved against the work tree of each place whose own git directory it is.

A place or redirect path is recorded only where the start can write it:
under a `write` grant and under no read-only path.
A regular file is recorded by its content up to 16 MiB and by its metadata above that,
a directory by its device and inode, a link by its target and, where the start can write it, what it resolves to,
and any other type by its type.
Each directory on the way to a recorded path is recorded too, a link among them by its target.

**Paths the config names.**
tenter parses each git directory's `config` and `config.worktree`, whether or not the start can write them.
Each file `include.path` or `includeIf.<condition>.path` names is a redirect path, whatever the condition,
and is parsed in turn.
Each directory `core.hooksPath` names is a redirect path, with each entry in it.

- A relative include path resolves against the directory of the file that holds it, with that directory's links resolved.
- A relative `core.hooksPath` resolves against the work tree of each place naming the git directory,
  or a bare layout's directory, and also against each git directory those places name, where push hooks run.
  It resolves against the work tree `core.worktree` names too, itself relative to the git directory
  whose `config` or `config.worktree` holds it.
- `~/` resolves against `$HOME`, and `~<user>/` against that user's home in the user database;
  an unknown user refuses the start with 125.
- A `core.hooksPath` opening `:(optional)` has the prefix stripped,
  and its directory is followed whether it exists or not.
  An include path opening `:(optional)` is followed twice, missing or not:
  as the literal name, which git 2.53 reads, and with the prefix stripped, as git-config(1) documents.
- A path opening `./%(prefix)/` is an ordinary relative path; one opening `%(prefix)/` is skipped.
- A path of 4096 bytes or more is skipped, since the kernel opens none that long.

tenter parses git's config syntax: sections and subsections, the deprecated `[section.subsection]` header,
a bare variable name, `#` and `;` comments, quoted values, the `\"`, `\\`, `\n`, `\t` and `\b` escapes,
and line continuation by a trailing backslash.
A config file it cannot parse or larger than 16 MiB, and an include chain that loops or is more than 10 includes deep,
git's own limit, each refuse the start with 125 before the program runs, naming the file.
So do one git directory's includes that name more than 10,000 files, a file counted each time it is named,
or hold more than 64 MiB, a file counted once for each name and include depth it is read at.
So a config tenter cannot parse anywhere in the tree, a vendored repository's included,
refuses every start of the grants file until you fix or remove it.
A key that names a command, such as `core.fsmonitor`, `core.sshCommand`, `diff.external` or `filter.<driver>.clean`,
is not followed.

**Indexes.**
tenter parses index versions 2, 3 and 4, up to 256 MiB.
An index holding the split-index extension `link` or the sparse-index extension `sdir`, one of another version,
one larger than 256 MiB and one tenter cannot parse each refuse the start with 125 before the program runs,
naming the file and the way forward:
`git update-index --no-split-index` for a split index,
and `git sparse-checkout reapply --no-sparse-index`, which keeps the sparse patterns, for a sparse one.
A host git configured with `core.splitIndex` or a sparse index (`index.sparse=true`) therefore ends a start
whose index it writes during the start, since the index it writes is renamed as below;
turn both off for the repositories under a `git_check` tree.
A nested repository's state at the snapshot is taken as given, as everything the snapshot records is:
the check closes the route where the program makes host git enter a nested repository,
not the one where the caller's own `git add -A` does.

**Places the watch cannot see.**
What the walk cannot reach the watch cannot judge,
so the snapshot refuses with 125, before the program runs, a tree holding:

- a directory below its root that tenter cannot list, or in which it cannot `lstat` a listed name,
  where the start can write it or a `write` grant lies at or below it;
- a symbolic link whose target, resolved as far as it exists, lies outside every `git_check` tree,
  under a `.git` or inside a directory renamed aside,
  where the start can write the target or a `write` grant lies at or below it;
  a dangling link is judged by where it would lead.

The line names the path and says to make it readable, remove the link, or name a narrower `git_check` path.
A directory of the walk that tenter cannot read, where the start cannot write and no `write` grant lies below,
is passed over, and so is a link leading to such a place: the program can plant nothing there.
An unreadable git directory, `hooks` directory or `core.hooksPath` directory refuses the start wherever it lies.
A link whose target lies inside a tree is no refusal, since the walk reaches the target where it lies.
A tree's root tenter cannot read refuses the start with 125, naming the entry.

**The check.**
Once the start has ended, however it ended, and after the [`missing: forbid`](#missing-forbid) check,
tenter walks each tree again and compares it with the record before it renames anything:

- A place the start can write that is new or changed is renamed, by its `.git` or a bare layout's `HEAD`.
  So is each place below a recorded directory that another directory has replaced.
  Renaming a `.git` directory also renames the `HEAD` inside it,
  since git run inside the renamed directory would take it for a bare repository.
- A redirect path that appeared or changed is renamed alone; one that vanished is not.
- tenter lists each recorded git directory's hook directories again and parses its config files again.
  A path they now name that the record lacks counts as appeared where the start can write it.
  A config tenter can no longer parse, or one now larger than 16 MiB or included too deep,
  brings no further path in; the changed config is renamed itself.
  Includes past 10,000 files or 64 MiB are a path tenter cannot settle;
  the paths found up to that bound are still judged.
  A hook directory tenter cannot list is renamed where the start can write it, unless it is a tree's root,
  since git runs a hook it opens by name.
- tenter reads each recorded index again.
  A gitlink entry the record lacks whose path in the work tree holds a git place renames that place,
  as a new place is renamed.
  Where the start cannot write the place, the index is renamed instead where the start can write it,
  and where the place's rename fails, the index is renamed.
  The line then names the index's new name and each such gitlink's path with its place, and says,
  before you run git there, to remove the places or drop the gitlinks from the renamed index,
  such as with `GIT_INDEX_FILE=<new name> git update-index --force-remove <paths>`, and then move the index back:
  git reads a missing index as empty, and a commit from it drops every path not added again.
  An index whose rename fails too is a path tenter cannot settle;
  where the start can write neither the place nor the index, the gitlink draws nothing.
  An index tenter can no longer read, a split or sparse one included,
  is renamed with a line naming why where the start can write it, and is otherwise a path tenter cannot settle.
- A new or retargeted link on the way to a recorded place or redirect path is renamed where the start can write it,
  and nothing below it is judged.
  A tree's root turned link is renamed; a root that is otherwise no directory is a path tenter cannot settle.
- A directory below a tree's root that tenter cannot read is renamed where the start can write it,
  and so is a link the start can write that leads where the snapshot refuses one.
  Such a directory that the start cannot write, with a `write` grant below it,
  and a tree's root tenter cannot read are paths it cannot settle.

Each path goes to `<name>.tenter-forbidden-<random hex>` in the same directory, never over an existing name,
and tenter opens the directory one name at a time without following a link.
tenter prints a `tenter:` line naming the entry, the path and its new name, and exits 125.
A path it cannot read or rename draws a line naming it and saying to run no git where it leads, and tenter exits 125.
Every change to a recorded path the start can write counts as the program's,
a host process's or another start's included.
tenter reads every file itself and runs no git in a tree the program wrote.

**The watch.**
From the snapshot on, tenter watches each tree with inotify, in a watcher process of its own outside the program's namespaces.
The snapshot arms each directory's watch before it lists the directory,
and changes reported while the walk runs are judged once the snapshot is complete.
tenter starts the watcher before the program, and starts the program only once the watcher is ready.

- Each directory the walk lists is watched for names created, moved in, moved out or removed,
  and not for attribute changes, which a directory also reports for each child file.
- Each recorded git directory, `hooks` and each `core.hooksPath` directory is watched for the same name events.
- Each recorded `.git` file, each recorded redirect path that is a file, and each recorded index,
  is watched by itself for writes and attribute changes.
- A recorded redirect path or git directory outside the walked directories is watched through its directory,
  or through its nearest existing ancestor where that is missing, the watch moving down as each missing directory appears.
  Each existing directory above it, up to the first walked directory or the first directory the start cannot write,
  is watched for names too, so a directory on the way replaced by a link is a finding.
- A directory created, moved in or moved within the tree is walked again as the snapshot walks,
  each directory watched before it is listed.

Each change is judged against the snapshot as the check judges the tree, with the same test of what the start can write:

- In a walked directory, a place that is new or changed.
- In a watched git directory or hooks directory, only the names of its redirect set that appeared or changed;
  `HEAD`, `index.lock` and every other name there is not judged.
- A recorded index written, or an `index` renamed into place in a git directory that is a place's own,
  read again as the check reads it.
- A recorded redirect path that appeared or changed; one that vanished is no finding.
- A directory above a recorded path turned into a link is a finding; one replaced by another directory is walked as found.
- A writable directory tenter cannot watch for lack of read permission.
- A new or retargeted link in a walked directory that leads where the snapshot refuses one.

A finding ends the start with 125 before it is renamed:
the watcher kills the start's [cgroup](#running-a-program) through its `cgroup.kill`,
waits up to 2 seconds for it to empty, and only then renames the finding, as the check renames it.
With no process of the program left, nothing moves the renamed name back or writes a `HEAD` into a renamed `.git`
between the rename and the end.
A kill that leaves the cgroup holding a process still renames once the wait ends;
when tenter's own kill after the child exits leaves it populated too,
the start also prints the line of an unsettled start.
The watcher then judges the events still queued, and renames what they find, before it ends.
The rename restores the owner's search permission on each directory from the entry's path down,
and the owner's write permission on the directory it renames in, where the watcher's uid owns them,
since the program can take both from a plant's parent.
A rename refused for permission is tried again, up to three attempts in all.
Each finding prints one line in the check's form, naming the entry, the path and the new name, after the forbidden-path lines.
The end of the start a finding causes prints no line of its own.
A path the watcher cannot rename is a finding that renames nothing, and the start still ends with 125.
The check after the start still runs and judges the tree as it finds it, but passes over a name the watcher made.
It still judges the `HEAD` inside a renamed `.git` directory, so a `HEAD` made again there is renamed.

A forbidden path of [`missing: forbid`](#missing-forbid) that appears ends the start the same way,
and the watcher renames nothing: forbid renames it once the program has ended.

The watch ends the start with 125 in four more cases, each with one line:

- tenter's snapshot meets an inotify limit, before the program starts.
  The line names the directory and `fs.inotify.max_user_watches` or `fs.inotify.max_user_instances`,
  and says to name a narrower `git_check` path.
  The line of an inotify instance tenter cannot open names both settings and the process's limit on open files.
- A watch the walk adds for a directory that appears during the start meets a limit.
- The kernel reports a lost event.
- The watcher stops during the start, by a kill or a closed channel, or does not end within a fixed time of 2 seconds
  once the program has ended.
  The 2 seconds count only time in which no [hold](#freezing-starts-for-host-git) is live.
  Once they have passed, tenter sends the watcher a last stop, which it answers by ending or by saying that a hold is live,
  and tenter then waits as before.
  tenter kills a watcher that has not ended within those 2 seconds, unless it answers that a hold is live.
  The line names the entries and says to look for `.tenter-forbidden-` names under them.

A watcher that fails to start refuses the start with 125 before the program runs.

The bounds of the watch and the check:

- Each start walks every tree twice, build output and dependency directories included.
  On an AMD Ryzen AI 7 445 under Linux 7.3, with the tree on tmpfs,
  a snapshot and a check of a tree of 100,000 files in 10,000 directories holding 10 nested repositories
  took about 0.19 s together without a watch, and about 0.23 s with the snapshot arming 10,041 watches,
  as the `Unarmed` and `Armed` runs of `BenchmarkSnapshotAndCheckOfAGeneratedTree` in `internal/gitcheck` measure.
  Arming the watches took about 0.04 s, their difference.
  On the same machine and tree, one [`tenter freeze`](#freezing-starts-for-host-git) of a live `git_check` start over it
  took about 0.22 s from its hold request to its exit after the thaw,
  as `BenchmarkFreezeOfAGeneratedTree` in `cli` measures.
- A directory reached through a symbolic link is not walked,
  which the refusal of links leading where the program can write leaves to places the program cannot write.
- The start that renames a directory aside checks nothing inside it,
  so a `.git` hidden there stays where git, opening names directly,
  can follow it; a link into such a directory is refused or renamed as above.
- A git directory or work tree reached only from outside the tree is not checked,
  nor a git directory reached only from a `modules/<sub>` or `worktrees/<name>` that no place in the tree names.
- A script in the tree that a key of the repository's config names as a command is not checked:
  a read-only config can point host git at a script the program rewrites.
- An include under a `%(prefix)/` path is not followed, so a git installed under a `write` grant reads an include
  the check never sees.
- The global and system config are not read.
- A tenter that ends without reaching the check, such as a killed one, checks nothing,
  and the next start takes what is there as given.
- A process an unsettled start leaves in its cgroup can write after the check.
- Host git run without [`tenter freeze`](#freezing-starts-for-host-git) in a tree a start writes meets a change
  that stands until the watcher renames it, and follows it;
  the program can time a plant to such a run it sees in the shared tree, such as `.git/index.lock` appearing.
  A change stands up to 2 seconds longer while the kill waits for the cgroup to empty.
  A freeze closes that route, as its section says.
- A program of a start without `git_check` and without `namespaces` that reaches the registration socket can hold a start
  as the verb does, with no deadline, since it passes the watcher's checks of a peer:
  without `landlock` it reaches the socket by path, and under `landlock` only through a `connect` grant over it.
  A host process of the user outside every start can hold one as long as it likes, since a taken hold has no deadline.
- A split or sparse index that the caller's git writes ends the start, during a hold too,
  since the re-record at the release refuses it as the snapshot does.
  Run `git update-index --no-split-index` or `git sparse-checkout reapply --no-sparse-index` first.
- A directory on the path to a finding that another uid owns is not restored, nor is one above the entry's path.
  A `chmod` that lands again between a restore and the rename, past the retries,
  leaves the rename failing: the finding renames nothing, and the plant stands for host git after the start.
- Landlock's signal scope keeps the program from signalling the watcher, but not a host process of the same uid.
  A watcher such a process stops keeps its channel open, so tenter cannot notice it, and a plant made then stands until the check.
  At the end of the start tenter waits for a stopped or hung watcher only the fixed time above, then the last stop's answer,
  under every layer.
- A watcher that dies loses the findings still in its queue:
  what it renamed for them prints no line, and the check renames a hook among them a second time.
- While tenter is stopped, its 125 exit, forbid's renames and the check wait for tenter to be continued;
  the watcher's renames and its end of the start do not.
- A nested repository the program makes on purpose, a `git clone` into the tree included, ends the start at once.

### `env`

The program's environment holds each name under `keep` that tenter's own environment sets, with its value.
Beyond those it holds the `set` variables below and the [proxy](#the-proxy)'s alone.
The process that starts the program holds the caller's whole environment,
and it makes itself undumpable, so the program cannot read that environment through `/proc`.
A name is exact, or ends in `*` to keep every name with the prefix before the `*`, such as `LYM_*`.
A `*` anywhere else in a name, or a bare `*`, refuses the load.
A name tenter's environment does not set is skipped.
`env: {}` keeps no variable.

A kept name carries whatever the caller's environment holds, a token included; keeping it is the caller's choice.
A prefix keeps every name it matches, one the caller adds later included,
so the caller unsets a name the program must not get before it runs tenter.

`env.set` maps a variable's name to the value the program is given, whatever the caller's environment holds:

```yaml
env:
  keep: [PATH, HOME]
  set: {GOPATH: ~/go, CI: "1"}
```

The set variables follow the kept ones, and the proxy variables, which win, follow them.
A value opening with `~/` has the `~` expanded with the home directory; any other value is literal.
A name under both `keep` and `set` refuses the load;
a name under `set` that a kept prefix matches takes its `set` value.

### `network`

- `access` is `none` or `proxy`.
  While the `namespaces` layer is enforced, either way the program runs in a network namespace of its own
  that holds `lo` alone, so it reaches no host directly, the machine's own services on loopback included.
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

  - `port`, required, is the TCP port the proxy listens on, on the program's `lo`,
    or on the host's in a start without the `namespaces` layer.
    A port below 1024 fails a start with namespaces, since the program's namespace grants no privileged port.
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
An unreadable or malformed request, and a `CONNECT` naming no host and port, get 400.
For a `CONNECT` it:

1. refuses with 403 a port outside `untrusted.ports`;
2. resolves the host itself, so the program needs no DNS of its own;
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
| `credential.header`, required unless the route sets `authorization_tokens` and no credential | the request header the proxy sets to the credential |
| `credential.file`, required unless the route sets `authorization_tokens` and no credential | the file holding the credential, absolute or opening with `~`, read once at start and trimmed of its final newline |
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
2. refuses with 403 a request asking for a protocol upgrade, such as a websocket, by an `Upgrade` header,
   before it forwards anything;
3. refuses a method and path no `allow` pattern matches;
4. with `authorization_tokens` set, refuses a request whose `Authorization` carries no token of the listed files;
5. with `deny_body` set, reads the body whole, up to 16 MiB (16777216 bytes),
   and refuses a body over that size, one that is not empty and not JSON,
   one nesting objects and arrays deeper than 10000 levels,
   one naming a member of an object twice, and one a selector matches;
6. forwards `Content-Type`, `Content-Encoding`, `Accept`, `User-Agent` and the route's `headers`,
   and the body with its length and transfer encoding, one read under `deny_body` with its length alone,
   and drops every other header the program sent;
7. sets the credential header to the credential, over any value the program sent.

A route with `authorization_tokens` may leave out `credential`:
it then sets no header, and tenter reads and protects no credential file for it.
A route with neither `credential` nor `authorization_tokens` refuses the load.

The query string is forwarded unchanged and is not matched.
The proxy verifies the upstream's certificate against the system roots
and dials one address it has vetted as for a `CONNECT`.
It never follows a redirect: a 3xx answer reaches the program unchanged.
It streams the answer back as it arrives and closes the connection after it.
A failed lookup, dial or TLS handshake, and an upstream with no address the proxy may dial, answer 502.
Each request is a `request` event with its bytes both ways; no trusted route has a budget.

A selector is member names joined by `.`, each optionally followed by `[]`, once per array level,
to descend into every element,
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
| `file`, required | the file holding the token, absolute or opening with `~` or a [placeholder](#placeholders) |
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
and no [read-only path](#read_only) covers the file, so the program cannot put a token of its own there.

The unix listener is a socket file of mode 0700, so only the caller's uid may connect to it;
grant the program `connect` on it.
tenter binds it holding an exclusive `flock` on `<unix_socket>.lock`.
It removes a socket file at the path whose connect is refused, as one a killed start leaves,
and refuses the start when a socket there accepts a connect or the path holds a file that is no socket.
tenter removes the socket file when its proxy stops;
a start refused before tenter tries to start its child leaves the file for the next start to replace.

#### Budgets

The proxy counts every byte the program sends to an untrusted host:
the `CONNECT` request's line and headers, and every byte the program writes into the tunnel.
A request's line and headers count against `session_bytes` whether or not its tunnel opens,
and against the host's budgets once its port is among `untrusted.ports`.
Every request the proxy refuses, a refused port and a non-`CONNECT` request included,
counts its line and headers against `session_bytes`, but one a trusted route answers 502.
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
A write past `session_bytes` or `daily_bytes` closes its tunnel, and every later untrusted tunnel is refused,
under `daily_bytes` for the rest of that UTC day.
A new host name past `new_hosts` is refused before any lookup,
so a start's host names hold at most `new_hosts` names of 253 characters, inside `session_bytes`.
Once `session_bytes` is spent, the proxy answers a later 400 or 403 without an event of its own,
a trusted route's included, which bounds what refusals add to the events file.
A trusted route's allowed requests are still forwarded and recorded, and its 502 still writes a `refused` event.
Under `log`, or with `session_bytes` unset, each refused request writes its own event.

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
| `refused` | `conn`, `target`, `reason`; [few](#budgets) once `session_bytes` is spent under `enforce` |
| `end` | `status`, the status tenter exits with, 125 for a forbidden path or git check finding met after the program ends included |

`conn` numbers the connections of one start, tying a tunnel's `connect` to its `close`.
`bytes_out` counts every byte the program sent: the `CONNECT` request's line and headers and every byte it wrote into the tunnel,
or a trusted request's line, headers and body.
`bytes_in` counts the bytes the upstream sent back, and for a trusted request every byte of the answer the proxy wrote.
When an event cannot be written, the proxy closes every connection it holds, open tunnels included,
and cancels the forwarded requests in flight.
It refuses every later connection, and the `close` and `request` events of the connections it closes are lost.
Once the proxy serves the program, tenter then ends the start and exits 125 with a line naming the failed write;
a start that fails before that exits 125 with its own failure's line.
The `end` event is the exception: it is written last, and a failure to write it changes no exit status and prints no line.

### Refusals

tenter refuses with 125 a file that holds no grant, an unknown key at any level, more than one YAML document,
or a grant it cannot check, naming the grant.
It refuses a file without its `env` or `network` section, naming the section,
and one without `network.access` or `network.local_tcp`, naming the key.
It refuses a name under `env.keep` or `env.set` that is empty or holds `=`, a name under both,
an `env.keep` name holding `*` other than at its end, a bare `*`,
and a value of `access` or `local_tcp` it does not take.
It refuses a placeholder whose name does not match `[a-z][a-z0-9_]*`, whose `kind` is missing or neither `dir` nor `file`,
or whose `default` is other than `start-root`.
It refuses a `${` anywhere but at the opening of a grant's, a `read_only` entry's or a `git_check` entry's `path`
or an `authorization_tokens` entry's `file`, one there with no `}` or with an invalid name,
a `${<name>}` followed by anything but `/` and more path, or by a path holding a `.` or `..` element,
and a placeholder the file does not declare.
It refuses `proxy` under `access: none`, `access: proxy` without `proxy`, a `proxy` section without `port` or `events`,
a port outside 1 to 65535, and an `events` path neither absolute nor opening with `~`.
It refuses an `untrusted.mode` other than `log` or `enforce`, a missing one, and a negative budget.
It refuses `daily_bytes` without `daily`, `daily` without `daily_bytes`,
and a `daily` section without `key` or with a `state` path neither absolute nor opening with `~`.
It refuses a `unix_socket` path neither absolute nor opening with `~`,
and two trusted routes naming one `upstream`, case-folded, in a file that sets `unix_socket`.
It refuses a trusted route whose name is empty, opens with another character than a letter or digit
or holds one other than letters, digits, `.`, `_` and `-`,
one without `upstream` or `allow`, one without `credential.header` or `credential.file` unless it sets
`authorization_tokens` and no credential, an `upstream` that is no host name,
a header name that is no HTTP token, a `credential.file` neither absolute nor opening with `~`,
an `allow` pattern that is not a method of `A` to `Z`, one space and a path opening with `/`
and holding no space, `?` or `#`, and a malformed selector.
It refuses `authorization_tokens` on a route without `Authorization` under `headers`
or with `Authorization` as `credential.header`,
an entry without `file` or with a `file` neither absolute nor opening with `~` or a declared placeholder,
and a `field` holding an empty member name.
It refuses a `read_only` entry with an empty name, one that is no mapping, a key other than `path`, `missing`
and `type`, no `path`, a `path` a grant's `path` may not hold, a `missing` other than `refuse`, `skip` or `forbid`,
`forbid` on a path holding `*`, or a `type` other than `file`, naming the entry.
It refuses a `git_check` entry with an empty name, one that is no mapping, a key other than `path`, no `path`,
a `path` a grant's `path` may not hold, or a `path` holding `*`.
A `read_only` or `git_check` entry written as a YAML alias, such as `again: *hooks`, and a key in one written so,
are checked and loaded as what their anchors mark.

It refuses with 125 a start where a grant covers the events file, the daily state file
or a route's token file with `write` or `socket`:
the grant's path, with every link resolved, is the file or a directory above it for `write`,
and a directory above it for `socket`.
The program could otherwise erase its record or its spending, or plant a token;
`socket` lets it remove the file.
A grant that only reads such a file is allowed.
The grants file is not among these files: the [config directory](#config-directory) is read-only inside a start,
and a change to it refuses the next start until it is approved.
A [read-only path](#read_only) over the events file or a token file
lifts the `write` and `socket` refusal, since the program writes and removes nothing under it.
The refusal stays when a link on the file's path lies in a directory a `write` grant covers,
when `missing: skip` or `type: file` skipped the path,
and in a start that mounts nothing: one without the `namespaces` layer or a nested one.
tenter appends to the events file through the descriptor it opened at the start,
so a read-only path over it never stops tenter.
The daily state file stays refused: tenter replaces it by rename at every budget update, which would end the start.
After a start that a host replace ended, check the token files before the next start:
a host process that replaced one by rename let the program write the new file before the start ended,
and the proxy reads a token file at each request.
Take nothing in the events file at its path as that start's record:
a replaced events file holds what the program wrote and none of the start's events.
It refuses a grant that covers the daily lock file `<state>.lock`, the unix socket's lock file `<unix_socket>.lock`
or a trusted route's credential file with any access.
A process that opens a lock file can hold its `flock` forever, whatever mode it opened it with,
and stall every start under the key or on the socket's path;
a process that reads a credential file holds the credential.
A read-only path over such a file lifts none of this:
a read-only open still holds a `flock` and still reads a credential.

It refuses with 125 a start whose watch on the read-only paths, pins and forbidden paths the kernel refuses.
The line names the path when the refused watch is a directory's,
and `fs.inotify.max_user_watches` and `fs.inotify.max_user_instances` at an inotify limit.
A start also ends with 125 when a host process replaces, removes or renames a read-only path or pin,
or the watch loses events, with one line naming the path, or every read-only path, pin and watched forbidden path.
It ends with 125 when a forbidden path appears.
It exits 125 after renaming one aside, or failing to check or rename one,
as [`missing: forbid`](#missing-forbid) says.

### The approval store

The approval store is a directory per machine, `.local/state/tenter/approved/` under the home directory
the password database gives the user, not the one `$HOME` names.
A start joins it to the protected paths:
a `write` or `socket` grant that covers the store or lies at or inside it refuses the start with 125,
whether or not the store exists yet.
The program could otherwise rewrite an approval.
Every start's rules let the program read the store, so a confined program reads every entry:
the approved copies, reports and directory paths of every config directory approved on the machine.
A config directory's files are therefore readable to every program tenter confines on that machine.

[`tenter approve`](#approving-a-config-directory) writes the store.
Every start checks the store before it parses the grants file.
It refuses with 125 a config directory with no approval, or whose files differ from the approved ones,
and a [layer](#requirements) the approval shows enforced that is missing now.

A start without `landlock` lets the program rewrite the store,
and one without `terminal` lets it type an approval into your shell.
Once every process of such a start has ended, remove the store and approve each config directory again:
a process left running could write it again.

## Freezing starts for host git

```sh
tenter freeze [-C <dir>] [--] <command> [<args>]
```

The verb runs the command, in `<dir>` (the working directory by default), with every registered `git_check` start
that can write what the command reads frozen and checked, so the command never meets a plant the watch has not reached.
`--directory` is the long form of `-C`.
Run host git in a `git_check` tree during a start only through it.

- **Matching.**
  The verb resolves `<dir>`, its git directory and its common directory without running git,
  and adds the redirect paths the starts whose trees hold `<dir>` record.
  A start matches when one of those paths lies in one of its trees or under one of its `write` grants,
  or when one of its trees or `write` grants lies at or below a gitlink path of `<dir>`'s index,
  since host git enters a nested repository below `<dir>` through a gitlink.
  An index the verb cannot read makes every start whose tree or `write` grant lies below `<dir>`'s work tree match.
  With no matching start the verb releases the registration directory's lock and runs the command directly,
  so a start registers while it runs.
  Matching reads `<dir>` alone, not `GIT_DIR`, `GIT_WORK_TREE` or the command's own `git -C` or `--git-dir`,
  so name the tree git works in with the verb's `-C`.
  The verb finds starts in the registration directory its own `XDG_RUNTIME_DIR` names,
  so run it with the value the start had.
- **Holds.**
  For each matching start with a live watcher the verb asks for a hold, which lasts as long as its connection.
  The first hold freezes the start's cgroup through `cgroup.freeze`, waits for `cgroup.events` to show it frozen,
  looks for git lock files, and runs the full check: the check after the start, with the index judging,
  the unwatched-place judging and a fresh read of every recorded file.
  A finding is renamed and ends the start with 125, and the verb prints its line on its own standard error too;
  when every finding was renamed the verb still runs the command, since the tree holds no plant and no program process is left.
  The watcher judges no event while a hold is live, and takes every change made during it as the caller's:
  when the last hold is released it takes the trees into its record again, as the snapshot takes them, and thaws the start.
  Content the snapshot refuses, such as a split index, met then ends the start with 125 without a rename.
  A hold covers the git check's watcher alone:
  a command that replaces a read-only path or creates a forbidden one, such as `git config` or `git worktree add`
  under the templates, still ends the start.
- **Timeout.**
  A hold has a hard timeout of 10 seconds over the freeze, the wait for it, the lock look and the check.
  A hold not taken within it thaws the start, and the verb refuses with 125 without running the command.
  The check runs on after the thaw, and the watcher judges the changes the program makes meanwhile once it has ended.
  Changes past the room of the inotify queue in that time are lost events, which end the start.
  A new hold asked for in that time waits for the first of those changes to be judged,
  and the ones read after it are dropped.
  The check's full walk can take longer on a disk or a larger tree.
  A taken hold has no deadline, and a frozen start costs the program that time.
- **Lock look.**
  After the freeze the watcher looks for every name ending `.lock` in the start's recorded git directories
  and in the git directory and common directory of `<dir>`, below them too, their `objects/` excepted.
  A lock file found thaws the start and refuses the hold, since a process of the start may hold it.
  The look checks that the file exists, not which process holds it open.
  A verb that joins a freeze under way shares the look's result,
  and then looks in the git directories of its own `<dir>` that the look did not search, while the start stays frozen:
  a lock file found there refuses that verb alone.
- **The command.**
  The verb creates a cgroup `freeze-<id>` below its own cgroup, and starts the command in it, outside every start,
  with its own environment and standard streams:
  it starts a hidden role of its own binary there, which execs the command.
  When the command exits, the verb kills what is left in that cgroup; a command cgroup still populated at the release
  makes the watcher kill the start, and tenter print a line saying so.
  The verb exits with the command's status, 128 plus its signal, 127 for a command not found and 126 for one it cannot run,
  a start held or not.
  A role that cannot be started in the cgroup is a refusal.
- **Refusals.**
  A refusal exits 125 without running the command, in one line, after the lines of any findings.
  A matching start whose watcher answers no hold is judged by its registration file's lock:
  a removed file means the start ended and was checked, and the start is passed over;
  a file still there means tenter died before its check or the start ended unsettled, and the line says to check the trees,
  write `1` to the cgroup's `cgroup.kill`, wait for `cgroup.events` to show it unpopulated,
  and remove the registration file, its socket and the cgroup directory.
  A lock still held after 2 seconds names the registration file and the pids of tenter and its watcher,
  and says to continue a stopped one with `SIGCONT`, or run the command again once that start has ended.
- **Bounds.**
  A start without a `git_check` section registers nothing and is not frozen.
  A start that registers while a command runs is not frozen for it.
  A host git run without the verb stays the caller's duty.
  A command whose processes outlive the release's kill, such as one in uninterruptible sleep, ends the start.
  A watcher that dies while a hold is live leaves the start frozen; the verb kills that start's cgroup, and the start is killed.
  The watcher takes the peer of a hold through `SO_PEERPIDFD` and refuses one it cannot read, one that has exited,
  one outside its user namespace and one in a `tenter-` cgroup, so no program of a `git_check` start or of a start with `namespaces`
  can freeze a start; the [bounds of the watch](#git_check) name who else can.

## What the restriction leaves open

**File metadata.**
Landlock gates no change of a file's times, mode, owner, group or extended attributes.
Inside the `write` and `socket` grants on directories and regular files, which a start clones,
the program changes them freely, across the whole tree of a `socket` grant too.
Outside those grants it can change none, as [step 7](#running-a-program) mounts everything there read-only, except:

- A start without the [`namespaces` layer](#requirements) makes no mount,
  so the program changes the metadata of any file you own.
- A descriptor opened outside the program's namespace, inherited from the caller or passed over a unix socket,
  refers to the host's mount and keeps metadata changes open.
- A mount the host makes after the start reaches the start with the host's flags.
- A file reachable both through such a grant and from outside it, such as through a hard link,
  takes the metadata change made through the grant, as it takes a content write.
- A start without `landlock` and without `proc` sees the host's `/proc`,
  whose `/proc/<pid>/root` entries of your other processes reach the host's writable mounts.
- A `write` grant on a device, fifo or socket takes content writes,
  while a metadata change by path on it answers `EROFS`.
- A host process that renames another file over a cloned grant's path, or removes that path,
  detaches the clone inside the start.
  Descriptors the program already holds keep the replaced file,
  and the path then resolves on the read-only mount, where a write or create answers `EROFS`.

A rename or hard link between two sibling grants, such as a temp directory and the work directory, answers `EXDEV`;
`mv` falls back to a copy, and a caller that needs the rename grants a common parent instead.
The Go package's `Restrict` and its other entry points make no mount,
so a process they confine can change the metadata of any file its user owns.

**The machine's `/proc` without the `proc` layer.**
A start without the [`proc` layer](#requirements) leaves `/proc` the host's, reachable through a grant.
`/proc/self` names the calling process, but a pid from `getpid` or `$$` names another process's entry there,
and a tool that lists `/proc`, such as `ps`, shows the host's pids.
With the layer, `/proc` lists the program's PID namespace alone,
while its machine-wide files, such as `/proc/meminfo`, stay readable through a grant.

**The caller's terminal.**
The program holds it on its standard descriptors, or opens it through a grant on `/dev/tty`.
Such a grant's `ioctl` access reaches every terminal ioctl.
Landlock gates no ioctl on a descriptor opened before the restriction, and the seccomp filter allows ioctl.

A grant reaches the user's other pseudo-terminals when its path lies at, beneath or above `/dev/pts`
and it gives `read`, `exec`, `write` or `ioctl`, as one on `/dev` or `/` does.
A start that is not nested, with the `namespaces` and `landlock` layers, whose grants reach `/dev/pts`
shows a private devpts instance there and at `/dev/ptmx`,
so the program reaches only the pseudo-terminals it opens itself, and its own terminal.
A name lookup of its own terminal, such as `ttyname` or `tty`, then finds none under `/dev/pts`.
A start without `landlock` mounts no such instance,
and its program reaches every pseudo-terminal as it reaches every other file.
A start without `namespaces` that is not nested refuses a grant that reaches `/dev/pts` with exit status 125,
since it can show no private instance;
a grant on `/dev/ptmx`, `/dev/tty` or `/dev/null` is not refused.
Every start refuses a grant on one entry under `/dev/pts`, other than `/dev/pts/ptmx`, with exit status 125,
since the entry names a pseudo-terminal by a number the host reuses.

The `terminal` layer closes one use of that channel: TIOCSTI,
which pushes input into the caller's shell to run unconfined once tenter exits.
With `dev.tty.legacy_tiocsti` at `0`, the kernel refuses TIOCSTI to a process without `CAP_SYS_ADMIN`.
The layer is judged whether or not a standard descriptor is a terminal,
since a grant on `/dev/tty` reaches the controlling terminal either way.
The program holds no capability, under a caller running as root too, so that refusal binds it.
Two uses stay open:

- A process the program starts can make its group the terminal's foreground group with TIOCSPGRP,
  and so read what the caller types while it runs.
  Neither Landlock nor the seccomp filter gates the call.
- What the program writes to the terminal reaches the terminal emulator.
  The emulator's replies to query sequences arrive as the terminal's input.

Run a program you do not trust on a terminal of its own, such as a pane of a terminal multiplexer,
rather than on your shell's terminal.

## The caller's duties

tenter confines the program's files, environment and network, as far as the enforced layers reach;
these stay the caller's to close:

- Host git in a `git_check` tree.
  Run it during a start only through [`tenter freeze`](#freezing-starts-for-host-git), also where `GIT_DIR` points git elsewhere.
- An index the check renamed for a gitlink entry.
  Remove the place the entry leads to, or drop the entry from the renamed index, before you move the index back and run git there.

- Channels outside the network.
  Whatever the caller relays from the program, such as its output to a chat service, a less confined process,
  an issue tracker or a pull request body, leaves through the caller and not through tenter.
- Writing inside and running outside.
  A file the program writes under a granted path, such as `.git/config`, `.git/hooks`, `.envrc`,
  an editor's tasks or a Makefile, runs unconfined once a process on the host acts on it.
  List such files under [`read_only`](#read_only), so they stay read-only inside the start;
  [Keeping git's hooks and config read-only](#keeping-gits-hooks-and-config-read-only) names git's.
- What a read-only path leaves open:
  - a hard link made before the start, or a host bind mount, that shows a read-only file under another path a grant covers;
  - what the program planted before this start, such as a hook an earlier start without the entry wrote;
  - a path `missing: skip` skipped, an entry `type: file` skipped, and a name a pattern did not match at the start;
  - the window [`missing: forbid`](#missing-forbid) leaves:
    a host process that reads a forbidden path between its appearance and the start's end follows it;
  - a key in the repository's own config that names a path, such as `include.path`, `includeIf.*.path`
    or `core.hooksPath`, which points git at that path:
    the program can write it where it lies in a directory a `write` grant covers outside the templates' git entries.
    A tree under [`git_check`](#git_check) has such a path renamed aside as the watch finds it during the start,
    and once the start has ended, so list that path under `read_only` to keep it from being written at all;
    a tool that writes that path inside a start, such as husky's install writing `.husky/_`,
    then fails with `EROFS`, or ends the start with 125 under `forbid`;
  - a `commondir` the program creates in a submodule's git directory it can write,
    which `GIT_COMMON_DIR` does not override;
  - a worktree added after the start, with its `commondir`, `config.worktree` and `modules`,
    and a submodule added after the start, with its `hooks` and `config`;
  - another start, confined or not, that writes the same tree: the mounts and pins bind this start alone;
  - a write in the moment between a host replace and tenter ending the start,
    or for as long as tenter stays stopped with the program, a stop the program can cause itself,
    such as by sending `SIGSTOP` to its own process.
- Not replacing a read-only path from the host while a start runs.
  Each replace ends the start with 125:
  a host `git config` that rewrites a read-only `config`, a tool that re-renders a read-only file by rename,
  and `git worktree remove`, `git worktree prune` or `git config --worktree`
  in another worktree whose paths the start names.
  After such an end, check every path the line names:
  the program may have written the new entry before the start ended.
  Creating a forbidden path from the host during a start ends it too, and renames the host's work aside;
  so does a host `git worktree remove` or `git worktree prune` that removes a read-only `.git/worktrees`.
  Creating or changing a git place or a redirect path from the host
  under a [`git_check`](#git_check) tree during a start,
  outside [`tenter freeze`](#freezing-starts-for-host-git),
  ends it too, and renames the host's work aside, a host `git clone` or `git init` there included.
  While tenter stays stopped with the program, its read-only watch acts on nothing and the proxy serves nothing,
  and a process the program moved out of its process group runs on;
  the git check's watcher renames and ends the start all the same;
  a stopped start the caller did not stop is a further reason to replace no read-only path until the start ends.
- No host `git worktree repair` or `git worktree move` on the work directory during a start.
  `move` rewrites the worktree's `.git` file in place, and `repair` does so where the file needs repair,
  which neither the read-only mount nor the watch stops; `move` also renames the work directory itself.
- Checking each forbidden path and `git_check` tree before running git there after tenter is killed,
  and running no git inside a directory renamed aside.
- Which start gets which policy.
  tenter knows none of the caller's roles; the caller hands each start the file it should get.
- What `env.keep` passes on, since a kept token goes to the program with its value.
- Watching the events file, since tenter sends no alert.
- No hard link or bind mount that shows the events file, the daily state or lock file,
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

### Keeping git's hooks and config read-only

A start knows nothing of any program, git included, except in [`git_check`](#git_check),
which reads git's layout and config itself.
At git 2.53, a caller keeps git's hooks and config read-only by listing these paths under `read_only`:

- In a repository's own worktree, each with `missing: forbid`:
  `.git/hooks`, `.git/config`, `.git/commondir`, `.git/config.worktree`, `.git/worktrees` and `.git/modules`.
  List `HEAD` at the root of the worktree with them:
  without it git takes nothing there for a bare repository, which it would follow where `.git` is missing or invalid.
  The templates list these, with `.git` itself under `type: file`.
- In a linked worktree: the worktree's `.git` file, `<common dir>/hooks`, `<common dir>/config`,
  `<common dir>/worktrees/<name>/commondir`,
  and `<common dir>/worktrees/<name>/config.worktree` where `extensions.worktreeConfig` is set.
  Objects, refs, the index and `HEAD` stay writable.
- In a repository with submodules: the `hooks` and `config` of each submodule's git directory `<git dir>/modules/<sub>`,
  and of `modules/<sub>` beneath it for a nested submodule, and the submodule's `.git` file in its worktree.
  Host git runs and reads them, such as `post-checkout` in `git submodule update`.
  `<git dir>` is `.git` in a repository's own worktree and `<common dir>/worktrees/<name>` in a linked worktree,
  since each worktree keeps its own `modules`.

A `write` grant on the common directory also reaches the git state of the repository's other worktrees,
which host git reads when it runs there, so list that state too:

- For the main worktree, when the start works in a linked one:
  `<common dir>/config.worktree` where `extensions.worktreeConfig` is set,
  and `<common dir>/modules/<sub>/hooks` and `config` for each of its submodules.
- For each other linked worktree: `<common dir>/worktrees/<other>/commondir`,
  its `config.worktree` where `extensions.worktreeConfig` is set,
  and `<common dir>/worktrees/<other>/modules/<sub>/hooks` and `config`.

A `config.worktree` overrides `config`, so a `core.hooksPath` the program writes there
points host git in that worktree at hooks of the program's, and `GIT_COMMON_DIR` does not stop it.
List each name that may not exist at the start, such as a `config.worktree` or a `commondir`, with `missing: forbid`:
`missing: skip` would leave the name writable, and `missing: refuse` refuses the start.
A pattern takes `*` in its last element alone, so no path covers `<common dir>/worktrees/*/commondir`;
list each other worktree by itself, from a listing of `<common dir>/worktrees/`.

The `.git` file and a `commondir` file name where git finds the common directory,
so a program that writes either points git at hooks it wrote.
git reads `commondir` in any git directory where it exists,
the common directory and a repository's own `.git` included.
Run git on the host with `GIT_COMMON_DIR` set, which git takes over a `commondir` file.
The git that [`tenter approve`](#approving-a-config-directory) runs does not take the variable,
so a planted `commondir` chooses the config that git reads and the commits it lists.
git clears `GIT_COMMON_DIR` for a submodule's git process,
so that does not cover a `commondir` the program creates in a submodule's git directory.
Where the program must not plant hooks in a submodule, list that submodule's whole git directory under `read_only`;
the program then cannot commit, fetch or check out in that submodule either.
Resolve `<common dir>` with `git rev-parse --git-common-dir` on the host,
and a submodule's git directory with `git rev-parse --git-path modules/<sub>` in the worktree that holds it.

### Commits in a linked worktree

The templates grant nothing in a linked worktree's git directory or common directory, so git fails there.
At git 2.53 a linked worktree commits with writes to its own admin dir, `<common dir>/worktrees/<name>`,
and to `objects`, `refs` and `logs` under the common directory alone.
A caller who wants commits there grants:

- `read` on `<common dir>`;
- `read` and `write` on `<common dir>/objects`, `<common dir>/refs`, `<common dir>/logs`
  and `<common dir>/worktrees/<name>`;

and lists under `read_only`:

- `<common dir>/worktrees/<name>/commondir` and the worktree's `.git` file, with `missing: refuse`;
- `<common dir>/worktrees/<name>/config.worktree`, with `missing: forbid`.

No grant that changes files covers the common directory's root,
so its `config`, `hooks`, `packed-refs` and `modules`, every other worktree's admin dir under `worktrees/`,
and a `commondir` at its root stay read-only at the mount level.
The hooks there are read and not executable inside the start, so git runs none of them.
A commit that makes git pack its refs prints an error on `packed-refs.lock` and still succeeds;
`git pack-refs`, `git gc` and deleting a packed ref fail.

These grants leave open:

- every ref and object of the common directory:
  the program can move, delete or forge another worktree's branch, and add or remove objects other worktrees reach;
- an existing commit, tree or blob id read as content the program chose, with no ref moved:
  it can overwrite an object file or pack under `objects`, add a `refs/replace/<id>` ref,
  or remove an object and name in `objects/info/alternates` a store holding other content for its id.
  git outside every start then reads that content for the id, in a checkout and a fresh worktree alike,
  `git status` shows nothing, and comparing branch tips detects none of it;
- a commit the program forged on another worktree's branch, whatever it holds, a config directory included,
  which reaches that worktree once host git checks the branch out there;
- a `modules/<sub>/` git directory the program creates in its admin dir,
  which git outside tenter follows for a submodule whose `.git` file the program wrote;
- a `.git` or bare layout the program writes inside the worktree,
  which a [`git_check`](#git_check) tree over the worktree renames aside,
  within the bounds [the templates' git entries](#the-templates-git-entries) name.

### The templates' git entries

The [templates](#templates) list these entries under `read_only`, each with `missing: forbid`:

| Entry | Path | What it keeps |
| --- | --- | --- |
| `git-file` | `${workdir}/.git`, with `type: file` | a linked worktree's `.git` file, whose `gitdir:` line names its git directory; a `.git` directory skips it |
| `git-hooks` | `${workdir}/.git/hooks` | the hooks |
| `git-config` | `${workdir}/.git/config` | the config |
| `git-commondir` | `${workdir}/.git/commondir` | the file that names another directory as the common directory |
| `git-config-worktree` | `${workdir}/.git/config.worktree` | the worktree's config under `extensions.worktreeConfig` |
| `git-worktrees` | `${workdir}/.git/worktrees` | each other linked worktree's `commondir`, `config.worktree` and `modules` |
| `git-modules` | `${workdir}/.git/modules` | each submodule's git directory, with its `config`, `hooks` and `commondir` |
| `git-bare-head` | `${workdir}/HEAD` | the root from becoming a bare repository, which git would follow where `.git` is missing or invalid |

The entries under `.git` are, at git 2.53, every path in the git directory from which git reads config or hooks,
or finds another git directory with no config key naming it.
With `git-file`, they cover the shapes the work directory's `.git` takes: a directory, a linked worktree's file, or none.
`.git/info/attributes`, `.git/objects/info/alternates`, `.git/remotes`, `.git/branches` and `.git/info/exclude`
get no entry: none runs a command or sets config.

Inside a start, git commits and checks out a branch without tracking in a repository's own worktree.
What fails:

- writing `.git/config`: `git remote add`, `git branch --set-upstream-to`, `git submodule init`,
  and a checkout that sets up tracking;
- writing under an existing `.git/modules` or `.git/worktrees`, such as `git worktree prune` removing a stale entry;
- every git command in a linked worktree, whose git directory lies outside the templates' grants;
- writing a `HEAD` at the root of the work directory, a tracked file of that name included;
  creating one where there is none ends the start with 125.

`git worktree add`, `git submodule add` and `git init` create a directory under one of these paths, or `.git` itself.
They fail with `EROFS` where that path exists at the start,
and end the start with 125 where it does not, `git init` in a work directory without `.git` included.

The entries cover the work directory's own `.git` and the `HEAD` at its root alone.
The templates also name `${workdir}` under [`git_check`](#git_check),
which covers the rest of the work directory, during the start and once it has ended:
a `.git`, `.git` file or bare repository layout the program writes or changes in a subdirectory,
a gitlink's `.git` included, is renamed aside and the start exits 125.
So is a nested repository that a gitlink the program adds to an index leads to, or that index.
So is a `config`, `config.worktree`, `commondir` or hook the program writes or changes in a git directory
such a place names, and a file or hook directory a key of that git directory's config names.

The entries and the check leave open, to git run outside tenter in a work directory a start has written:

- the bounds of the watch and the check: the time between a change and its rename during the start,
  in which host git run without `tenter freeze` follows what is there;
- a directory reached through a symbolic link, which the check does not walk;
  a link leading outside the tree to where the start can write is refused or renamed;
- what lies inside a directory renamed aside;
- a git directory or work tree reached only from outside the tree;
- a git directory reached only from a `modules/<sub>` or `worktrees/<name>` that no place in the tree names;
- a directory tenter cannot read where the start cannot write, and what lies below it;
- a script in the tree that a key of the repository's config names as a command,
  such as `core.fsmonitor` or `core.pager` naming a file the program rewrites;
- an include under a `%(prefix)/` path;
- the global and system config;
- a tenter that ends without reaching the check, and a process that outlives the check:
  one an unsettled start leaves.

While a start is live, run host git in its work directory through [`tenter freeze`](#freezing-starts-for-host-git).
A git that runs without it, such as an editor's, is narrowed by these options:

```sh
git -c safe.bareRepository=explicit -c core.fsmonitor=false -c core.hooksPath=/dev/null status --ignore-submodules=all
```

Tested on git 2.53, each part stops one route:

- `safe.bareRepository=explicit` refuses to discover a bare repository,
  such as a layout the program writes at the work directory's root;
  it still follows a `.git` file that names a bare repository.
  It needs git 2.38 or later, and git reads it only from the system, global and command-line config, as here.
- `core.fsmonitor=false` overrides a `core.fsmonitor` the repository's config sets.
- `core.hooksPath=/dev/null` disables every hook.
- `--ignore-submodules=all` keeps `git status` from entering a gitlink's repository,
  a `.gitmodules` the program wrote included.
- `-c diff.ignoreSubmodules=all` keeps `git status`, `git diff`, `git commit -a`, `git stash`, `git checkout -b`
  and `git rebase` out of a gitlink.
  `git add -A`, `git add .`, `git diff-files`, `git diff-index HEAD` and `git describe --dirty` still enter it,
  and so does `git -c submodule.recurse=false status`.
- `core.fsmonitor=false` on the command line reaches the submodule's git process,
  but a `filter.<driver>.clean` there still runs, and the program chooses the driver's name.

It leaves open a planted `.git` file, whose `gitdir:` line git follows to any path,
a `core.pager` or another key in the repository's config that names a command, and every other git command.

## License

tenter is licensed under the Apache License 2.0 (`Apache-2.0`); [LICENSE](LICENSE) holds its full text.

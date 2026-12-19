# Nested starts

A `tenter run` inside another start stacks under it.
tenter takes a start as nested when both hold:

- the confinement probe that [`tenter approve`](config-directory.md#approving-a-config-directory) runs
  finds a tenter restriction;
- `/proc/self/uid_map` holds anything but the initial user namespace's identity map, `0 0 4294967295`.
  Inside a start it reads `<uid> <uid> 1`.

tenter decides this before the approval check, and a nested start:

- makes no namespace and no mount, and starts the program in a process group of its own,
  as a start without the `namespaces` layer does;
- applies its own grants as a Landlock domain, and its seccomp filter, on top of the outer start's,
  so the program gets an access only where both starts allow it;
  without the `landlock` layer it adds its seccomp filter alone,
  and the outer start, on the same kernel, has no Landlock domain either;
- counts the `namespaces` and `proc` layers as provided by the outer start:
  neither counts as dropped against its approval, neither appears in the `not enforced` line,
  and `required: true` passes on them;
- makes no private home and adds no rule for one,
  and prints the line a start without `namespaces` prints for a grants file that sets
  [`private.home`](grants-file.md#private-places).
  Its program reaches the home's paths only through its own grants;
  under an outer start that made the private home, those grants reach the outer start's;
- under `private.tmp`, makes a new directory with mode `0700` under `/tmp` as the outer start shows it,
  which under an outer start with `private.tmp` is the outer start's private `/tmp`.
  It adds one Landlock rule on the directory with the place's `access`,
  sets `TMPDIR` to it whatever `env` keeps or sets, and prints one line naming it, such as
  `tenter: this start mounts nothing of its own, so private.tmp is the directory /tmp/tenter-1234567890, which it made, names in TMPDIR and removes once its program has ended`.
  Once the program has ended it removes the directory and everything in it, and prints a line when it cannot.
  A nested tenter that is killed with SIGKILL leaves the directory in place.
  A directory it cannot make, as under an outer start that grants no `write` at `/tmp`, refuses the start with 125.
  The program reaches the rest of `/tmp` only through its own grants.
  Since a grant on a place's own path is refused, it cannot make a name at `/tmp`'s root, such as `/tmp/MSBuild<pid>`:
  a program that needs one runs in the outer start;
- resolves no [`read_only`](grants-file.md#read-only-paths) entry,
  and still refuses a config directory reached through a link in a directory a `write` or `socket` grant covers,
  and a grant over a protected file that exists;
- refuses a `write` or `socket` grant over or inside the [approval store](config-directory.md#the-approval-store),
  and every other grant that reaches the approval record, with 125, as every start does;
- refuses a `write` or `socket` grant over or inside a config directory approved as
  [standing](config-directory.md#standing-approvals) with 125, since it mounts no read-only path that would keep it;
- refuses a grant on one entry under `/dev/pts` with 125, as every start does,
  and keeps a grant that reaches `/dev/pts`, since its `/dev/pts` is the outer start's;
- opens and creates no events, daily state or lock file, binds no unix listener and reads no credential file;
- skips the refusal of a grant on another process's `/proc` entry, since its `/proc` is the outer start's,
  which holds an entry for every process of the outer start;
- refuses a [`git_check`](git-check.md) section with 125,
  since the outer start's seccomp filter refuses the `clone3` that starts a child in a cgroup of its own;
  a nested start inside a `git_check` start is killed with the outer start's cgroup;
- prints one line: `tenter: this start is nested in another tenter start: the outer start's namespaces, mounts and network hold, and this start adds its grants under Landlock and seccomp`;
  without the `landlock` layer its grants are not enforced, and the line ends `and this start adds its seccomp filter alone, since without landlock its grants are not enforced`.

## Network

A nested start serves no proxy.
Under `network.access: proxy` it reads the outer start's proxy port from its own `HTTPS_PROXY`,
which must be `http://127.0.0.1:<port>`;
a missing value, or any other shape, refuses the start with 125, naming the variable.
The program gets `HTTP_PROXY`, `HTTPS_PROXY` and their lowercase forms naming that port,
with `NO_PROXY` and `no_proxy` as [the proxy](network.md#the-proxy) sets them,
and under `local_tcp: deny` connects to no other TCP port.
Under `access: none` and `local_tcp: deny` it connects to no TCP port.
Both limits under `local_tcp: deny` are Landlock's:
without the `landlock` layer neither start has a TCP fence,
and only the outer start's network namespace, where it has one, still bounds what the program reaches.
Under `local_tcp: allow` the nested start adds no TCP rule of its own,
so the outer start's fence alone decides what the program binds and connects to;
the program shares the outer start's loopback, since a nested start makes no network namespace.

## What a nested start leaves to the outer one

- Its `read_only` entries, its config directory's read-only mount and its proxy's routes, budgets and events
  do not apply.
  Its read-only paths hold only where the outer start keeps them read-only,
  and the outer proxy's routes and budgets apply to the program instead.
- Its `--label` names no event, since it writes none, and it takes no label from the outer start:
  the outer proxy records the program's traffic under the outer start's own label.
- A grant that writes its events, daily state or token file is still refused where the file exists,
  though the nested start serves no proxy, since no read-only path lifts the refusal.
- A nested config whose `write` grant covers the approval store, such as one on `/` or the home directory, is refused.
- A changed config directory under a standing approval refuses with 125,
  since the nested start cannot write the approval store; start it once outside every start first.
- Under `local_tcp: allow` the program reaches every loopback port the outer start's fence allows.
- The program and its children live in the outer start's PID namespace.
  The nested tenter ends the program's process group as a start without `namespaces` does,
  so a process that left the group, or the whole program once the nested child is killed,
  runs until the outer start ends.
- [`tenter approve`](config-directory.md#approving-a-config-directory) refuses inside a start,
  so a nested start runs only a config directory approved outside every start.
- An approval the outer start does not let the nested start read, as one in an approval store other than the outer start's,
  counts as none: the nested start refuses with 125 as for a config directory that is not approved.

## What the two conditions do not prove

The two conditions prove no outer tenter start.
An unprivileged user namespace makes the `uid_map` condition true,
and a seccomp filter of the caller's own that kills the probe's `prctl` makes the probe find a restriction.
So does the seccomp filter of an outer start without `namespaces` inside a user namespace below the initial one,
such as a rootless container's.
Outside every start, tenter then counts `namespaces` and `proc` as provided,
leaves them out of the `not enforced` line, passes `required: true`,
and lets the program connect to whatever port `HTTPS_PROXY` names.
For a start taken as nested, `required: true` and the approval guarantee only the Landlock domain and seccomp filter
the nested start applies itself;
its namespaces, mounts, network and proxy are whatever the caller's environment provides, a foreign sandbox included.

A start whose probe finds a restriction while `uid_map` shows the initial user namespace is no nested start:
it runs as any other start, its missing layers refused or reported as usual.

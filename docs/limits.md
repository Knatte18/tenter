# Open routes and the caller's duties

What tenter leaves open, and what a caller has to close itself.

## What a missing layer lets through

[Layers and requirements](running.md#layers-and-requirements) says what each layer needs from the machine.

| Layer | A start without it lets through |
| --- | --- |
| `landlock` | The program reads every file you can and connects to any unix socket, so through a service there that runs commands, such as your session bus, it can rewrite the [approval store](config-directory.md#the-approval-store) and approve its own change. It writes into every fifo and device you can open, since a read-only mount stops neither. `network.local_tcp: deny` is not enforced: the program binds and connects TCP ports on its own loopback, while its network namespace still keeps it from the host's. Without `namespaces` too, it writes every file you can, the store included, every TCP connect and bind is open, and it can signal every process you run and connect to every abstract unix socket of the machine. |
| `namespaces` | The program can change the times, mode, group and extended attributes of every file you own outside its grants. No read-only path is mounted, the config directory included: a grant that writes it lets the program change it, and, while `landlock` keeps the approval store, the next start refuses until you approve the change, unless the program put a link to another approved config directory in its place. Processes that leave the program's group can outlive tenter, and a killed child leaves the whole program running, unless the start has a `git_check` section, where tenter kills the start's cgroup once the child exits. UDP to the host and the internet is open. Under `access: proxy` the program's TCP connects reach the proxy's port number on any address, and the proxy listens on the host's `127.0.0.1`, where every local process reaches it and its trusted routes; a second such start on one port is refused. |
| `proc` | `/proc` is the host's: the program lists every process of the machine and the descriptor numbers each holds, and a pid from `getpid` or `$$` names another process's entry. |
| `terminal` | The program can push input into your shell through TIOCSTI. |

## What the restriction leaves open

**File metadata.**
Landlock gates no change of a file's times, mode, owner, group or extended attributes.
Inside the `write` and `socket` grants on directories and regular files the program changes them freely,
across the whole tree of a `socket` grant too.
Outside those grants everything is mounted read-only and it can change none, except:

- A start without the `namespaces` layer makes no mount,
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
- A host process that renames another file over a `write` or `socket` grant's path, or removes that path,
  detaches the grant's mount inside the start.
  Descriptors the program already holds keep the replaced file,
  and the path then resolves on the read-only mount, where a write or create answers `EROFS`.

A rename or hard link between two sibling grants, such as a temp directory and the work directory, answers `EXDEV`;
`mv` falls back to a copy, and a caller that needs the rename grants a common parent instead.
The Go package's `Restrict` and its other entry points make no mount,
so a process they confine can change the metadata of any file its user owns.

**Running a file outside every `exec` grant.**
`exec` bounds `execve` alone.
A dynamic loader or an interpreter the program may execute runs any file the program may read,
so a binary under a `read` or `write` grant runs as an argument of `/lib64/ld-linux-x86-64.so.2`.

**A link planted under another config's grant.**
tenter refuses a grant whose path passes through a link lying in a directory that a `write` or `socket` grant
of the same config covers.
It reads no other config, so a link that a start of another config planted,
in a directory that only the other config's grant covers, is followed.
A link this config's own program planted under a `write` grant is followed too once that grant's path stops resolving,
as when a start with a `socket` grant, or a host process, removes a link on it.
Keep the paths a config names outside the trees that other configs write.

**The machine's `/proc` without the `proc` layer.**
A start without the `proc` layer leaves `/proc` the host's, reachable through a grant.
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

- Host git in a [`git_check`](git-check.md) tree.
  Run it during a start only through [`tenter freeze`](git-check.md#freezing-starts-for-host-git),
  also where `GIT_DIR` points git elsewhere.
- An index the check renamed for a gitlink entry.
  Remove the place the entry leads to, or drop the entry from the renamed index,
  before you move the index back and run git there.
- Channels outside the network.
  Whatever the caller relays from the program, such as its output to a chat service, a less confined process,
  an issue tracker or a pull request body, leaves through the caller and not through tenter.
- Writing inside and running outside.
  A file the program writes under a granted path, such as `.git/config`, `.git/hooks`, `.envrc`,
  an editor's tasks or a Makefile, runs unconfined once a process on the host acts on it.
  List such files under [`read_only`](grants-file.md#read-only-paths), so they stay read-only inside the start;
  [Keeping git's hooks and config read-only](#keeping-gits-hooks-and-config-read-only) names git's.
- What a read-only path leaves open:
  - a hard link made before the start, or a host bind mount,
    that shows a read-only file under another path a grant covers;
  - what the program planted before this start, such as a hook an earlier start without the entry wrote;
  - content the program writes into a read-only fifo or device, and a connect to a read-only socket;
  - a path `missing: skip` skipped, an entry `type: file` skipped, and a name a pattern did not match at the start;
  - the window [`missing: forbid`](grants-file.md#forbidding-a-missing-path) leaves:
    a host process that reads a forbidden path between its appearance and the start's end follows it;
  - a key in the repository's own config that names a path, such as `include.path`, `includeIf.*.path`
    or `core.hooksPath`, which points git at that path:
    the program can write it where it lies in a directory a `write` grant covers outside the templates' git entries.
    A tree under [`git_check`](git-check.md) has such a path renamed aside as the watch finds it during the start,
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
  A login that processes outside every start renew, such as Claude Code's, is no read-only path to keep:
  name it as a route's `credential.file` with `field`, outside every grant, and give the program a stand-in,
  as [a login renewed outside the start](network.md#a-login-renewed-outside-the-start) says.
  After such an end, check every path the line names:
  the program may have written the new entry before the start ended.
  Creating a forbidden path from the host during a start ends it too, and renames the host's work aside;
  so does a host `git worktree remove` or `git worktree prune` that removes a read-only `.git/worktrees`.
  Creating or changing a git place or a redirect path from the host
  under a [`git_check`](git-check.md#what-is-checked) tree during a start,
  outside [`tenter freeze`](git-check.md#freezing-starts-for-host-git),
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
- Watching the [events](network.md#events) file, since tenter sends no alert.
- No hard link or bind mount that shows the events file, the daily state or lock file,
  the unix socket's lock file, a credential file or a token file under another path inside a granted directory.
- Pinning every route that forwards the program's own `Authorization` with `authorization_tokens`.
- Setting each [budget](network.md#budgets) the caller wants bounded, since an unset budget bounds nothing.
- Who reaches the unix listener.
  Any process of the caller's uid that reaches the socket file reaches the trusted routes
  under the caller's credential, another start granted `connect` on it included.
  Grant `connect` on it only to the start it belongs to, and keep it in a directory no other user can enter.
- What a trusted upstream does with what it accepts.
  A feature of the upstream that sends data elsewhere,
  such as a server-side fetch or a write to a public repository,
  stays open unless the route's patterns and selectors keep it out.
  A credential the upstream takes in the query string is not fit for a route.
- Checking each client against its [route](network.md#trusted-routes).
  The routes are tested with a Go client: check Claude Code with an `http://` `ANTHROPIC_BASE_URL`,
  and gh over its `http_unix_socket`, before relying on them.

## Keeping git's hooks and config read-only

A start knows nothing of any program, git included, except in [`git_check`](git-check.md),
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
- In a repository with submodules:
  the `hooks` and `config` of each submodule's git directory `<git dir>/modules/<sub>`,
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
The git that [`tenter approve`](config-directory.md#approving-a-config-directory) runs does not take the variable,
so a planted `commondir` chooses the config that git reads and the commits it lists.
git clears `GIT_COMMON_DIR` for a submodule's git process,
so that does not cover a `commondir` the program creates in a submodule's git directory.
Where the program must not plant hooks in a submodule, list that submodule's whole git directory under `read_only`;
the program then cannot commit, fetch or check out in that submodule either.
Resolve `<common dir>` with `git rev-parse --git-common-dir` on the host,
and a submodule's git directory with `git rev-parse --git-path modules/<sub>` in the worktree that holds it.

## Commits in a linked worktree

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
  which a [`git_check`](git-check.md) tree over the worktree renames aside,
  within the bounds [the templates' git entries](#the-templates-git-entries) name.

## The templates' git entries

The [templates](config-directory.md#templates) list these entries under `read_only`, each with `missing: forbid`:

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
With `git-file`, they cover the shapes the work directory's `.git` takes:
a directory, a linked worktree's file, or none.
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
The templates also name `${workdir}` under [`git_check`](git-check.md#the-git_check-section),
which covers the rest of the work directory, during the start and once it has ended:
a `.git`, `.git` file or bare repository layout the program writes or changes in a subdirectory,
a gitlink's `.git` included, is renamed aside and the start exits 125.
So is a nested repository that a gitlink the program adds to an index leads to, or that index.
So is a `config`, `config.worktree`, `commondir` or hook the program writes or changes in a git directory
such a place names, and a file or hook directory a key of that git directory's config names.

The entries and the check leave open, to git run outside tenter in a work directory a start has written:

- the [bounds](git-check.md#bounds) of the watch and the check: the time between a change and its rename
  during the start, in which host git run without `tenter freeze` follows what is there;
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

While a start is live, run host git in its work directory through
[`tenter freeze`](git-check.md#freezing-starts-for-host-git).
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

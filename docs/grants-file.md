# The grants file

A grants file states everything a start gives the program.
It lives in a [config directory](config-directory.md#the-config-directory).

## Format

A grants file is YAML with three required top-level keys:

- `grants` maps each grant's name to the grant.
- `env` is the [environment](#environment) the program keeps and is given.
- `network` is [the network section](network.md#the-network-section).

Five more are optional: [`read_only`](#read-only-paths), [`git_check`](git-check.md#the-git_check-section),
[`placeholders`](#placeholders), [`private`](#private-places) and `required`.
`required: true` refuses the start when the machine lacks any [layer](running.md#layers-and-requirements),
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

The grants list everything the program reaches, the program itself and the libraries it loads included:
a program outside every `exec` grant does not start.

- `kind` is `path`, the one kind a grant has.
- `path` is absolute, or opens with `~` for the home directory or with a [placeholder](#placeholders), `${<name>}`.
  A `*` in its last element matches files and directories, such as `~/.ssh/*.pub`.
  A path that does not exist on the machine gets no rule.
  A grant covers its path with every symbolic link resolved.
  tenter refuses the start with 125, naming the grant and the link,
  when a link on the way to the path, or to a name a `*` matches, lies in a directory a `write` or `socket` grant
  covers:
  a program under that grant could remove or replace the link, and the next start would follow the path elsewhere.
- `access` lists some of:
  - `read`: read files and list directories;
  - `write`: every filesystem right but executing and connecting;
  - `exec`: read and execute;
  - `ioctl`: ioctl on devices;
  - `connect`: connect to unix sockets.
    Connecting to a pathname unix socket that a process outside the start made
    needs this right on the socket's path or a directory above it;
    a socket a process of the start made accepts its connect without it.
    A socket under a [read-only path](#read-only-paths) still accepts a connect, and the program cannot remove,
    rename or replace it there, so `connect` on a directory also listed under `read_only`
    serves sockets that other processes keep in place;
  - `socket`: create unix sockets and remove files in a directory, and nothing else there:
    no regular file, directory, symlink, fifo or device is created, and no file is read or written.
    Add `connect` to also connect to the sockets.
    On a single file `socket` grants nothing.
- `except` is optional, and lists names directly under the grant's directory that the grant leaves out,
  such as `except: [credentials]`.
  See [leaving out children](#leaving-out-children).

### Leaving out children

Landlock grants a directory's rights on everything beneath it,
so tenter builds a grant with `except` from the directory's children as they stand when the start begins:

- Each child gets a rule with the grant's `access`,
  but the excepted names and every other child that is the same file as one, such as a hard link to it.
  Those alone are left out: a hard link to an excepted file deeper inside a granted child still reaches its content,
  and a hard link to a file inside an excepted directory, a direct child of the grant included, reaches that file.
- The directory itself gets only the right to list it, where `access` holds `read`, `exec` or `write`.
  Listing reaches every directory beneath too,
  so the program can list the names inside an excepted directory.
  It reads none of the files there by their paths in it, but one with a hard link directly under the grant,
  since that link's rule follows the file.
- A child created during the start gets no rule, so the program cannot reach it in that start.
- A child removed, or replaced by another entry, while the start is being prepared gets no rule,
  and no writable mount.
- A rule follows the entry it was made on, not its name,
  so an excepted entry that a process outside the start moves beneath a granted child,
  during the start or while it is prepared, is reachable there.
- The directory itself takes no new file, socket or directory, and none of its children can be removed or renamed,
  whatever `access` holds.
- Under `write`, each child is a grant of its own.
  In a start with the `namespaces` layer that is not nested, a rename or hard link between two children answers `EXDEV`,
  as between any [two sibling grants](limits.md#what-the-restriction-leaves-open).
- A child that is a link gets no rule, and neither does an excepted name that is one:
  as under a grant on the whole directory, the program reaches a link's target only where a rule covers the target.
- With a `*` in the path, each directory the pattern matches is treated so.
- A link on the way to the directory refuses the start as for any grant.

An excepted name is one plain name: it holds no `/` and is not `.` or `..`; the grants file refuses any other.
`except` on an existing path that is no directory, or on a directory tenter cannot list, refuses the start with 125;
a path that does not exist gets no rule, as for any grant.

## Placeholders

`placeholders` declares names that a `path` may open with in a grant, a `read_only` entry or a `git_check` entry,
as may a trusted route's [`credential.file`](network.md#a-login-renewed-outside-the-start)
and the `file` of its [`authorization_tokens`](network.md#the-programs-own-authorization) entries.
One grants file then serves every checkout or file a start names:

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
  A `${` anywhere else in the file (a key name, another key's value or inside a path) refuses the load,
  as does a name the file does not declare.

A start takes a placeholder's value from `--set <name>=<value>`, else from `default: start-root`;
with neither it refuses, naming the placeholder.
A value is cleaned of `.` and `..` elements first.
It must be absolute, hold no `${`, no line break and none of `*`, `?`, `[` and `\`, and not be `/`.
A checkout whose path holds one of those four characters is refused as a value, even where no grant holds a `*`.
It must resolve, through every link, to an existing entry of the declared kind and not to `/`.
The kind is checked when the value is filled;
an entry replaced before the grants resolve is granted as it then stands.
The [protected-file check](#refusals) runs after the values are filled.

A token file that opens with a placeholder follows the value the start gives,
such as `${account_dir}/.credentials.json` for a caller that runs each start under a login directory of its own.
The route then trusts the token of whatever file the caller's `--set` names, as the caller names every grant's path.
The file must exist at the start.
As for any token file, a `write` grant covering it, or a `socket` grant on a directory above it,
refuses the start unless a read-only path covers it.
A `credential.file` that opens with a placeholder follows the value the same way,
and no grant may reach that file at all.

## Read-only paths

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
- `missing` is `refuse` (the default), `skip` or `forbid`.
  - `refuse`: a path that does not exist, or a pattern that matches nothing, refuses the start with 125.
  - `skip`: tenter prints one line opening `tenter:` that names the entry and the path, and starts without it;
    the path then stays as writable as the grants make it.
  - `forbid`: a path that exists is mounted read-only as under `refuse`,
    and one that does not is [kept from appearing](#forbidding-a-missing-path).
    `forbid` on a path holding a `*` refuses the grants file with 125.
- `type` is optional, and its one value is `file`: the entry then covers its path only where it is a regular file.
  An existing path of another type skips the entry, with no line; a missing path follows `missing`.
  A skipped entry protects nothing.
  tenter reads the type following no link, so a link put on the way after the path resolved refuses the start with 125.
  With the `namespaces` layer, a start that is not nested reads each skipped path again once its mounts are made,
  and exits 125 before the program starts when the path is a regular file by then, or a link is on the way to it.
  A change after that read leaves the path writable.

An entry grants nothing: the program reaches the path only through a grant that covers it.
tenter mounts each path read-only, with every mount beneath it, in the program's mount namespace.
A start without the `namespaces` [layer](running.md#layers-and-requirements) resolves and mounts none,
so there `missing: refuse` refuses nothing, `skip` prints no line and no link is refused.

- A read-only path wins over every grant beneath it:
  under a read-only `.git`, a `write` grant on `.git/objects` writes nothing.
- Writing, truncating, creating, removing and renaming inside the path fail with `EROFS`.
- An entry keeps a fifo, a socket or a device node in place and unchanged,
  but stops neither content written into a fifo or a device nor a connect to a socket.
- Every path outside the `write` and `socket` grants is read-only at the mount level already;
  an entry adds the refusal under such a grant.
- A pattern covers the names it matched at the start;
  a name the program creates later under the same pattern is writable.

The mount sits on the path with its links resolved.
tenter refuses the start with 125, naming the entry and the link,
when a link on the way to the path lies in a directory a `write` or `socket` grant covers:
the program could replace that link and leave the mount behind on its old target.
A directory a grant covers is the grant's path, with its links resolved, or a directory beneath it.

Each directory above a read-only path that lies in a directory a `write` grant covers is pinned:

- It cannot be removed or renamed from inside the start, and nothing can be renamed over it,
  so the program cannot move `.git` aside and make a new `.git` with hooks of its own.
- Its contents stay as writable as the grants make them.
- The program can no longer remove a pinned directory such as `<common dir>/worktrees/<name>`,
  which `git worktree prune` would remove.
- A rename or hard link across a pin's or a read-only path's boundary fails with `EXDEV`.

tenter checks each path at the start, and each forbidden element again once the start has ended.
A host process that replaces, removes or renames a read-only path or pin during a start [ends it](#watches).
[Keeping git's hooks and config read-only](limits.md#keeping-gits-hooks-and-config-read-only)
names the paths to list for git,
and [the caller's duties](limits.md#the-callers-duties) what a read-only path leaves open.

### Forbidding a missing path

No mount keeps a name from appearing in a writable directory, so `missing: forbid` watches for it instead.
For a path that does not exist at the start, tenter resolves every link on the way,
and takes its element: the first name on the way that does not exist.
A link on the way that lies in a directory a `write` or `socket` grant covers refuses the start with 125,
as for an existing path.

- The element's nearest existing ancestor is pinned, whatever its parent, so a watched directory stays in place,
  and so is each directory above it that lies in a directory a `write` grant covers.
  The ancestor may be a file, such as a linked worktree's `.git` above `.git/commondir`;
  where `.git` is missing, the ancestor of `${workdir}/.git` is `${workdir}` itself.
  An ancestor that is itself a read-only path keeps its read-only mount over the pin.
- Where a `write` or `socket` grant covers the ancestor, a directory,
  tenter watches it from outside the program's namespaces, from before the program starts.
  The element appearing by a create, mkdir, mknod, link, symlink or rename ends the start with 125 at once,
  with a `tenter:` line naming the element and every entry that forbids it.
  A watch that loses events ends the start with 125 too,
  its line listing every read-only path, pin and watched forbidden path.
  An ancestor outside those grants is read-only at the mount level already, so tenter watches nothing there.
- Once the start has ended and no confined process remains, however it ended
  (a refusal after the read-only paths resolved, a refused watch, a failed child start or proxy included),
  tenter checks each element again.
  It renames one that exists, once however many entries share it,
  to `<element>.tenter-forbidden-<random hex>` in the same directory, never over an existing name,
  prints a `tenter:` line naming the entries and both names, and exits 125.
  It follows no link to the element's directory, so a link now in the place of a directory above it renames nothing.
  For such a link, a rename that fails or an element tenter cannot tell the existence of,
  the line names the element and says to run no git where it leads, and tenter exits 125.

Entries that share an element share one watch.
A start without the `namespaces` layer pins and watches nothing for `forbid` and runs no end check,
as nothing there shows that no confined process remains.

`forbid` leaves open:

- the moment between the element's create and the start's end, and the time tenter stays stopped with the program:
  a host process that reads the element then follows it;
- a host process that creates the element during a start, such as host `git worktree add` creating `.git/worktrees`:
  it ends the start the same way and has its work renamed aside;
- a killed tenter, which runs no end check:
  the element keeps its name, and a later start mounts it read-only as an existing path, with no line;
- what the rename keeps: a git directory renamed aside stays one, and git run inside it follows its config.

## Private places

`private` gives the program a private `/tmp`, a private home, or both:

```yaml
private:
  tmp: {access: [read, write, exec, connect]}
  home: {access: [read, write, exec]}
```

- `tmp` turns on the private `/tmp`, and `home` the private home at the home directory `~` expands to,
  each at its path with every link resolved.
- `access` lists at least one of the access names a grant takes.
- `size` is optional, and is the most the place's tmpfs holds:
  a whole number of bytes above zero, optionally followed by `KiB`, `MiB`, `GiB` or `TiB`, such as `8GiB`,
  and at most `16777215TiB`.
- A file without `private`, or without one of its keys, leaves that place's paths to the grants.

In a start with the `namespaces` layer each place is a new tmpfs, `nosuid` and `nodev`,
with mode `1777` at `/tmp` and `0700` at the home.
It is empty at the start, and no host process shares it.
It is gone once the start's processes have ended and no descriptor of a file in it is left open;
a descriptor the program passes out over a granted socket keeps that file alive.
Nothing is kept between starts: a cache that must persist is a grant beneath the place, which the start binds from the host.
A place with a `size` holds at most that much, rounded up to whole pages, and a write past it fails with `ENOSPC`.
A place without one holds up to the kernel's default of half the machine's RAM,
and the two places together can hold all of it.
Each size bounds one start: many starts running at once can still pass the machine's RAM together,
and tenter sets no other memory bound.
A [nested start](#where-no-place-is-made) mounts no place;
its temporary directory lies under `/tmp` as the outer start shows it,
so an outer private `/tmp` with a `size` bounds it.
tenter sets no variable for the places: the program's `HOME` and `TMPDIR` are what [`env`](#environment) keeps or sets,
but for the `TMPDIR` of a [nested start](#where-no-place-is-made).

What the policy names beneath a place is bound into it from the host at its own path, one bind each, outer paths first:

- each grant whose path, with its links resolved, lies beneath the place;
- each [read-only path](#read-only-paths) that lies beneath the place and beneath no such grant;
- the config directory and the approval store where they lie beneath the place, both read-only.

A grant whose path does not exist gets no bind, as it gets no rule.
A path beneath both places is bound into the inner one alone.
Nothing else of the host's `/tmp` or home is reachable in the start:
the user's tmux sockets under `/tmp/tmux-<uid>`, and other users' files there, are absent.

- A bind is the host tree as the start's other mounts left it, with every mount beneath it:
  a path no `write` or `socket` grant covers stays read-only, and the read-only paths and pins beneath it come along.
- A bind takes `noexec` on each of its mounts where no grant at or above its path gives `exec`:
  neither a grant above the place, such as `/` with `exec`,
  nor an outer grant beneath it, such as `~/.claude/plugins` with `exec` around an inner `[read]` grant.
  A grant that gives `exec` beneath a bind under `noexec` is bound on top of it, without `noexec`.
- tenter makes the directories and empty files the binds sit on in the tmpfs, and pins each directory it makes,
  so the program cannot rename or remove a directory on the way to a bind.
- Each symbolic link beneath a place and beneath no bind that a grant's path, a read-only path's path
  or the program's path passes through is made in the tmpfs with the host link's target.
  Any other link beneath a place and beneath no bind is absent.
- A file grant beneath a place is bound by its file, so a host rename over that file during the start
  leaves the program reading the file as it was at the start, where without the place it is refused on the new file.
- With both places set and one beneath the other, as a home under `/tmp`, the outer place is mounted first with its binds.
  The inner place's tmpfs then sits on a directory tenter makes in it,
  or on the host directory inside a bind of the outer place that holds the inner place's path.
- A [`missing: forbid`](#forbidding-a-missing-path) entry whose element lies in a place,
  with its nearest existing ancestor there too, and neither beneath a bind, gets no pin, no watch, no rename aside and no line:
  a name made there in the start lies in the tmpfs and never reaches the host.

### What a place's access reaches

Under the `landlock` layer each place adds one rule on its tmpfs with its `access`.
Landlock applies a rule to everything beneath its path, across mount points, so the place's access reaches every bind in it:
an entry beneath a place takes what its own grants give together with what the place gives.
The mounts hold write and exec to the grants:
a bind that no grant at or above its path makes writable refuses every write with `EROFS`,
and a bind under `noexec` refuses every exec.
So `read`, `connect` and `ioctl` widen beneath a place,
and so does `write` in a bind that a `socket` grant at or above its path makes writable.
No widening reaches a host path the policy does not name.
Keep each place's access as small as its tools need:
`connect` on the private `/tmp` reaches every socket of every grant beneath `/tmp`.

### Where no place is made

A start without the `namespaces` layer mounts nothing and adds no place rule,
so each place's paths reach only what the grants reach.
It prints one line, such as
`tenter: the private places private.home, private.tmp are not made, since this start mounts nothing of its own: each place's paths reach only what the grants reach`.
Under `required: true` a missing `namespaces` layer refuses the start instead.

A [nested](nested-starts.md#nested-starts) start mounts nothing either, and treats the private home the same way.
For `private.tmp` it makes a new directory with mode `0700` under `/tmp` as the outer start shows it,
adds one rule on it with the place's `access` and sets `TMPDIR` to it, whatever `env` keeps or sets.
It removes the directory and everything in it once its program has ended.
Its line names the directory in place of leaving `private.tmp` unmade.
A nested tenter that is killed with SIGKILL leaves the directory in place.

A start with the `namespaces` layer and without `landlock` mounts the places and binds and adds no rule:
its program reaches each place within the mount flags alone, as it reaches the rest of the filesystem.

## Environment

The program's environment holds:

- each name under `env.keep` that tenter's own environment sets, with its value;
- the `env.set` variables;
- the [proxy's variables](network.md#the-proxy).

It holds nothing else, and the program cannot read the caller's environment through `/proc`.

In `env.keep`, a name is exact, or ends in `*` to keep every name with the prefix before the `*`, such as `LYM_*`.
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
A value opening with `~/` or `file://~/` has that `~` expanded with the home directory;
a `~` anywhere else, and any other value, is literal.
In a `file://~/` value the home directory is written escaped as a URL path,
with `,` and `|` escaped too, so neither splits a list.
The rest of a `file://~/` value is kept as written, so it may run on past the path,
as in `GOPROXY: file://~/go/pkg/mod/cache/download,https://proxy.golang.org`.
A name under both `keep` and `set` refuses the load;
a name under `set` that a kept prefix matches takes its `set` value.

## Refusals

Every refusal here exits 125; see [exit statuses](running.md#exit-statuses).

### The file

tenter refuses a file:

- that holds no grant, an unknown key at any level, more than one YAML document,
  or a grant it cannot check, naming the grant;
- with an `except` name that is empty, holds `/`, or is `.` or `..`, naming the grant;
- without its `env` or `network` section, naming the section,
  or without `network.access` or `network.local_tcp`, naming the key;
- with a value of `access` or `local_tcp` it does not take.

Environment:

- a name under `env.keep` or `env.set` that is empty or holds `=`, or a name under both;
- an `env.keep` name holding `*` other than at its end, or a bare `*`.

Placeholders:

- a name that does not match `[a-z][a-z0-9_]*`;
- a `kind` that is missing or neither `dir` nor `file`, or a `default` other than `start-root`;
- a `${` anywhere but at the opening of a grant's, `read_only` entry's or `git_check` entry's `path`,
  a trusted route's `credential.file` or an `authorization_tokens` entry's `file`;
- one there with no `}` or with an invalid name;
- a `${<name>}` followed by anything but `/` and more path, or by a path holding a `.` or `..` element;
- a placeholder the file does not declare.

Network and proxy:

- `proxy` under `access: none`, `access: proxy` without `proxy`, or a `proxy` section without `port` or `events`;
- a port outside 1 to 65535, or an `events` path neither absolute nor opening with `~`;
- an `untrusted.mode` that is missing or other than `log` or `enforce`, or a negative budget;
- an `untrusted.hosts` entry that is neither a host name, `*.` and a host name, nor an IP address without a zone;
- an `untrusted.hosts` key with no value, such as `hosts: ~`;
- `daily_bytes` without `daily`, or `daily` without `daily_bytes`;
- a `daily` section without `key` or with a `state` path neither absolute nor opening with `~`;
- a `unix_socket` path neither absolute nor opening with `~`;
- two trusted routes naming one `upstream`, case-folded, in a file that sets `unix_socket`.

Trusted routes:

- a route name that is empty, opens with another character than a letter or digit,
  or holds one other than letters, digits, `.`, `_` and `-`;
- a route without `upstream` or `allow`;
- a route without `credential.header` or `credential.file`,
  unless it sets `authorization_tokens` and no credential;
- an `upstream` that is no host name, or a header name that is no HTTP token;
- a `credential.file` neither absolute nor opening with `~` or a declared placeholder;
- a `credential.field` holding an empty member name,
  and a `credential.scheme` without `credential.field` or that is no HTTP token;
- an `allow` pattern that is not a method of `A` to `Z`, one space and a path opening with `/`
  and holding no space, `?` or `#`;
- a malformed selector;
- `authorization_tokens` on a route without `Authorization` under `headers`
  or with `Authorization` as `credential.header`;
- an `authorization_tokens` entry without `file`,
  or with a `file` neither absolute nor opening with `~` or a declared placeholder;
- a `field` holding an empty member name.

`read_only` and `git_check`:

- a `read_only` entry with an empty name, one that is no mapping, a key other than `path`, `missing` and `type`,
  no `path`, a `path` a grant's `path` may not hold, a `missing` other than `refuse`, `skip` or `forbid`,
  `forbid` on a path holding `*`, or a `type` other than `file`, naming the entry;
- a `git_check` entry with an empty name, one that is no mapping, a key other than `path`, no `path`,
  a `path` a grant's `path` may not hold, or a `path` holding `*`.

A `read_only` or `git_check` entry written as a YAML alias, such as `again: *hooks`, and a key in one written so,
are checked and loaded as what their anchors mark.

`private`:

- a place with an empty or missing `access`, or an access name a grant does not take;
- a `size` that does not parse, is zero, or is above `16777215TiB`.

### Private places

tenter refuses a start whose grants file sets a [private place](#private-places), in every layout:

- under `private.home`, a home that resolves to `/` or to no directory;
- with both places set, a home that resolves to `/tmp`'s resolved path;
- a grant whose path, its placeholders filled and its links resolved, is a place's own path:
  `~` itself or `/tmp` itself;
- a grant with `except` at or beneath a place;
- a grant with `except` on a place's parent that does not list the place under `except`,
  since the place's tmpfs would cover that child's rule.

A grant above a place, such as `/`, keeps its rule and reaches into the place only what the place holds.
A grant with `except` higher up, such as `/` with a place at `/home/<user>`, lists `/home`,
on which nothing is mounted, and keeps its rule there.

In a start with the `namespaces` layer, a working directory in a place beneath no bind refuses the start too.

### Protected files

tenter refuses a start where a grant covers the events file, the daily state file
or a route's token file with `write` or `socket`:

- for `write`, the grant's path, with every link resolved, is the file or a directory above it;
- for `socket`, it is a directory above it.

The program could otherwise erase its record or its spending, or plant a token;
`socket` lets it remove the file.
A grant that only reads such a file is allowed.
The grants file is not among these files: the [config directory](config-directory.md#the-config-directory)
is read-only inside a start, and a change to it refuses the next start until it is approved,
unless the directory is approved as [standing](config-directory.md#standing-approvals).

A [read-only path](#read-only-paths) over the events file or a token file lifts the `write` and `socket` refusal,
since the program writes and removes nothing under it.
The refusal stays:

- when a link on the file's path lies in a directory a `write` or `socket` grant covers;
- when `missing: skip` or `type: file` skipped the path;
- in a start that mounts nothing: one without the `namespaces` layer or a [nested](nested-starts.md) one;
- for the daily state file, which tenter replaces at every budget update, so a read-only path would end the start.

A read-only path over the events file never stops tenter from appending to it.

After a start that a host replace ended, check the token files before the next start:
a host process that replaced one by rename let the program write the new file before the start ended,
and the proxy reads a token file at each request.
Take nothing in the events file at its path as that start's record:
a replaced events file holds what the program wrote and none of the start's events.

tenter also refuses a grant that covers the daily lock file `<state>.lock`, the unix socket's lock file
`<unix_socket>.lock` or a trusted route's credential file with any access.
A process that opens a lock file can hold its `flock` forever, whatever mode it opened it with,
and stall every start under the key or on the socket's path;
a process that reads a credential file holds the credential.
A read-only path over such a file lifts none of this.
A grant that leaves the file out with [`except`](#leaving-out-children) does not cover it,
since listing its directory opens no file.

### Watches

tenter refuses a start whose watch on the read-only paths, pins and forbidden paths the kernel refuses.
The line names the path when the refused watch is a directory's,
and `fs.inotify.max_user_watches` and `fs.inotify.max_user_instances` at an inotify limit.
tenter follows no link to a directory it watches, so a link now leading to one refuses the start too.

A start also exits 125 before the program starts when, after the paths were resolved and before the watch was armed,
a forbidden path appeared, which tenter renames aside, or a link took the place of a read-only path or pin.
With the `namespaces` layer, a start that is not nested also exits 125 when, once its mounts are made,
a watched directory is another one than the watch holds,
as when it was made again or swapped while the start was being prepared, even if it is put back later,
or when a path [`type: file`](#read-only-paths) skipped is a regular file.

A running start also ends with 125:

- when a host process replaces, removes or renames a read-only path or pin, or the watch loses events,
  with one line naming the path, or every read-only path, pin and watched forbidden path;
- when a forbidden path appears;
- after renaming one aside, or failing to check or rename one,
  as [forbidding a missing path](#forbidding-a-missing-path) says.

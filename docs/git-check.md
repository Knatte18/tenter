# The git check and tenter freeze

A [grants file](grants-file.md)'s `git_check` section has tenter record a tree's git places before the program starts,
watch them during the start and check them again after it.
[`tenter freeze`](#freezing-starts-for-host-git) runs host git safely beside such a start.

## The git_check section

```yaml
git_check:
  workdir:
    path: "${workdir}"
```

Each entry maps a name to a tree through its one key, `path`,
which takes the forms a grant's `path` takes except a `*`: absolute, or opening with `~` or a placeholder.
A missing path, a non-directory, or a path through a link that lies in a directory a `write` grant covers
refuses the start with 125, naming the entry.
A grants file without the section checks nothing.
The section adds to the [`read_only` git entries](limits.md#keeping-gits-hooks-and-config-read-only)
and does not replace them: they keep the work directory's own git paths from being written during the start.

## Requirements of a git_check start

Each of these refuses the start with 125 before the program runs, in one line.

- **The `landlock` layer.**
  Without it the program could leave the start's cgroup and stop or kill the watcher.
  A config approved with `git_check` on a machine without `landlock`,
  which started with the `not enforced` line, now refuses.
- **A writable cgroup.**
  tenter creates `tenter-<id>` below its own cgroup, the cgroup v2 one `/proc/self/cgroup` names.
  A systemd unit or scope that runs such a start needs `Delegate=yes`, a seccomp profile must allow `clone3`,
  and a cgroup v2 mount must show the cgroup.
  Run the start where tenter's own cgroup is writable, or drop `git_check`.
- **No nesting.** A [nested start](nested-starts.md) with `git_check` is refused.
- **A registration directory,** `$XDG_RUNTIME_DIR/tenter` (`/run/user/<uid>/tenter` without it),
  of mode 0700 and owned by the user, whose parent must exist.
  A grant with any access at, above or below it refuses the start.

In such a start `io_uring_setup` also fails with `ENOSYS`.

How the start's cgroup ends the program, and an unsettled start, are in
[Process lifetime and signals](running.md#process-lifetime-and-signals).

## What is checked

tenter walks each tree, following no symbolic link and not descending into a `.git`, and records:

- git places: each `.git` entry, and each directory git would take for a bare repository;
- the git directories and common directories those places name;
- redirect paths: each git directory's `config`, `config.worktree`, `commondir`, `hooks` and each entry in it,
  and what its config names through `include.path`, `includeIf.<condition>.path` (any condition) and `core.hooksPath`;
- the gitlinks in the `index` of each git directory that is a `.git` entry's own.

A place or redirect path is recorded only where the start can write it:
under a `write` grant and under no read-only path.
Files up to 16 MiB are compared by content, larger ones by metadata.
A config key that names a command, such as `core.fsmonitor`, `core.sshCommand`, `diff.external`
or `filter.<driver>.clean`, is not followed.
tenter reads every file itself and runs no git in a tree the program wrote.

**The snapshot refuses the start** with 125, naming what to fix, for any of these:

- **Config.** A file tenter cannot parse or larger than 16 MiB, an include chain that loops or is over 10 deep,
  one git directory's includes naming over 10,000 files or holding over 64 MiB, repeats counted,
  or a `~<user>/` path naming an unknown user.
  A bad file anywhere in the tree, a vendored repository's included,
  refuses every start of the grants file until you fix or remove it.
- **Index.** A split or sparse index, a version other than 2, 3 or 4, one over 256 MiB or one that cannot be parsed.
  Run `git update-index --no-split-index` for a split index,
  and `git sparse-checkout reapply --no-sparse-index`, which keeps the sparse patterns, for a sparse one.
  A host git with `core.splitIndex` or `index.sparse=true` also ends a running start when it writes an index there,
  so turn both off for the repositories under a `git_check` tree.
- **Unreadable places.** A directory below a tree's root that tenter cannot list or `lstat` into,
  where the start can write it or a `write` grant lies at or below it;
  an unreadable git directory, `hooks` or `core.hooksPath` directory, wherever it lies; an unreadable tree root.
  Make it readable or name a narrower `git_check` path.
- **Links leading out.** A symbolic link, dangling ones included, leading outside every tree, under a `.git`
  or into a directory renamed aside, where the start can write the target or a `write` grant lies at or below it.
  Remove the link or name a narrower path.

What the snapshot finds is taken as given, a nested repository's state included.
The check closes the route where the program makes host git enter a nested repository,
not the one where the caller's own `git add -A` does.

**The check after the start** runs however the start ended,
after the [`missing: forbid`](grants-file.md#forbidding-a-missing-path) check.
It renames what the program could have planted:

- a new or changed git place, by its `.git` or a bare layout's `HEAD`
  (a renamed `.git` directory has its inner `HEAD` renamed too);
- a redirect path that appeared or changed, not one that vanished;
- every place below a recorded directory that another directory replaced;
- a new or retargeted link on the way to a recorded path or leading where the snapshot refuses one,
  and a directory tenter cannot read;
- a place a new gitlink points at, or the index where the place cannot be renamed;
- an index or hook directory tenter can no longer read, a split or sparse index included.

Each goes to `<name>.tenter-forbidden-<random hex>` in the same directory, never over an existing name,
with a `tenter:` line naming the entry, the path and its new name, and tenter exits 125.
A path tenter cannot read or rename draws a line saying to run no git where it leads, and also exits 125.
Every change to a recorded path the start can write counts as the program's,
a host process's or another start's included.

**When the index was renamed for a gitlink,** the line gives its new name and each gitlink's path and place.
Before you run git there, remove the places or drop the gitlinks from the renamed index,
such as with `GIT_INDEX_FILE=<new name> git update-index --force-remove <paths>`, and then move the index back.
git reads a missing index as empty, and a commit from it drops every path not added again.

## The watch

A watcher process outside the program's namespaces watches the trees and the recorded paths outside them with inotify.
It judges each change as the check does.
The program starts only once it is ready, and a watcher that fails to start refuses the start.

A finding ends the start with 125: the watcher kills the cgroup, waits up to 2 seconds for it to empty,
renames the finding as the check does and prints one line.
It restores the owner's permissions the rename needs, from the entry's path down, where the watcher's uid owns them.
A finding it cannot rename still ends the start.
A forbidden path of `missing: forbid` that appears ends the start the same way,
and is renamed once the program has ended.
The check still runs afterwards.
A nested repository the program makes on purpose, a `git clone` into the tree included, ends the start at once.

The watch also ends the start with 125, in one line, when:

- an inotify limit is met, during the snapshot or for a directory that appears later.
  The snapshot's line names the directory and `fs.inotify.max_user_watches` or `fs.inotify.max_user_instances`;
  raise the limit or name a narrower `git_check` path.
  If no inotify instance can be opened, the line names both settings and the process's limit on open files;
- the kernel reports a lost event;
- the watcher stops during the start, or does not end within 2 seconds of the program's end,
  not counting time under a [hold](#freezing-starts-for-host-git).
  The line says to look for `.tenter-forbidden-` names under the entries.

## Bounds

**Cost.** Each start walks every tree twice, build output and dependency directories included.
On an AMD Ryzen AI 7 445 under Linux 7.3, with the tree on tmpfs,
a snapshot and a check of 100,000 files in 10,000 directories holding 10 nested repositories
took about 0.19 s together without a watch, and about 0.23 s with the snapshot arming 10,041 watches
(the `Unarmed` and `Armed` runs of `BenchmarkSnapshotAndCheckOfAGeneratedTree` in `internal/gitcheck`).
Arming the watches took about 0.04 s, their difference.
On the same machine and tree, one `tenter freeze` of a live `git_check` start
took about 0.22 s from its hold request to its exit after the thaw (`BenchmarkFreezeOfAGeneratedTree` in `cli`).

**What stays open.**

- Directories reached through a symbolic link are not walked;
  the link refusal leaves this to places the program cannot write.
- Nothing inside a renamed-aside directory is checked, so a `.git` hidden there stays where git can follow it.
  Only a renamed `.git` directory's `HEAD` is still judged, and renamed if made again.
- A git directory or work tree reached only from outside the tree is not checked,
  nor a git directory reached only from a `modules/<sub>` or `worktrees/<name>` that no place in the tree names.
- A script in the tree that the repository's config names as a command is not checked:
  a read-only config can point host git at a script the program rewrites.
- An include under `%(prefix)/` is not followed, so a git installed under a `write` grant reads an include never checked.
- The global and system config are not read.
- A tenter that ends without reaching the check, such as a killed one, checks nothing,
  and the next start takes what is there as given.
- A process that an unsettled start leaves in its cgroup can write after the check.
- Host git run without `tenter freeze` in a tree a start writes follows a change that the watcher has not yet renamed,
  which stands up to 2 seconds longer while the kill waits.
  The program can time a plant to such a run it sees, such as by `.git/index.lock` appearing.
- A directory owned by another uid, or above the entry's path, is not restored.
  A `chmod` that keeps landing between restore and rename makes the rename fail,
  and the plant stands for host git after the start.
- A host process of the same uid can stop the watcher.
  tenter cannot notice, and a plant made then stands until the check.
- A watcher that dies loses the findings in its queue:
  what it renamed for them prints no line, and the check renames a hook among them a second time.
- While tenter is stopped, its exit, forbid's renames and the check wait until it is continued;
  the watcher's renames and kill do not.
- A host process of the user outside every start can hold a start frozen as long as it likes.
  So can a program of a start without `git_check` and without `namespaces` that reaches the registration socket:
  by path without `landlock`, and under it only through a `connect` grant over the socket.

## Freezing starts for host git

```sh
tenter freeze [-C <dir>] [--] <command> [<args>]
```

The verb runs the command in `<dir>` (`--directory`; default the working directory),
with every registered `git_check` start that can write what the command reads frozen and checked.
Run host git in a `git_check` tree during a start only through it.
It needs a writable cgroup of its own, below which it creates `freeze-<id>`,
and a seccomp profile that allows `clone3`.
Run it with the `XDG_RUNTIME_DIR` the start had.

**Matching.** A start matches when `<dir>`, its git or common directory, or a recorded redirect path
lies in one of its trees or under a `write` grant,
or when a tree or grant lies at or below a gitlink of `<dir>`'s index.
If that index cannot be read, every start with a tree or grant below the work tree matches.
Matching reads `<dir>` alone, not `GIT_DIR`, `GIT_WORK_TREE` or the command's `git -C` or `--git-dir`,
so name the tree git works in with the verb's `-C`.
With no match the command runs directly.

**Holds.** For each match the verb freezes the start's cgroup, looks for lock files and runs the full check.
A finding is renamed and ends the start, and the verb prints its line too;
if every finding was renamed, the command still runs.
Changes made during a hold count as the caller's:
at the last release tenter records the trees again and thaws the start.
Content the snapshot refuses, such as a split index, then ends the start without a rename,
so convert a split or sparse index first.
A hold covers the git check alone: a command that replaces a read-only path or creates a forbidden one,
such as `git config` or `git worktree add` under the templates, still ends the start.

**Lock files.** Any `*.lock` in the start's recorded git directories or in `<dir>`'s git and common directories,
`objects/` excepted, refuses the hold and thaws the start, since a process of the start may hold it.
The look checks that the file exists, not who holds it open.
With several verbs at once, a lock in a directory only one of them searches refuses that verb alone.

**Timeout.** Taking a hold is limited to 10 seconds; after that the start thaws and the verb refuses.
The check's walk can take longer on a disk or a larger tree.
It runs on after the thaw, and changes made meanwhile are judged afterwards;
more than the inotify queue holds are lost events, which end the start.
A new hold asked for then waits for the first of those changes to be judged, and drops the ones read after it.
A taken hold has no deadline, and a frozen start costs the program that time.

**The command** runs outside every start, with the verb's environment and standard streams.
When it exits, what is left in its cgroup is killed;
a process that survives that, such as one in uninterruptible sleep, ends the start with a line.
The verb exits with the command's status, 128 plus its signal,
127 for a command not found or 126 for one it cannot run.

**Refusals and recovery.** A refusal exits 125 without running the command, in one line after any findings.
A command that cannot be started in its cgroup is one.
For a matching start whose watcher answers no hold:

- if its registration file is gone, the start ended and was checked, and is passed over;
- if the file remains unlocked, tenter died before its check or the start ended unsettled.
  Check the trees, write `1` to the cgroup's `cgroup.kill`, wait for `cgroup.events` to show it unpopulated,
  and remove the registration file, its socket and the cgroup directory;
- if the file is still locked after 2 seconds, the line names it and the pids of tenter and its watcher.
  Continue a stopped one with `SIGCONT`, or run the command again once that start has ended.

**Limits.** Starts without `git_check` are not frozen, nor is one that registers while the command runs.
Host git run without the verb stays the [caller's duty](limits.md#the-callers-duties).
A watcher that dies during a hold leaves the start frozen; the verb then kills it.
No program of a `git_check` start or of a start with `namespaces` can hold a start;
[Bounds](#bounds) names who else can.

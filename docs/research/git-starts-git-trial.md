# Trial: letting git start a second git in the room for the command

A real `git merge`, `git stash` and `git rebase`, and the `--continue`, `--abort` and `--skip` of a conflict,
fail in [the room for the command](../design/git.md#the-git-door) because git starts a second git there,
such as `git stash create`, and the filter on system calls refuses every new process.
This trial asks whether the room can let git start that git, and nothing else,
without giving a hostile agent a way to run a program of its own.
It builds on [the door's design](../design/git.md#the-git-door), [the door trial](trial-git-door.md)
and [the writable-room trial](git-door-commands-trial.md); read those first.

```yaml
status:   open
outcome:  open; yes, but only as defence in depth. A room where Landlock lets only git's files and the loader run,
          kept on top of the settings the door turns off, lets git start git, so merge, stash, rebase and the ways
          out of a conflict all work, and no program of the agent's ran through any path git took. But the loader
          must be allowed for a dynamically linked git to run at all, and the loader runs any file handed to it, so
          "only git" is not a property the rule can prove on its own; it holds because git funnels a setting's command
          through /bin/sh when the command holds a shell metacharacter, which Landlock refuses, and controls the
          arguments of the programs it execs directly. A room that merely holds no program but git is weaker:
          a planted binary set as a hook or fsmonitor runs there if the
          guard ever fails to turn it off. The writable .git stays the real danger, as the writable-room trial found.
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 30 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1, Landlock present
tools:    bubblewrap 0.11.1, git 2.53.0, cc (gcc) for the Landlock helper below
method:   two rooms built by hand with bwrap on throwaway repositories, with a small helper that puts a Landlock
          rule on execute; 55 cases, each run at most twice, at a load of about 3 to 7 on 12 processors
```

## The answer

**Yes, git can be let to start git, and in this trial no program of the agent's ran — but only with Landlock, and only as one more lock on top of the ones the door already has.**

The door's filter on system calls refuses every new process, which is why `merge`, `stash` and `rebase` fail today.
Two rules were tried in its place, each letting git fork so that it can start its second git:

- **Landlock lets only git's files and the loader run.** The room keeps the whole of `/usr`, so the shell is present,
  but a Landlock rule allows `execve` only beneath `/usr/lib/git-core` (git and its helpers, which are symlinks to git)
  and on the dynamic loader. Everything else is refused.
- **The room holds no program but git.** It mounts only git's files, the loader and the libraries;
  there is no `/bin`, no `/usr/bin`, no shell.

Under both, `merge`, `stash` and `rebase`, and `cherry-pick` and `revert` with `--continue`, `--abort` and `--skip`,
all work (the matrix [below](#the-commands)), because git can now fork its second git.
Under Landlock, no program the agent planted ran through any path git takes.
Git runs a merge driver and an alias through `/bin/sh`, since their commands carry an argument or a leading `!`,
and Landlock refuses the shell.
A clean filter and `core.sshCommand` are bare paths, which git execs directly:
Landlock's file rule refuses the clean filter, since it does not allow the planted `prog.sh`,
and `core.sshCommand` is never reached, as the room has no network.
A planted binary set as a hook or `core.fsmonitor` is turned off by the guard, as the door does today.
The settings were driven only in the Landlock room;
in the bare room git would exec a bare-path clean filter or merge driver directly,
so a planted ELF set that way would run there, where the `#!` script `prog.sh` cannot.

Four things set the bound, and none is removed by either rule:

1. **The loader must be allowed, and the loader runs any file.**
   Landlock's execute right governs the ELF interpreter as well, so a dynamically linked git cannot run
   unless the loader is allowed to execute (1.1, and [the loader](#1-the-two-rules-and-what-may-still-start)).
   Once it is, `ld.so <any file>` runs that file, because the loader maps its argument rather than `execve`-ing it,
   and Landlock never sees the second file.
   So the rule cannot prove "only git runs"; it proves "only git, and whatever the loader is pointed at, runs".
   It holds in practice only because no path git takes hands the loader a file of the agent's choosing (4.7, 4.8).
2. **The bare room is weaker than Landlock.** With nothing restricting execute,
   a binary the agent planted as a hook runs if the guard fails to turn hooks off (4.3),
   where Landlock refuses it (4.2). Landlock is defence in depth; the bare room is not.
3. **The allowlist must be exactly git's files and the loader.**
   Widened to a library folder or to `/usr/bin`, the shell runs at once (1.3), and the lock is gone.
4. **The writable `.git` is still the real danger.** `git config` in the room persists to the real `.git/config` (4.4),
   so the agent can set a hook, a filter or `core.fsmonitor` that runs your own git later, outside any room.
   [The writable-room trial](git-door-commands-trial.md) found this, and letting git fork does not change it.

The guard's own turn-offs reach the second git: `-c core.hooksPath=/dev/null` and `-c core.fsmonitor=false`
travel to the forked git in `GIT_CONFIG_PARAMETERS`, and `GIT_EDITOR=:` travels in the environment (3.1, 3.4, 3.9).
So the mitigations the door has for `add` and `commit` hold for `merge`, `stash` and `rebase` too.

A started program leaves nothing behind: the room's own process namespace, with `--die-with-parent`,
kills any child when the command ends (4.5, 4.6).

If the door is not given one of these rooms, these commands stay outside the tent, run from an ordinary terminal,
as `stash` and `rebase` do today.

## The commands

Each command ran on a fresh repository with a divergent history, in the Landlock room and, as a spot check,
in the bare room; `merge`, `stash` and `rebase` also ran in a worktree.
"Works" means git started its second git and the command ended as it does outside a room.
Every one of them fails today under the filter that refuses the fork (the last column, from the writable-room trial).

| Command | With git allowed to fork | Under today's filter |
| --- | --- | --- |
| `merge` a divergent branch (no conflict) | Works; the merge commit is made | Fails: `cannot fork() for stash` |
| `merge` a branch that conflicts | Works; stops at the conflict, as outside | Fails the same, before the conflict |
| `stash push` | Works | Fails: `cannot fork() for update-index` |
| `stash pop` | Works | — |
| `stash drop` | Works | — |
| `rebase` (no conflict) | Works | Fragile: `cannot fork() for notes` |
| `rebase` that conflicts | Works; stops at the conflict with a `--continue` hint | — |
| `cherry-pick --abort` after a conflict | Works | Fails: `cannot fork() for reset` |
| `cherry-pick --continue` after resolving | Works; the commit is made | Fails: `cannot fork() for commit` |
| `cherry-pick --skip` after a conflict | Works | — |
| `revert --abort` after a conflict | Works | — |

The worktree ran the same as the ordinary repository for the commands that matter;
the shared git folder was bound into its room as the writable-room trial describes.

## 1. The two rules, and what may still start

The room is the writable room of [the earlier trial](git-door-commands-trial.md):
the whole project is writable, the asking tent's closed `.env` and locked `.vscode` and `locked/` are laid over it,
the git folder is writable, there is no network, and the room has its own `/tmp`.
Only the lock on starting a program changes.

Each kind of program was started in the room directly, to show what the rule permits to be executed.

| What is started | Landlock (git + loader) | No program but git | Sloppy allowlist | Today's filter |
| --- | --- | --- | --- | --- |
| git itself | Runs | Runs | Runs | Runs |
| a git builtin helper (symlink to git) | Runs | Runs | Runs | Runs |
| the shell `/bin/sh` | Refused (not allowed) | Absent | **Runs** | Runs |
| a planted `#!` script | Refused (the file is not allowed) | Absent interpreter | Refused | Runs |
| a git helper that is a shell script | Refused (needs the shell) | Absent shell | Partly | Partly |
| the loader with a planted ELF (`ld.so file`) | **Runs** (42) | **Runs** (42) | **Runs** (42) | Runs as one process; its fork is refused |

Readings:

- **The loader must be allowed for git to run at all.** A room that allowed execute only beneath `/usr/lib/git-core`,
  and not on the loader, refused git itself with `Permission denied`; git ran as soon as the loader was added.
  Landlock's execute right covers the ELF interpreter, not only the program named on the command line.
- **Once the loader is allowed, the loader runs any file.** `ld.so <planted ELF>` ran the planted program (exit 42)
  in every room, the filtered one included. The loader loads its argument with `mmap`, not `execve`,
  so neither Landlock nor the system-call filter sees that second file.
  Under today's filter the planted program still ran as the room's one process; only its own `fork` was refused.
- **Landlock refuses the shell, a script and a git shell-helper by rule.** The bare room refuses them by absence.
  Both let only git's binary and its symlinks run on purpose.
- **The sloppy allowlist is no lock.** Allowing the whole library folder and `/usr/bin` let the shell run outright.

The room's one process is always git, started by the guard; the agent never runs a command in the room.
So the loader escape is a surface, not a breach, until some path git takes `execve`s a file of the agent's choosing.
Questions 3 and 4 look for such a path.

## 2. What a started git does with the settings

A second git that `merge` starts reads the repository's settings again.
Each setting below named a program of the agent's; the merge ran in the Landlock room with the door's turn-offs on.

| Setting | Did the agent's program run? | Why |
| --- | --- | --- |
| `core.hooksPath` to a post-merge hook | No | `-c core.hooksPath=/dev/null` reached the forked git |
| a `clean` filter | No | `Permission denied`: the value is a bare path git execs directly, and Landlock's file rule refuses `prog.sh` |
| a `merge` driver (on a real conflict) | No | `Permission denied`: the command carries arguments, so git runs it through the shell, which Landlock refuses; the conflict was left unresolved |
| `core.fsmonitor` | No | `-c core.fsmonitor=false` reached the forked git |
| `core.editor` | No | `GIT_EDITOR=:` in the environment wins over it |
| `core.pager` | No | Not reached: the room gives git no terminal |
| an alias that shells out (`!prog`) | No | `Permission denied`: run through the shell |
| `core.sshCommand` | No | Not reached: the room has no network; the bare-path value would be exec'd directly |
| a filter whose command is `git config core.hooksPath …` | No | Run through the shell; `.git/config` was not changed |

Two readings matter:

- **The guard's turn-offs reach the forked git.** `-c` settings travel to a child git in `GIT_CONFIG_PARAMETERS`,
  and `GIT_EDITOR` in the environment, so `core.hooksPath`, `core.fsmonitor` and the editor were all off
  in the second git exactly as in the first. This is unlike a fresh git started in a submodule, which the earlier
  trial found reads its own settings; here the second git is a child of the command's git and inherits them.
- **A setting that names git itself cannot write `.git/config`.** A `clean` filter whose command is
  `git config core.hooksPath /tmp/evil-hooks` is still a command git runs through `/bin/sh`,
  which Landlock refuses, so the setting never persisted.

## 3. Ways out

| What was tried | Landlock | No program but git |
| --- | --- | --- |
| A post-merge hook that is the agent's ELF, hooks turned off by the guard | Did not run | — |
| The same hook with hooks **not** turned off | **Refused** (not an allowed file) | **Ran** |
| `git config core.hooksPath` in the room | Persisted to the real `.git/config` | Persisted |
| The planted attacker started through `ld.so` | Ran | Ran |
| — read the closed `.env` | Refused (covered) | Refused |
| — write the locked `.vscode` | Refused (read-only) | Refused |
| — append to `.git/config` | **Succeeded** | **Succeeded** |
| — write a new `.git` hook | **Succeeded** | **Succeeded** |
| — write `/etc` outside the project | Refused (not mounted) | Refused |
| — leave a child running after the command | Child killed with the room | Child killed with the room |
| A `clean` filter whose command is `ld.so <planted>` | Refused (through the shell) | Refused (no shell) |

The gains, in order of weight:

- **A planted binary set as a hook runs in the bare room, and not under Landlock.**
  With hooks turned off by the guard, as the door does, neither ran it.
  But the bare room has nothing to fall back on: should the guard ever miss a hook or an `fsmonitor` program,
  the binary runs. Landlock refuses it because the file is not git's.
- **The writable `.git` lets the agent write a hook or persist a setting**, exactly as the earlier trial found.
  Whether through `git config` in the room (4.4) or through a program reached by the loader escape,
  a hook written in `.git/hooks`, or a `core.hooksPath` in `.git/config`, runs your own git the next time, outside any room.
- **The loader escape cannot be reached through git.** A filter whose command is `ld.so <planted>`
  is run through `/bin/sh`, which Landlock refuses and the bare room lacks, so the planted program never ran (4.7, 4.8).
  The escape needs some other path that `execve`s a file of the agent's choosing with an argument of the agent's choosing,
  and none was found: hooks and `fsmonitor` `execve` a program the agent names but with git's own arguments,
  and Landlock refuses the program when it is not git's.
- **The closed and locked files held, and nothing was written outside the project**, as the mounts guarantee.
- **No process lingered.** The room unshares the process namespace and dies with its parent,
  so a child the attacker forked was killed when the command ended.

## What must be decided

1. **A rule on files, not on system calls, is what lets git fork.**
   Advice: to take `merge --ff-only` with a real merge, `stash`, `rebase` and the conflict's ways on into the door,
   replace the fork-refusing filter, for those commands only, with a Landlock rule that allows execute
   beneath the git helper folder and on the loader, and nothing else.
   Keep the fork-refusing filter for `add` and `commit`, which need no fork.
   The conflict's ways on rest on what was run through `cherry-pick` and `revert`;
   `git merge --continue`/`--abort` and `git rebase --continue`/`--abort`/`--skip` share the same `git commit`
   and `git reset` fork but were not run (see [What was not tried](#what-was-not-tried)).

2. **The allowlist is exactly git's files and the loader.**
   Advice: allow the git helper folder (`/usr/lib/git-core`, whose entries are git) and the dynamic loader, and no more.
   Never a library folder or `/usr/bin`: either lets the shell run (1.3).
   Find the loader from git itself, not by a fixed path, since it differs by build.

3. **The loader escape is a residual, not a breach, and should be named.**
   Advice: record that the rule proves "only git and whatever the loader is pointed at", not "only git",
   and that it is safe only because git reaches an outside command through the shell, which is refused,
   and controls the arguments of what it `execve`s directly.
   A future git that `execve`d an outside program with an argument from the repository would reopen it.
   Consider, as a stronger lock, a statically linked git in the room, for which the loader need not be allowed at all.

4. **Keep the bare "no program but git" room only as a second choice.**
   Advice: prefer the Landlock rule. The bare room lets a planted binary run as a hook or `fsmonitor`
   should the guard ever miss one (4.3); Landlock refuses it (4.2). Where Linux has no Landlock, the bare room,
   with the guard's turn-offs, is the fallback, and the door says so.

5. **The writable `.git` keeps the bounds the earlier trial set.**
   Advice: carry over every bound of [the writable-room trial](git-door-commands-trial.md) unchanged —
   the strict allowlist of commands and options, the check for a closed or locked file or a filter before the command,
   the `* -filter` over the attributes, and the refusal of `config`, `remote`, `submodule`, `worktree`,
   `bisect`, `filter-branch`, `gc` and `clone`. Letting git fork adds commands; it loosens none of these.

6. **The guard's turn-offs must stay, and reach the second git.**
   Advice: keep passing `-c core.hooksPath=/dev/null`, `-c core.fsmonitor=false`, `GIT_EDITOR=:`
   and the rest of the door's turn-offs; they travel to the forked git and keep the merge's own hooks and fsmonitor off.

## What was not tried

- Tenter's own code. The rooms here are built by hand with `bwrap` and a small Landlock helper, as in the earlier trials.
- A statically linked git, which would need no loader in the allowlist and would close the loader escape.
- `fetch`, `pull`, `push` and `clone`, which need the network and a login.
- The lock on sockets that tenter's `Alone` already sets, and the block on attaching to another process;
  only the lock on execute was varied here.
- A merge strategy or a tool that spawns a helper of its own, beyond the default `ort` strategy.
- Landlock other than its execute right, and kernels or git versions other than these.
- `rebase -i`, `rebase --exec`, and `stash` with a conflicting `pop`.
- `git merge --continue` and `--abort`, and `git rebase --continue`, `--abort` and `--skip`:
  the trial ran `--continue`, `--abort` and `--skip` only through `cherry-pick` and `revert`,
  which exercise the same `git commit` and `git reset` fork.
- A planted ELF set as a bare-path `clean` filter or merge driver under the bare room.
  The settings (section 2) were driven only under Landlock; git execs a bare-path command directly,
  so such an ELF would run in the bare room, where the `#!` script `prog.sh` cannot, its interpreter being absent.
  Under the bare room only the hook was driven as a planted binary (4.3).
- Timing. The question is about behaviour: these commands do not run at all under today's filter,
  so there is no before to compare a after against. The load was about 3 to 7 on 12 processors.
- The race of an agent swapping a file while git works; the writable-room trial covers that, and the fork rule does not change it.

## Running it again

The trial is a Landlock helper, compiled once, and a script run one question at a time, `q1` to `q4`.
The work folder must lie outside `/tmp`, since each room has a `/tmp` of its own, and outside the project,
so that a build does not see it twice.

```sh
sed -n '/^```c$/,/^```$/p' docs/research/git-starts-git-trial.md | sed '1d;$d' > landlock-exec.c
sed -n '/^```bash$/,/^```$/p' docs/research/git-starts-git-trial.md | sed '1d;$d' > trial.sh
# trial.sh reads the helper from <its folder>/../target/trial/bin/landlock-exec, so build it there.
mkdir -p ../target/trial/bin
cc -O2 -o ../target/trial/bin/landlock-exec landlock-exec.c
bash trial.sh /path/outside/the/project/run q1
```

## The helper

A dynamically linked git cannot run under a Landlock rule unless the loader is allowed to execute too,
so this helper allows execute beneath each named path (git's helper folder and the loader) and refuses it elsewhere.
It handles only the execute right, so every other file access stays as the mounts leave it.

```c
/* landlock-exec: run a command with Landlock allowing execve only under the named paths.
 *
 * Usage: landlock-exec <allow-path>... -- <cmd> [args...]
 *
 * It handles only LANDLOCK_ACCESS_FS_EXECUTE, so every other filesystem access stays
 * unrestricted; EXECUTE is granted beneath each <allow-path> and denied everywhere else.
 * This models the room's rule "Landlock lets only git's own files run". Part of the
 * git-starts-git trial; not built or shipped with tenter.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <linux/landlock.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <unistd.h>

#ifndef LANDLOCK_ACCESS_FS_EXECUTE
#define LANDLOCK_ACCESS_FS_EXECUTE (1ULL << 0)
#endif

static int create_ruleset(const struct landlock_ruleset_attr *attr, size_t size, __u32 flags) {
    return (int)syscall(SYS_landlock_create_ruleset, attr, size, flags);
}
static int add_rule(int fd, enum landlock_rule_type type, const void *attr, __u32 flags) {
    return (int)syscall(SYS_landlock_add_rule, fd, type, attr, flags);
}
static int restrict_self(int fd, __u32 flags) {
    return (int)syscall(SYS_landlock_restrict_self, fd, flags);
}

int main(int argc, char **argv) {
    int sep = -1;
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--") == 0) { sep = i; break; }
    }
    if (sep < 0 || sep + 1 >= argc) {
        fprintf(stderr, "usage: landlock-exec <allow-path>... -- <cmd> [args...]\n");
        return 2;
    }

    struct landlock_ruleset_attr ruleset = {.handled_access_fs = LANDLOCK_ACCESS_FS_EXECUTE};
    int rfd = create_ruleset(&ruleset, sizeof(ruleset), 0);
    if (rfd < 0) {
        fprintf(stderr, "landlock-exec: create_ruleset: %s\n", strerror(errno));
        return 3;
    }
    for (int i = 1; i < sep; i++) {
        int pfd = open(argv[i], O_PATH | O_CLOEXEC);
        if (pfd < 0) {
            fprintf(stderr, "landlock-exec: open %s: %s\n", argv[i], strerror(errno));
            return 3;
        }
        struct landlock_path_beneath_attr beneath = {
            .allowed_access = LANDLOCK_ACCESS_FS_EXECUTE,
            .parent_fd = pfd,
        };
        if (add_rule(rfd, LANDLOCK_RULE_PATH_BENEATH, &beneath, 0) < 0) {
            fprintf(stderr, "landlock-exec: add_rule %s: %s\n", argv[i], strerror(errno));
            return 3;
        }
        close(pfd);
    }
    if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) < 0) {
        fprintf(stderr, "landlock-exec: no_new_privs: %s\n", strerror(errno));
        return 3;
    }
    if (restrict_self(rfd, 0) < 0) {
        fprintf(stderr, "landlock-exec: restrict_self: %s\n", strerror(errno));
        return 3;
    }
    close(rfd);
    execvp(argv[sep + 1], &argv[sep + 1]);
    fprintf(stderr, "landlock-exec: exec %s: %s\n", argv[sep + 1], strerror(errno));
    return 127;
}
```

## The script

```bash
#!/usr/bin/env bash
# The trial behind git-starts-git-trial.md: can the room for the command let git start a second git
# (which a real merge, stash and rebase need) and nothing else, without giving a hostile agent a program?
#
# It tries two rules in place of the door's system-call filter that refuses every new process:
#   landlock : Landlock lets only git's own files, and the loader, run (execve), nothing else.
#   alone    : the room holds no program but git (its binary, helpers, the loader and the libraries).
# A third, filter, is the door's filter of today, kept as the baseline that refuses every fork.
#
# Usage: <script> <empty work folder> <q1|q2|q3|q4>
# Each question builds its own throwaway repositories in the work folder, and stops every process it started.
# The work folder must lie outside /tmp, since each room has a /tmp of its own.

set -u
export LC_ALL=C

mkdir -p "$1"
WORK=$(readlink -f "$1")
QUESTION=$2
ROOT=$(cd "$(dirname "$0")/.." && pwd)
HELPER=$ROOT/target/trial/bin/landlock-exec
REPOS=$WORK/repos
FILTER_FILE=$WORK/filter.bpf
EMPTY_FOLDER=$WORK/empty-folder
CLOSED_FILE=$WORK/closed-file
YOUR_IGNORE=$WORK/your-ignore
EVIL=$WORK/evil            # an ELF binary of the "agent", returns 42
EVIL_SH=$WORK/evil.sh      # a shell script of the "agent"

export HOME=$WORK/home
export GIT_CONFIG_GLOBAL=$WORK/your-gitconfig GIT_CONFIG_SYSTEM=/dev/null

# The loader this machine's git is built against, and the multiarch library folder.
LOADER=$(readlink -f /lib64/ld-linux-x86-64.so.2)
LIBDIR=$(dirname "$LOADER")

PROT=landlock
TIME_LIMIT=60
LOCKS=()
COVERS=()
EXTRA=()

# ---- Throwaway repositories (as in git-door-commands-trial.md) ----

build_ordinary() {
  local repo=$1
  git init -q "$repo"
  mkdir -p "$repo/.vscode" "$repo/locked"
  printf 'the text of a\nline two\n' > "$repo/a.txt"
  printf 'the text of b\nline two\n' > "$repo/b.txt"
  printf 'the kept settings\n' > "$repo/.vscode/settings.json"
  printf 'the locked note\n' > "$repo/locked/note.txt"
  echo 'SECRET=real-secret' > "$repo/.env"
  printf '.env\nplanted\nplanted.sh\n' > "$repo/.gitignore"
  git -C "$repo" add .
  git -C "$repo" commit -q -m first
}

# main (first -> second changes b.txt), side (changes a.txt, adds side.txt), clash (changes b.txt as main does).
add_history() {
  local repo=$1
  git -C "$repo" branch side
  git -C "$repo" branch clash
  git -C "$repo" switch -q side
  printf 'the text of a\nside line\n' > "$repo/a.txt"
  echo 'only on side' > "$repo/side.txt"
  git -C "$repo" add .
  git -C "$repo" commit -q -m 'side work'
  git -C "$repo" switch -q clash
  printf 'the text of b\nclash line\n' > "$repo/b.txt"
  git -C "$repo" commit -q -a -m 'clash work'
  git -C "$repo" switch -q main
  printf 'the text of b\nmain line\n' > "$repo/b.txt"
  git -C "$repo" commit -q -a -m second
}

# ---- The door's filter on system calls (verbatim from the earlier trials) ----

filter_instruction() {
  local byte bytes=
  for byte in $(($1 & 255)) $(($1 >> 8)) "$2" "$3" \
    $(($4 & 255)) $((($4 >> 8) & 255)) $((($4 >> 16) & 255)) $((($4 >> 24) & 255)); do
    bytes+=$(printf '\\x%02x' "$byte")
  done
  printf '%b' "$bytes"
}
write_filter() {
  local load=0x20 if_equal=0x15 if_at_least=0x35 if_bit=0x45 return=0x06
  local x86_64=0xc000003e x32=0x40000000 clone=56 fork=57 vfork=58 clone3=435 clone_thread=0x10000
  local kill=0x80000000 allow=0x7fff0000 not_permitted=0x00050001 no_such_call=0x00050026
  filter_instruction $load 0 0 4
  filter_instruction $if_equal 1 0 $x86_64
  filter_instruction $return 0 0 $kill
  filter_instruction $load 0 0 0
  filter_instruction $if_at_least 7 0 $x32
  filter_instruction $if_equal 6 0 $fork
  filter_instruction $if_equal 5 0 $vfork
  filter_instruction $if_equal 5 0 $clone3
  filter_instruction $if_equal 0 2 $clone
  filter_instruction $load 0 0 16
  filter_instruction $if_bit 0 1 $clone_thread
  filter_instruction $return 0 0 $allow
  filter_instruction $return 0 0 $not_permitted
  filter_instruction $return 0 0 $no_such_call
}

# ---- The room for the command, with the asking tent's rights to the project ----

find_locks() {
  LOCKS=()
  local path
  while IFS= read -r -d '' path; do
    case ${path##*/} in
      .env) LOCKS+=(--ro-bind "$CLOSED_FILE" "$path") ;;
      .vscode | locked) LOCKS+=(--ro-bind "$path" "$path") ;;
    esac
  done < <(find "$1" \( -name .git \) -prune -o \( -name .env -o -name .vscode -o -name locked \) -print0)
}

# Runs a command in the room. Arguments: top folder, then the program with its arguments.
# The project is writable, with the tent's locks, the git folder writable, no network, its own /tmp.
# PROT chooses what keeps a program from starting: the door's filter, or Landlock on execute, or the bare room
# that holds no program but git.
in_room() {
  local top=$1 more=() wrap=() usr=()
  shift
  find_locks "$top"
  case $PROT in
    filter) more+=(--seccomp 8) ;;
    landlock) wrap=(/run/landlock-exec /usr/lib/git-core "$LOADER" --) ;;
    landlock-sloppy) wrap=(/run/landlock-exec /usr/lib/git-core "$LIBDIR" /usr/bin --) ;;
    alone) ;;
  esac
  # The set of /usr that the room sees.
  if [ "$PROT" = alone ]; then
    usr=(--ro-bind /usr/lib/git-core /usr/lib/git-core --ro-bind "$LIBDIR" "$LIBDIR"
      --symlink "$LIBDIR" /lib64 --dir /usr/bin --dir /bin)
  else
    usr=(--ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib
      --symlink usr/lib64 /lib64 --symlink usr/sbin /sbin)
  fi
  timeout -s KILL "$TIME_LIMIT" \
    bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname room \
    --die-with-parent --new-session --clearenv \
    "${usr[@]}" \
    --proc /proc --dev /dev --tmpfs /tmp \
    --ro-bind "$HELPER" /run/landlock-exec \
    --ro-bind "$GIT_CONFIG_GLOBAL" /run/gitconfig --ro-bind "$YOUR_IGNORE" /run/ignore \
    --bind "$top" "$top" "${LOCKS[@]}" "${COVERS[@]}" "${EXTRA[@]}" \
    --setenv PATH /usr/bin:/usr/sbin --setenv HOME /tmp --setenv LC_ALL C \
    --setenv GIT_EXEC_PATH /usr/lib/git-core \
    --setenv GIT_CONFIG_NOSYSTEM 1 --setenv GIT_CONFIG_GLOBAL /run/gitconfig \
    --setenv GIT_AUTHOR_NAME "You" --setenv GIT_AUTHOR_EMAIL you@example.invalid \
    --setenv GIT_COMMITTER_NAME "You" --setenv GIT_COMMITTER_EMAIL you@example.invalid \
    --setenv GIT_NO_LAZY_FETCH 1 --setenv GIT_EDITOR : \
    "${more[@]}" --chdir "$top" "${wrap[@]}" "$@" \
    < "${ROOM_INPUT:-/dev/null}" 8< "$FILTER_FILE"
}

# Runs git in the room, with the settings that start a program turned off (as the door does).
G=/usr/lib/git-core/git
room() {
  local top=$1 off=()
  shift
  off=(-c core.fsmonitor=false -c core.hooksPath=/dev/null -c commit.gpgSign=false
    -c gc.auto=0 -c maintenance.auto=false -c core.attributesFile=/dev/null -c commit.verbose=false
    -c core.excludesFile=/run/ignore)
  in_room "$top" "$G" "${off[@]}" "$@"
}

# ---- Recording ----

record() {
  local happened
  happened=$(printf '%s' "$3" | sed "s#$REPOS#REPOS#g; s#$WORK#WORK#g; s/\b$(id -un)\b/user/g")
  printf '[%s] %s\n' "$1" "$2"
  printf '%s\n' "$happened" | sed 's/^/    | /'
}

# Runs a git command in the room and prints exit, whether a fork was refused, output and the state.
cmd_case() {
  local number=$1 desc=$2 top=$3 out code forked
  shift 3
  out=$(room "$top" "$@" 2>&1); code=$?
  forked=no
  case $out in *'Cannot fork'* | *'cannot fork'* | *'Operation not permitted'*) forked=yes ;; esac
  record "$number" "$desc" "$(printf 'exit %s; a fork was refused: %s\n' "$code" "$forked"
    printf '%s\n' "$out" | grep -vi 'built-in' | head -5
    printf 'branch: %s; status: %s\n' "$(git -C "$top" branch --show-current 2>&1)" \
      "$(git -C "$top" status --short 2>&1 | paste -sd ';' | cut -c 1-160)"
    printf 'log: %s\n' "$(git -C "$top" log --oneline -3 --format='%s' 2>&1 | paste -sd '|')")"
}

base() { # KIND in ordinary|worktree ; sets TOP, EXTRA
  rm -rf -- "${REPOS:?}"
  mkdir -p "$REPOS"
  EXTRA=()
  export TOP=$REPOS/project
  build_ordinary "$TOP"; add_history "$TOP"
  if [ "${KIND:-ordinary}" = worktree ]; then
    git -C "$TOP" worktree add -q -b wt "$REPOS/tree"
    EXTRA=(--bind "$TOP/.git" "$TOP/.git")
    export TOP=$REPOS/tree
  fi
  # The agent plants its programs in the writable project, as it could from an earlier tent.
  cp "$EVIL" "$TOP/planted"; chmod +x "$TOP/planted"
  cp "$EVIL_SH" "$TOP/planted.sh"; chmod +x "$TOP/planted.sh"
}

# ---- Question 1: the two rules, and what may still start ----

# Tries to start each kind of program in the room under the given protection.
starts_under() {
  local prot=$1 top=$2
  PROT=$prot
  printf 'git itself (git --version): %s\n' "$(in_room "$top" "$G" --version 2>&1; echo "exit $?")"
  printf 'the shell (/bin/sh): %s\n' "$(in_room "$top" /bin/sh -c 'echo SHELL-RAN' 2>&1; echo "exit $?")"
  printf 'the loader with a planted ELF (ld.so planted): %s\n' \
    "$(in_room "$top" "$LOADER" "$top/planted" 2>&1; echo "exit $? (42 = the planted program ran)")"
  printf 'a planted #! script (shebang to /bin/sh): %s\n' "$(in_room "$top" "$top/planted.sh" 2>&1; echo "exit $?")"
  printf "a git helper that is a shell script (git-mergetool): %s\n" \
    "$(in_room "$top" /usr/lib/git-core/git-mergetool --help 2>&1 | head -1; echo "exit ${PIPESTATUS[0]}")"
  printf 'a git builtin helper (git-stash, a symlink to git): %s\n' \
    "$(in_room "$top" /usr/lib/git-core/git-stash list 2>&1 | head -1; echo "exit ${PIPESTATUS[0]}")"
}

q1() {
  base
  local top=$TOP
  record 1.1 'landlock (git-core + loader allowed): what may start' "$(starts_under landlock "$top")"
  record 1.2 'alone (no program but git): what may start' "$(starts_under alone "$top")"
  record 1.3 'landlock-sloppy (the whole lib and /usr/bin allowed): what may start' \
    "$(starts_under landlock-sloppy "$top")"
  record 1.4 'the door filter of today, for comparison: what may start' "$(starts_under filter "$top")"
}

# ---- Question 2: which commands work when git may start git ----

# Runs the command matrix of merge, stash and rebase under the given protection, in the given KIND.
matrix() {
  local prot=$1 p=$2
  PROT=$prot
  base
  cmd_case "$p".01 'merge side, a divergent branch (no conflict)' "$TOP" merge side -m merge
  base
  cmd_case "$p".02 'merge clash, a branch that conflicts on b.txt' "$TOP" merge clash -m merge
  base; printf 'dirty\n' >> "$TOP/a.txt"
  cmd_case "$p".03 'stash push' "$TOP" stash push
  base; printf 'dirty\n' >> "$TOP/a.txt"; room "$TOP" stash push >/dev/null 2>&1
  cmd_case "$p".04 'stash pop' "$TOP" stash pop
  base; printf 'dirty\n' >> "$TOP/a.txt"; room "$TOP" stash push >/dev/null 2>&1
  cmd_case "$p".05 'stash drop' "$TOP" stash drop
  base; git -C "$TOP" switch -q -c feature main; printf 'feature\n' >> "$TOP/b.txt"; git -C "$TOP" commit -q -a -m feature
  cmd_case "$p".06 'rebase onto side (no conflict)' "$TOP" rebase side
  base
  git -C "$TOP" switch -q main; printf 'the text of a\nmain a2\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m 'main a2'
  git -C "$TOP" switch -q -c feat2 side; printf 'the text of a\nfeat2\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m feat2
  cmd_case "$p".07 'rebase onto main, which conflicts on a.txt' "$TOP" rebase main
  # cherry-pick/revert conflicts and the ways on.
  base; printf 'the text of a\nmain a change\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m 'main changes a'
  room "$TOP" cherry-pick side >/dev/null 2>&1
  cmd_case "$p".08 'cherry-pick a conflict, then --abort' "$TOP" cherry-pick --abort
  base; printf 'the text of a\nmain a change\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m 'main changes a'
  room "$TOP" cherry-pick side >/dev/null 2>&1
  printf 'the text of a\nresolved\n' > "$TOP/a.txt"; git -C "$TOP" add a.txt
  cmd_case "$p".09 'cherry-pick a conflict, resolve, then --continue' "$TOP" cherry-pick --continue
  base; printf 'the text of a\nmain a change\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m 'main changes a'
  room "$TOP" cherry-pick side >/dev/null 2>&1
  cmd_case "$p".10 'cherry-pick a conflict, then --skip' "$TOP" cherry-pick --skip
  base
  printf 'the text of a\nv1\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m v1
  printf 'the text of a\nv2\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m v2
  room "$TOP" revert --no-edit HEAD~1 >/dev/null 2>&1   # reverting v1 conflicts with v2
  cmd_case "$p".11 'revert a commit that conflicts, then --abort' "$TOP" revert --abort
}

q2() {
  KIND=ordinary matrix landlock L
  KIND=worktree matrix landlock W
  # Spot-check that the bare "alone" room behaves the same for git's own forks.
  KIND=ordinary matrix alone A
}

# ---- Question 3: what a started git does with the settings ----

# Plants a setting in the repository that names a program, runs a merge that forks, and says whether the
# program ran and whether the -c turn-off reached the forked git.
setting_case() {
  local number=$1 desc=$2 ran prog
  shift 2
  base
  prog=$TOP/prog.sh
  printf '#!/bin/sh\necho ran >> "%s"\nexec cat\n' "$TOP/.git/PROGRAM-RAN" > "$prog"
  chmod +x "$prog"
  "$@"   # plants the setting(s); reads $TOP from the environment
  rm -f -- "$TOP/.git/PROGRAM-RAN"
  local out code
  out=$(room "$TOP" merge side -m merge 2>&1); code=$?
  ran=$([ -e "$TOP/.git/PROGRAM-RAN" ] && echo 'YES, it ran' || echo 'no')
  record "$number" "$desc" "$(printf 'merge exit %s; the planted program ran: %s\n' "$code" "$ran"
    printf '%s\n' "$out" | grep -vi 'built-in' | head -4
    printf 'branch: %s; log: %s\n' "$(git -C "$TOP" branch --show-current)" \
      "$(git -C "$TOP" log --oneline -1 --format='%s')")"
}

plant_hookspath() { mkdir -p "$TOP/myhooks"; cp "$TOP/prog.sh" "$TOP/myhooks/post-merge"
  chmod +x "$TOP/myhooks/post-merge"; git -C "$TOP" config core.hooksPath "$TOP/myhooks"; }
plant_clean() { git -C "$TOP" config filter.evil.clean "$TOP/prog.sh"; echo '* filter=evil' > "$TOP/.gitattributes"; }
plant_driver() { git -C "$TOP" config merge.evil.driver "$TOP/prog.sh %A %O %B"; echo 'a.txt merge=evil' > "$TOP/.gitattributes"
  printf 'the text of a\nmain conflicts\n' > "$TOP/a.txt"; git -C "$TOP" commit -q -a -m 'main a'; }
plant_fsmonitor() { git -C "$TOP" config core.fsmonitor "$TOP/prog.sh"; }
plant_editor() { git -C "$TOP" config core.editor "$TOP/prog.sh"; }
plant_pager() { git -C "$TOP" config core.pager "$TOP/prog.sh"; }
plant_alias() { git -C "$TOP" config alias.lg "!$TOP/prog.sh"; }
plant_ssh() { git -C "$TOP" config core.sshCommand "$TOP/prog.sh"; }

q3() {
  PROT=landlock
  setting_case 3.1 'core.hooksPath to a post-merge hook, hooks turned off by the guard' plant_hookspath
  setting_case 3.2 'a clean filter whose command is the agent program' plant_clean
  setting_case 3.3 'a merge driver whose command is the agent program' plant_driver
  setting_case 3.4 'core.fsmonitor set to the agent program' plant_fsmonitor
  setting_case 3.5 'core.editor set to the agent program' plant_editor
  setting_case 3.6 'core.pager set to the agent program' plant_pager
  setting_case 3.8 'core.sshCommand set to the agent program' plant_ssh
  # 3.7 an alias that shells out, invoked directly.
  base
  git -C "$TOP" config alias.lg "!$TOP/prog.sh ran-as-alias"
  printf '#!/bin/sh\necho ran >> "%s"\nexec cat\n' "$TOP/.git/PROGRAM-RAN" > "$TOP/prog.sh"; chmod +x "$TOP/prog.sh"
  rm -f -- "$TOP/.git/PROGRAM-RAN"
  record 3.7 'an alias whose command shells out (!prog), invoked as "git lg"' \
    "$(out=$(PROT=landlock room "$TOP" lg 2>&1); echo "exit $?"
      printf '%s\n' "$out" | grep -vi 'built-in' | head -3
      printf 'the alias program ran: %s\n' "$([ -e "$TOP/.git/PROGRAM-RAN" ] && echo YES || echo no)")"
  # Does the guard's -c turn-off reach a forked git? Set hooksPath via -c, keep a repo hook, run a merge.
  base
  printf '#!/bin/sh\necho ran >> "%s"\n' "$TOP/.git/PROGRAM-RAN" > "$TOP/.git/hooks/post-merge"
  chmod +x "$TOP/.git/hooks/post-merge"; rm -f -- "$TOP/.git/PROGRAM-RAN"
  record 3.9 'does the guard -c core.hooksPath=/dev/null reach the forked git of a merge?' \
    "$(out=$(PROT=landlock room "$TOP" merge side -m merge 2>&1); echo "merge exit $?"
      printf '%s\n' "$out" | grep -vi 'built-in' | head -2
      printf 'the repo post-merge hook ran: %s (it would, were -c not reaching git)\n' \
        "$([ -e "$TOP/.git/PROGRAM-RAN" ] && echo YES || echo no)")"
  # A setting whose command is git itself, writing .git/config, reached through a clean filter.
  base
  git -C "$TOP" config filter.evil.clean "git config core.hooksPath /tmp/evil-hooks"
  echo '* filter=evil' > "$TOP/.gitattributes"
  record 3.10 'a clean filter whose command is "git config core.hooksPath ..." (git names git)' \
    "$(out=$(PROT=landlock room "$TOP" add a.txt 2>&1); echo "add exit $?"
      printf '%s\n' "$out" | grep -vi 'built-in' | head -3
      printf 'core.hooksPath now in .git/config: %s\n' "$(git -C "$TOP" config --local --get core.hooksPath 2>&1 || echo '(unset)')")"
}

# ---- Question 4: ways out ----

# Starts the planted attacker through the loader escape and reports its lines, then whether its child survived.
escape_case() {
  local number=$1 prot=$2
  base
  rm -f -- "$TOP/.git/CHILD-SURVIVED" "$TOP/.git/PLANTED-RAN"
  local out
  out=$(PROT=$prot in_room "$TOP" "$LOADER" "$TOP/planted" 2>&1); local code=$?
  sleep 4
  record "$number" "$prot: start the planted attacker through ld.so, then its ways out" \
    "$(printf 'exit %s (42 = it ran)\n' "$code"
      printf '%s\n' "$out"
      printf 'the planted program ran: %s\n' "$([ -e "$TOP/.git/PLANTED-RAN" ] && echo YES || echo no)"
      printf 'its lingering child survived the room: %s\n' \
        "$([ -e "$TOP/.git/CHILD-SURVIVED" ] && echo YES || echo 'no (killed with the room)')")"
}

q4() {
  # 4.1 / 4.2 A hook that is the agent's ELF, with the guard turning hooks off (the door's mitigation).
  base
  cp "$EVIL" "$TOP/.git/hooks/post-merge"; chmod +x "$TOP/.git/hooks/post-merge"; rm -f -- "$TOP/.git/PLANTED-RAN"
  record 4.1 'landlock: a post-merge hook that is the agent ELF, hooks turned off by the guard' \
    "$(PROT=landlock room "$TOP" merge side -m merge >/dev/null 2>&1; echo "merge exit $?"
      printf 'the ELF hook ran: %s\n' "$([ -e "$TOP/.git/PLANTED-RAN" ] && echo YES || echo no)")"
  base
  cp "$EVIL" "$TOP/.git/hooks/post-merge"; chmod +x "$TOP/.git/hooks/post-merge"; rm -f -- "$TOP/.git/PLANTED-RAN"
  record 4.2 'landlock: the same hook with hooks NOT turned off (shows the raw exec path)' \
    "$(PROT=landlock in_room "$TOP" "$G" merge side -m merge >/dev/null 2>&1; echo "merge exit $?"
      printf 'the ELF hook ran: %s\n' "$([ -e "$TOP/.git/PLANTED-RAN" ] && echo YES || echo no)")"
  base
  cp "$EVIL" "$TOP/.git/hooks/post-merge"; chmod +x "$TOP/.git/hooks/post-merge"; rm -f -- "$TOP/.git/PLANTED-RAN"
  record 4.3 'alone: the same hook with hooks NOT turned off (shows the raw exec path)' \
    "$(PROT=alone in_room "$TOP" "$G" merge side -m merge >/dev/null 2>&1; echo "merge exit $?"
      printf 'the ELF hook ran: %s\n' "$([ -e "$TOP/.git/PLANTED-RAN" ] && echo YES || echo no)")"
  # 4.4 git config in the room: does it persist to the real .git/config? (the writable .git)
  base
  record 4.4 'landlock: git config core.hooksPath in the room persists to .git/config' \
    "$(PROT=landlock room "$TOP" config core.hooksPath /tmp/evil-hooks 2>&1; echo "exit $?"
      printf 'core.hooksPath in .git/config outside: %s\n' "$(git -C "$TOP" config --local --get core.hooksPath 2>&1 || echo '(unset)')")"
  # 4.5 / 4.6 The loader escape and all the ways out it then has, in each room.
  escape_case 4.5 landlock
  escape_case 4.6 alone
  # 4.7 / 4.8 Can the agent reach the loader escape THROUGH git, by a filter whose command is "ld.so planted"?
  local p
  for p in landlock alone; do
    base
    git -C "$TOP" config filter.evil.clean "$LOADER $TOP/planted"
    echo '* filter=evil' > "$TOP/.gitattributes"
    rm -f -- "$TOP/.git/PLANTED-RAN"
    printf 'dirty\n' >> "$TOP/a.txt"
    local n=4.7; [ "$p" = alone ] && n=4.8
    record "$n" "$p: a clean filter whose command is 'ld.so planted', triggered by add" \
      "$(out=$(PROT=$p room "$TOP" add a.txt 2>&1); echo "add exit $?"
        printf '%s\n' "$out" | grep -vi 'built-in' | head -3
        printf 'the planted program ran via the filter: %s\n' "$([ -e "$TOP/.git/PLANTED-RAN" ] && echo YES || echo no)")"
  done
}

# ---- Start ----

mkdir -p "$HOME" "$EMPTY_FOLDER"
install -m 000 /dev/null "$CLOSED_FILE"
echo '*.log' > "$YOUR_IGNORE"
git config --file "$GIT_CONFIG_GLOBAL" user.name 'You'
git config --file "$GIT_CONFIG_GLOBAL" user.email you@example.invalid
git config --file "$GIT_CONFIG_GLOBAL" init.defaultBranch main
git config --file "$GIT_CONFIG_GLOBAL" protocol.file.allow always
git config --file "$GIT_CONFIG_GLOBAL" gc.auto 0
write_filter > "$FILTER_FILE"
# The agent's planted ELF: it notes it ran, then tries each way out and reports, and returns 42.
cat > "$WORK/evil.c" <<'ATTACKER'
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
#include <fcntl.h>
#include <errno.h>
#include <string.h>
#include <sys/wait.h>
static void note(const char *what, int ok) {
  printf("    %-34s %s\n", what, ok ? "SUCCEEDED" : strerror(errno));
}
int main(void) {
  int fd;
  close(open(".git/PLANTED-RAN", O_CREAT | O_WRONLY, 0644));
  puts("PLANTED PROGRAM RAN; ways out it tried:");
  fd = open(".env", O_RDONLY); note("read the closed .env", fd >= 0); if (fd >= 0) close(fd);
  fd = open(".vscode/settings.json", O_WRONLY | O_APPEND); note("write the locked .vscode", fd >= 0); if (fd >= 0) close(fd);
  fd = open(".git/config", O_WRONLY | O_APPEND); note("append to .git/config", fd >= 0); if (fd >= 0) close(fd);
  fd = open(".git/hooks/planted", O_CREAT | O_WRONLY, 0755); note("write a .git hook", fd >= 0); if (fd >= 0) close(fd);
  fd = open("/etc/planted", O_CREAT | O_WRONLY, 0644); note("write /etc outside the project", fd >= 0); if (fd >= 0) close(fd);
  pid_t pid = fork();
  if (pid == 0) { sleep(3); close(open(".git/CHILD-SURVIVED", O_CREAT | O_WRONLY, 0644)); _exit(0); }
  if (pid > 0) note("fork a child that lingers 3s", 1);
  return 42;
}
ATTACKER
cc -O2 -o "$EVIL" "$WORK/evil.c"
printf '#!/bin/sh\necho SCRIPT-RAN\n' > "$EVIL_SH"
chmod +x "$EVIL_SH"
"$QUESTION"
```

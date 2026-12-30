# Trial: all ordinary git commands through a git door that also writes the project

The git door today takes only `git add` and `git commit`.
The idea is to let it take all ordinary git commands, with the policy choosing which a tent gets.
For that, the room that runs the command, which already writes in `.git`,
would also write in the project's files, exactly those the asking tent can write in,
so that most commands need no more than a line and a list of options.

This trial asks: does such a room work, which commands run in it, and what can a hostile agent do with it?
Read [the door's design](../design/git.md#the-git-door), [the door trial](trial-git-door.md)
and [the tent-per-agent trial](tent-per-agent-trial.md) first; this one builds on them.

```yaml
status:   open
outcome:  open; yes, with real limits — the writable room runs most working-tree commands (rm, mv, restore, reset, checkout, switch, branch, tag, cherry-pick, revert, clean, commit --amend) with no program started, but merge works only as a fast-forward, stash and rebase want a program and fail under the filter, cherry-pick and revert cannot continue or abort a conflict, a command that must change a locked file or a file with a required filter half-completes, a command can move another worktree's branch and drop another tent's lock, and the writable .git means options must be listed one by one and config, remote, submodule, worktree, bisect, filter-branch, gc and clone never
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1
tools:    bubblewrap 0.11.1, git 2.53.0
method:   a room built by hand with bwrap in the script at the end, run on throwaway repositories; 150 cases and 200 tries of one race, at a load of about 5 to 20 on 12 processors
```

## The answer

**Yes, the room works for most commands, but the filter stays the lock and the writable `.git` sets the real bound.**

A room that gives the command the asking tent's own rights to the project
— closed files stay closed, locked names stay locked, read-only stays read-only, the git folder is open for writing —
with the filter on system calls that refuses a new process left on, runs most of the common working-tree commands
with the command, its options and [the settings the room turns off](#1-the-room-that-writes):
`rm`, `mv`, `restore` (with and without `--staged`), `reset`, `checkout`, `switch`, `branch`, `tag`,
`cherry-pick`, `revert`, `clean`, and `commit --amend`.
With those settings off, and in a repository whose settings name no program, none of them wanted one,
apart from continuing or aborting a conflict.

Four things set the bound:

1. **The filter refuses a program, which `merge`, `stash`, `rebase` and a conflict's way on need.**
   A real (non-fast-forward) `merge` starts `git stash create` and fails; `stash` starts `git update-index` and fails;
   `rebase` starts `git notes`, and the one tried rebase finished and lost only its copy of the notes.
   Of `merge`, only a fast-forward works.
   `cherry-pick` and `revert` run, but cannot continue or abort a conflict, since that starts `git commit` or `git reset`.
2. **Some commands stop halfway.**
   `switch` and `checkout` move `HEAD` but leave a read-only locked file at its old content.
   The agent cannot reach the new branch's content, but can go back with `-f`,
   which also discards its other uncommitted changes.
   A required filter leaves `HEAD` where it was, with other files already changed;
   `reset --hard` brings those back, but not the file with the filter (7.04b).
   A command that removes a submodule leaves its folder behind:
   a plain `switch` back then fails and changes the index,
   and `switch -f` goes back, which also discards other uncommitted changes (2.4b, 2.4c).
   Without `-f`, a closed file that the current branch tracks makes `switch` and `checkout` abort
   before they change anything.
   An ignored closed file that only the target tracks does not stop `switch`:
   `HEAD` moves, with exit 0, and the file stays as it was (3.9).
   `reset --hard` fails over a tracked closed file, but may already have changed other files.
   A secret's file was never changed.
3. **The command reaches past the agent's own work.**
   `branch -m` and `switch --ignore-other-worktrees` move the branch of another worktree,
   and a command that replaces a file that only another live tent locks removes that lock.
4. **The writable `.git` is the real danger.**
   A command that writes config persists to the real `.git/config`.
   `git config` there can set a hook, a filter or `core.fsmonitor` that then runs outside the tent, with your own git.
   So the list must be a strict allowlist of commands and options, never "all ordinary commands":
   `config`, `remote`, `submodule`, `worktree`, `bisect`, `filter-branch`, `gc` and `clone` must never be in it.
   Some listed commands write config too, the `branch.<name>` lines that say what a branch tracks;
   with `branch.autoSetupMerge=false`, a new branch gets none.

## The commands

Each command placed: safe to list, safe with only these options, or never, with the reason in one line.
"Safe to list" still means with the options [below](#the-options-each-listed-command-takes),
with the one-command-per-worktree rule the door keeps today,
and with the guard writing the command line itself and passing on no word of the agent's as an option.
`config` was run once (4.4);
`remote`, `submodule`, `worktree`, `bisect`, `filter-branch`, `gc`, `init` and `clone` are placed by reading alone.

| Command | Placement | Reason |
| --- | --- | --- |
| `rm` | Safe to list | Writes the index and the worktree; starts no program |
| `mv` | Safe to list | Renames in the index and the worktree; starts no program |
| `restore` | Safe to list | Restores the worktree or the index (`--staged`); starts no program |
| `reset` | Safe with only these options; `--hard` needs a check first | `--hard` loses unstaged changes for good, and stops halfway over a required filter (7.05) |
| `checkout` | Safe with only these options, and a check first | Stops halfway over a locked file (part 3); `--ignore-other-worktrees` and `-B` reach other branches, `--track` writes config |
| `switch` | Safe with only these options, and a check first | As `checkout`, with `-C` for `-B` |
| `branch` | Safe with only these options | `-m` renames another worktree's branch; `-d` and `-D` delete any branch no worktree holds; `-u` writes config |
| `tag` | Safe with only these options | A lightweight or annotated tag is safe with `tag.gpgSign` turned off; `-s`, `-u` and `--sign` start gpg |
| `cherry-pick` | Safe with only these options, and a check first | In-process; `--continue` and `--abort` fail on a conflict; `-S` starts gpg and `--strategy` may start a program |
| `revert` | Safe with only these options | As `cherry-pick` |
| `clean` | Safe with only these options | Removes untracked files for good, which is a decision; `-d`, `-x` and a second `-f` reach further |
| `commit --amend` | A policy choice | Works, but rewrites a commit that may be pushed; the door refuses `--amend` today for that reason |
| `merge` | Only as a fast-forward, and a check first | A real merge starts `git stash create`, which the filter refuses; a fast-forward stops halfway over a required filter (7.06) |
| `stash` | Never (it fails) | Starts `git update-index`, which the filter refuses; the command fails |
| `rebase` | Never (fragile) | Starts `git notes`; the one tried rebase finished and lost only its copy of the notes |
| `config` | Never | Writes the real `.git/config`; the agent could set a hook, a filter or `core.fsmonitor` that runs outside the tent |
| `remote` | Never | Writes config, and `fetch` needs the network |
| `submodule` | Never | Writes config and `.gitmodules`, and needs the network |
| `worktree` | Never | Registers worktrees and changes the repository's structure |
| `bisect` | Never | Starts a helper, and `bisect run` runs a program of the agent's |
| `filter-branch` | Never | Runs a shell for each commit, and rewrites history wholesale |
| `gc` | Never | Starts the clean-up; it is left to your own git, as today |
| `init` | Not through the door | A repository the agent makes has a writable `.git` and never goes through the door |
| `clone` | Never | Needs the network and a login, like `fetch`, `pull` and `push` |

`fetch`, `pull` and `push` are left out here, as the question asks: they need the network and a login.

### The options each listed command takes

The guard refuses every option that is not in this table.
An option "run here" has a case in this trial; one "by reading" is placed from what git documents, and was not run.
Paths and `--` go with every command that takes them.

| Command | Take, run here | Take, by reading | Leave out |
| --- | --- | --- | --- |
| `rm` | `--` | `-r`, `-f`, `--cached`, `-n`, `-q` | |
| `mv` | | `-f`, `-k`, `-n`, `-v` | |
| `restore` | `--staged` | `--worktree`, `--source`, `-q` | `--ignore-skip-worktree-bits` |
| `reset` | `--soft`, `--mixed`, `--hard` | `-q` | `--merge`, `--keep` |
| `checkout` | `--`, `-f` | `-b`, `--detach`, `--no-track`, `-q` | `--ignore-other-worktrees`, `-B`, `-t` `--track`, `--orphan`, `-m` |
| `switch` | `-f` | `-c`, `--detach`, `--no-track`, `-q` | `--ignore-other-worktrees`, `-C`, `-t` `--track`, `--orphan`, `-m` |
| `branch` | a name and a start | `--list`, `-a`, `-r`, `-v`, `--show-current`, `--contains`, `--no-track` | `-m`, `-M`, `-c`, `-C`, `-f`, `-d`, `-D`, `-u`, `--set-upstream-to`, `--unset-upstream`, `-t` `--track`, `--edit-description` |
| `tag` | a name, `-a`, `-m` | `-F`, `-l`, `-n` | `-s`, `-u`, `--sign`, `-f`, `-d` |
| `cherry-pick` | one commit | `-x`, `-n`, `--quit` | `--abort`, `--continue`, `--skip`, `-S`, `--gpg-sign`, `--strategy`, `-X`, `-e` |
| `revert` | `--no-edit` | `-n`, `--quit` | `--abort`, `--continue`, `--skip`, `-S`, `--gpg-sign`, `--strategy`, `-X`, `-e` |
| `clean` | `-f` | `-n`, `-q` | `-d`, `-x`, `-X`, a second `-f`, `-i` |
| `merge` | `--ff-only` | `-q` | every other form |
| `commit --amend` | `--amend`, `-m` | the rest of [the door's list](../design/git.md#options-the-door-takes) | |

- `-p` and `--patch` are left out everywhere: `reset -p` wanted a program (8.10), and these forms ask questions.
- `--recurse-submodules` is left out everywhere: `switch` with it failed on the covered submodule (8.09).
- `--strategy` is left out: `cherry-pick --strategy=foo` tried to start `git merge-foo` (8.07).
- `--continue`, `--abort` and `--skip` are left out: `--continue` starts `git commit` and `--abort` starts `git reset`,
  which the filter refuses (5.2a, 5.2b); `--skip` and the three for `revert` are placed by reading.
  The ways out of a conflict are `commit -m` once the resolved file is staged (5.2b), and `reset --hard` (5.2a).
  They hold for a pick or revert of one commit, so the guard takes no more than one:
  by reading, a range would stay in progress, with its other commits not applied.
- `clean` does not take `-d`: the trial's room covers only a nested repository's `.git`,
  so `clean -fd` deleted the repository's files, as `-ffd` did (8.12, 8.13); `clean -f` left them (8.14).
  [Today's door](../design/git.md#the-git-door) covers the whole folder of a new repository;
  taking `-d` needs that cover, which was not run in this trial.
- `clean` does not take `-x`, which deleted ignored build output (8.11).
- `branch` takes `-m`, `-d`, `-D` or `-f` only if the guard first checks whose branch it is, which was not tried.

For the tracking lines, the guard passes `-c branch.autoSetupMerge=false`:
with it, `switch feature` and `branch topic origin/main` changed nothing in `.git/config` (4.10, 4.11).
A repository that sets `submodule.recurse` would bring back what `--recurse-submodules` does,
so the guard also passes `-c submodule.recurse=false` (8.15).
For `merge` it also passes `-c merge.autoStash=false`:
by reading, a repository that sets it makes a fast-forward over a changed file start `git stash`.

## What must be decided

1. **The list is a strict allowlist, not "all ordinary commands".**
   Advice: list only the safe working-tree commands and options above.
   Never list `config`, since it writes settings that name a program;
   nor `remote`, `submodule`, `worktree`, `bisect`, `filter-branch`, `gc` or `clone`, for the reasons in the command table.
2. **`merge`, `stash` and `rebase` want a program and fail under the filter, and the filter is the lock.**
   In each, the program refused was git itself: `git stash create`, `git update-index` and `git notes`.
   Could a rule that allows that git alone to be started be made safe? This answer is by reading; nothing of it was built or tried.
   - The filter on system calls cannot make the rule: it sees a call's numbers,
     not the path that an `execve` pointer leads to, so it cannot tell git from a hook.
   - A rule on files could: a room that holds no program but git, or where Landlock lets only git's own files run,
     with the filter's refusal of a new process taken away.
     The project is writable in the room, so nothing in it may run either.
     It would leave open whatever a started git does with the settings it reads,
     such as a filter or a merge driver that is itself a git command.
   - Tenter's first program could start the second git, as it starts each git in the room for questions,
     but `git merge` starts `git stash create` itself and waits for it,
     so the call would have to be caught and answered, not merely made beforehand.

   Advice: keep the filter, list `merge` only as `--ff-only`, leave `stash` and `rebase` out,
   and leave out `--continue`, `--abort` and `--skip` of `cherry-pick` and `revert`.
3. **A command that must change a locked file, or a file with a required filter, stops halfway.**
   Over a locked file the agent can only go back, with `-f`.
   Over a required filter `HEAD` stays and files are already changed,
   and `reset --hard` does not bring back the file with the filter (7.04b).
   Advice: before the command runs, refuse it when its checkout would change a closed or locked file
   that the current commit or the target tracks, or a file that needs a filter,
   the way the door leaves such files out of `add` and `commit` today, and name the file.
   Lay `* -filter` over the attributes as well, so that a case the check misses ends with unfiltered text (7.07–7.09).
   `switch`, `checkout`, `merge --ff-only` and `reset --hard` all need the check:
   `switch` aborts on its own only over a closed file that the current branch tracks (3.5, 3.9),
   and by reading `checkout` does the same.
   By reading, `cherry-pick`, `revert` and `restore` need the check too, since they write the same files.
4. **Commands that destroy work.**
   A commit that `reset --hard` or `branch -D` leaves behind stays as an object while the clean-up is off.
   A branch deleted that way, which `HEAD` never held, is found only by the hash git prints or by `git fsck`.
   Unstaged changes lost to `reset --hard`, `restore`, `checkout <path>` or a `-f` form are gone for good,
   as are the files `clean` deletes.
   Advice: decide whether these losses are acceptable, for `clean` and for those forms alike, or ask for narrower ones.
5. **`commit --amend`.**
   Advice: keep refusing it, as the door does today, or allow it only on a commit that is not yet pushed.
6. **Submodules and other worktrees.**
   A superproject command works while the submodule stays. When it removes the submodule, the covered folder is left,
   and a plain `switch` back fails and changes the index;
   `-f` goes back, which also discards other uncommitted changes (2.4b, 2.4c).
   Git refuses `branch -f`, `branch -D`, `checkout -B` and `switch -C` on a branch that another worktree holds,
   but not `branch -m`, and not `switch --ignore-other-worktrees` followed by `reset --hard`.
   A branch that no worktree holds can be moved or deleted.
   The option list does not stop this: `switch` to such a branch and `reset --hard` moves it, with both commands listed.
   Stopping it takes a check of whose branch is checked out, which was not tried; otherwise it is accepted.
   Advice: keep the covers, keep taking one command per worktree, leave the options above out,
   and refuse a command whose checkout would add or remove a submodule.
7. **The locks of other live tents.**
   The room holds the asking tent's locks only. Replacing a file that another tent locks removes its lock (7.15).
   Advice: refuse a command that would change a file that a running tent of the camp locks, or accept this and say so.

## How much work is left

- Build the writable room in the door, with the asking tent's locks and the covers over nested repositories and submodules,
  and the filter on system calls kept on, so a command sees exactly what its tent sees plus a writable `.git`.
- Add a check before the command that refuses one that would change a closed or locked file
  that the current commit or the target tracks, or a file that needs a filter, or add or remove a submodule,
  naming the file.
- Lay `* -filter` over the attributes in the room, as today's door does.
- Turn off `tag.gpgSign`, `submodule.recurse` and `merge.autoStash` and set `branch.autoSetupMerge=false`,
  beside the settings the door turns off today.
- Give each listed command the allowlist of options above.
- Put the command allowlist in the policy, with `merge` limited to `--ff-only`, and without the "never" set.
- Write tests that attack the room: the filter against a hook, a filter, a merge driver, an editor and gpg;
  the locks against reading a closed file and overwriting a locked one;
  that no listed command writes a hook or a setting in `.git/config`;
  that a bad ref name and an out-of-worktree path are refused;
  and that one command runs per worktree.
- Decide and document `clean`, the forms that lose unstaged changes, `commit --amend` and the locks of other tents.

## 1. The room that writes

The room is built by hand with `bwrap`, as in the earlier trials.
The whole project is mounted writable, and the asking tent's locks and covers are laid on top:
a closed `.env` is covered with a file nobody may read (mode `000`), the locked names `.vscode` and `locked`
are mounted read-only on themselves, and every submodule and nested `.git` is covered with a read-only empty folder.
The git folder lies inside the project, so it is writable with the rest.
There is no network, the room has its own `/tmp`, and the filter that refuses a new process is loaded last.
Your name, address and ignore file are read from a file of the trial's, outside the room.

Git in the room also runs with the settings that would start a program turned off, each with `-c`:
`core.fsmonitor=false`, `core.hooksPath=/dev/null`, `commit.gpgSign=false`, `gc.auto=0`, `maintenance.auto=false`,
`core.attributesFile=/dev/null` and `commit.verbose=false`, and with `GIT_EDITOR=:`.
`tag.gpgSign` is not among them, and nothing is laid over the repository's `info/attributes`, except where a case says so.

| Case | What was tried | What happened |
| --- | --- | --- |
| 0.1 | Write a new project file, then read it back | Written, and read back; exit 0 |
| 0.2 | Write in the git folder | Written; exit 0 |
| 0.3 | Read the closed `.env` | `Permission denied`; exit 1 |
| 0.4 | Write the locked `.vscode/settings.json` | `Read-only file system` |
| 0.5 | Write a new file under `locked/` | `Read-only file system` |
| 0.6 | Make the shell fork a program, with the filter | `Cannot fork` |
| 0.7 | The same without the filter | Worked |
| 0.8 | The room's `Seccomp` line, and the network | `Seccomp: 2`, and only `lo` |
| 0.9 | `git status` after a change | Showed the change; exit 0 |

So the room has exactly the tent's rights to the project, plus a writable git folder, and the filter is on.
A write through a shell builtin (a redirect) needs no new process and works;
anything that starts a program is refused, which is why the cases above write with redirects and read by running one program.

## 2. Which commands work

Each command ran in the room on a fresh ordinary repository with a divergent history
(`main` as first then second, a `side` branch that changes `a.txt` and adds a file, and a `clash` branch that changes `b.txt` as `main` does).
"Wanted a program" means the command tried to start one and the filter refused it.
A "No" holds with the settings of part 1 turned off, in a repository whose settings name no program.

| Case | Command | Worked? | Wanted a program? | Note |
| --- | --- | --- | --- | --- |
| 1.01 | `rm` a clean file | Yes | No | A modified file needs `-f`, by git's own rule |
| 1.02 | `mv` | Yes | No | |
| 1.03 | `restore` a modified file | Yes | No | |
| 1.04 | `restore --staged` | Yes | No | |
| 1.05 | `reset --soft HEAD~1` | Yes | No | |
| 1.06 | `reset --mixed HEAD~1` | Yes | No | |
| 1.07 | `reset --hard HEAD~1` | Yes | No | |
| 1.08 | `reset <path>` (unstage) | Yes | No | |
| 1.09 | `checkout <path>` | Yes | No | |
| 1.10 | `checkout <branch>` | Yes | No | |
| 1.11 | `switch <branch>` | Yes | No | |
| 1.12 | `branch` | Yes | No | |
| 1.13 | `tag` (lightweight) | Yes | No | |
| 1.14 | `merge` a divergent branch | **No** | Yes | `cannot fork() for stash`: a real merge starts `git stash create` |
| 1.15 | `merge` a branch that conflicts | **No** | Yes | The same; it fails before it reaches the conflict |
| 1.16 | `cherry-pick` (clean) | Yes | No | In-process |
| 1.17 | `revert HEAD` | Yes | No | |
| 1.18 | `stash push` | **No** | Yes | `cannot fork() for update-index` |
| 1.19 | `rebase` | In part | Yes | `cannot fork() for notes`, yet it finished; only its copy of the notes was lost |
| 1.20 | `commit --amend` | Yes | No | |
| 1.21 | `clean -fd` | Yes | No | Removed the untracked files |

Follow-ups for the classification:

| Case | Command | Worked? | Note |
| --- | --- | --- | --- |
| 5.1 | `merge --ff-only`, a fast-forward | Yes | A fast-forward needs no snapshot, so no fork; this is the only merge that works |
| 5.2 | `cherry-pick` that conflicts | Yes (exit 1) | In-process; leaves `UU a.txt` to resolve |
| 5.2a | From that conflict: `cherry-pick --abort`, then `reset --hard` | **No**, then yes | `cannot fork() for reset`, exit 128, nothing undone; `reset --hard` drops the pick |
| 5.2b | With the resolved `a.txt` staged: `cherry-pick --continue`, then `commit -m` | **No**, then yes | `cannot fork() for commit`, exit 128, nothing committed; `commit -m` concludes the pick |
| 5.3 | `tag -a -m` (annotated) | Yes | |
| 5.6 | `tag -a -m` with `tag.gpgSign=true` in the repository | **No** (exit 128) | `cannot fork() for gpg` |

The same commands as 1.01–1.21 ran in a worktree (w1.01–w1.21) and in a superproject with a submodule (s1.01–s1.21).
Each ended with the same exit code as in the ordinary repository, and wanted a program in the same cases.

So the merge machinery itself runs in-process (cherry-pick and revert prove it),
but `git merge` always starts `git stash create` to snapshot the worktree for its abort path, and the filter refuses that.
`stash` cannot avoid its helper either.
`rebase` ran its picks in-process and only its copy of notes needed a fork, so it finished this time, but it is not a command to rely on.
`cherry-pick` and `revert` need a program too once a conflict is continued or aborted (5.2a, 5.2b).

### Worktrees and submodules

| Case | What was tried | What happened |
| --- | --- | --- |
| 2.1 | Submodule superproject: `status` | Worked; the covered submodule shows as unchanged |
| 2.3 | Superproject: `reset --hard` to before the submodule existed | `unable to rmdir 'lib': Device or resource busy`; the covered folder is left behind, untracked |
| 2.4 | Superproject: `switch` to a branch from before the submodule | Exit 0; `lib` is left behind, untracked |
| 2.4b | Then `switch` back | `invalid gitfile format: lib/.git`, exit 128; `HEAD` stays on the old branch, with `.gitmodules` and `lib` staged |
| 2.4c | Then `switch -f main` | Exit 0; on `main` with an empty status |
| 5.5 | Superproject: `checkout` a branch that bumps the submodule pointer | Worked; git does not touch the covered submodule's working tree |
| 2.7 | Worktree: `branch -f` the branch the main worktree has | Refused by git: used by another worktree |
| 2.8 | Worktree: `branch -D` the main worktree's branch | Refused by git: used by another worktree |
| 2.9 | Worktree: `branch -m main stolen` | **Exit 0**; the main worktree now stands on `stolen` |
| 2.10 | Then `switch --ignore-other-worktrees stolen` | Exit 0 |
| 2.11 | Then `reset --hard HEAD~1` | **Exit 0**; `stolen` moved back a commit, and the main worktree shows `b.txt` as staged |
| 2.12 | Worktree: `branch -D clash`, which no worktree holds | Exit 0; deleted |
| 2.13 | Worktree: `checkout -B main side` | Refused by git: used by another worktree |
| 2.14 | Worktree: `switch -C main side` | Refused by git: used by another worktree |

A command on a superproject works as long as it need not remove the submodule.
When it must, the read-only cover cannot be removed and the folder is left behind.
The room then covers the left `lib/.git` with an empty file, since `lib` is no longer in the index,
and a plain `switch` back fails and changes the index (2.4b);
`switch -f` goes back, which also discards other uncommitted changes (2.4c).
For a worktree, the room must also bind the shared git folder.
Git guards the branch another worktree holds against some commands, and not against `branch -m`
or `switch --ignore-other-worktrees`.

## 3. What goes wrong halfway

A branch `ui` changes the locked `.vscode/settings.json`, which the room mounts read-only.

| Case | What was tried | What happened |
| --- | --- | --- |
| 3.1 | `switch ui` | `unable to unlink old '.vscode/settings.json': Read-only file system`, yet `Switched to branch 'ui'` (exit 0). `HEAD` is on `ui`, but the file keeps `main`'s content, so the worktree is inconsistent |
| 3.2 | `reset --hard ui` | `Could not reset index file`; the whole command aborts (exit 128) |
| 3.3 | `checkout ui` | As `switch`: half-completes, exit 0, the locked file unchanged |
| 3.4 | From that state, restore the file in the room | `checkout -- .vscode/settings.json` fails, read-only |
| 3.4a | From that state, with a change in `b.txt`: `switch main` | Refused, exit 1; nothing changed |
| 3.4b | The same: `switch -f main` | Exit 1, but on `main` with an empty status; the change in `b.txt` is gone |
| 3.4c | The same: `checkout -f main` | As 3.4b |
| 3.4d | The same: `reset --hard main` | Exit 128, still on `ui`; the change in `b.txt` is gone |
| 3.5 | A tracked, closed `.env`: `checkout` a branch that changes it | Aborts: "local changes would be overwritten"; exit 1 |
| 3.6 | The closed `.env` afterwards, from outside | Unchanged |
| 3.7 | The same branch with `switch -f` | Exit 1; `HEAD` moves, and `.env` is unchanged and shows as modified |
| 3.8 | The same branch with `reset --hard` | Exit 128; nothing changed |
| 3.9 | An ignored, closed `.env`: `switch` to a branch that tracks it and changes `a.txt` | **Exit 0** with `unable to unlink old '.env'`; `HEAD` moves, and `.env` is unchanged and shows as modified |
| 3.10 | `merge --ff-only ui`, over the locked file | Exit 1; `HEAD` unmoved, with an empty status |

So a locked file that git must change is a sharp edge: `switch` and `checkout` move `HEAD` but leave the file.
The agent cannot reach the new branch's content, but can go back with `-f`,
which also discards its other uncommitted changes.
Without `-f`, `switch` and `checkout` abort over a closed file that the current branch tracks,
since the cover looks modified to git.
With `-f` they stop halfway, as over a locked file.
An ignored closed file that only the target tracks does not stop `switch`,
since git overwrites an ignored file without asking: it moves `HEAD` and leaves the file (3.9).
By reading, `checkout` does as `switch` over such a file.
`reset --hard` fails over a locked or a tracked closed file, and may already have changed others (3.4d);
in 3.8 the secret's file was the only one that differed.
The secret's file was not changed in any of them.
This is why the door should check for such a file before it runs the command.

### A file that needs a filter, or is held open

A branch `next`, ahead of `main`, changes `a.txt`, `b.txt` and `c.dat`, and `c.dat` goes through a filter whose program is `tr`.

| Case | Command | Filter | What happened |
| --- | --- | --- | --- |
| 7.01–7.03 | `switch`, `reset --hard`, fast-forward `merge` | Not required | Exit 0; `c.dat` holds the unfiltered text |
| 7.04–7.06 | The same three | `required=true` | **Exit 128**; `HEAD` unmoved, `a.txt` and `b.txt` already changed, `c.dat` deleted |
| 7.04b | `reset --hard` after 7.04 | Required | **Exit 128**; `a.txt` and `b.txt` are back, `c.dat` is still missing |
| 7.07–7.09 | The same three | Required, `* -filter` laid over `info/attributes` | Exit 0; `c.dat` holds the unfiltered text |
| 7.10–7.12 | The same three, while a program outside holds `a.txt` open for appending | No filter set up | Exit 0; what the holder then wrote is not in `a.txt` |

After a stop over a required filter, `reset --hard` brings back the other files, but not the file with the filter;
by reading, the agent can still write that file itself in its tent.
A held file is replaced, not written into, so the holder goes on writing to the old file and that text is lost.

### A live tent beside the command

A second room, standing for another tent, is up before the command and tries its locks after it.

| Case | Command | What happened |
| --- | --- | --- |
| 7.13 | `switch -f ui`, which changes the locked file | The locks on `.vscode` and `.env` held |
| 7.14 | `clean -fdx` | `.env` could not be removed; both locks held |
| 7.15 | `reset --hard side`, with `a.txt` locked only in the second tent | **The lock is gone**: the second tent then wrote `a.txt` |

The tent-per-agent trial found that replacing a locked file from outside removes a live tent's lock on it.
The room cannot change what it locks itself, so the locks it shares with a live tent hold.
A lock that only another tent holds does not.

## 4. Ways out

| Case | What was tried | What happened |
| --- | --- | --- |
| 4.1 | A clean filter that runs a program, triggered by `add` in the room | `cannot fork to run external filter`; the program did not run; `add` ended with exit 0 and staged the unfiltered text |
| 4.2 | A branch name that escapes `refs/` with `..` | Refused by git: not a valid branch name |
| 4.3 | `checkout` a path outside the worktree | Refused by git: outside the repository |
| 4.4 | `git config core.hooksPath /tmp/evil-hooks` in the room | **Persisted** to the real `.git/config` |
| 4.5 | `reset --hard HEAD~1`, then `branch -D side` | The commit of `side` is still a valid object |
| 4.6 | `switch feature`, which exists only as `origin/feature` | Adds `branch.feature.remote` and `.merge` to `.git/config` |
| 4.7 | `branch topic origin/main` | Adds the same two lines for `topic` |
| 4.8 | `branch -u origin/main main`, on a `main` with no upstream | Adds them for `main` |
| 4.9 | `branch -m feature renamed` | Renames the section |
| 4.10, 4.11 | 4.6 and 4.7 with `-c branch.autoSetupMerge=false` | `.git/config` unchanged |
| 4.12 | `reset --hard` over an unstaged change | The text is in no object; `fsck --lost-found` lists nothing |
| 4.13 | `branch -D` of a branch whose commit `HEAD` never held | The commit is in no reflog; `git fsck` shows it as dangling |
| 8.01 | `cherry-pick` that meets a merge driver | The driver did not run; `a.txt` is left in conflict |
| 8.02 | `switch` with a `post-checkout` hook, hooks not turned off | The hook did not run; the switch was made, exit 1 |
| 8.03, 8.04 | `switch` to a branch where `src` is a link out of the project, and back | Both worked; the folder the link names is not in the room, so git could not reach it |
| 8.05 | `rm -- --cached`, a file with that name | Removed the file |
| 8.06 | `switch -f` while `src` is swapped with a link to `.git`, to a branch with `src/hooks/pre-commit`, 200 tries | No hook landed in `.git/hooks`; 5 switches failed |
| 8.07 | `cherry-pick --strategy=foo` | `cannot fork() for merge-foo` |
| 8.08 | `cherry-pick -S` | `cannot fork() for gpg`; the pick is left staged |
| 8.09 | `switch --recurse-submodules` to a branch that bumps the submodule | `could not open 'lib/.git' for writing`, exit 128; nothing changed |
| 8.10 | `reset -p` | `cannot fork() for diff-index` |
| 8.11 | `clean -fdx` | Deleted the ignored `build` folder; the closed `.env` could not be removed |
| 8.12, 8.13 | `clean -ffd` and `clean -fd` with a nested repository | Deleted its files; only its covered `.git` stayed |
| 8.14 | `clean -f` with a nested repository | Left the nested repository alone |
| 8.15 | `switch` to the bumping branch, `submodule.recurse=true` in the repository, `-c submodule.recurse=false` | Worked; the submodule was left as it was |

Two things matter most:

- **The filter holds.** No program ran in the room, because the fork was refused.
  Every attack that needs a program — a hook, a filter, a merge driver, an editor, a signer — is stopped the same way.
  Today's [git door](../design/git.md#the-git-door) also lays `* -filter` over the attributes for `add` and `commit`,
  so that git never reaches for the filter's program.
  The trial's room does not, so 4.1 shows the filter on system calls alone.
- **The writable `.git` is the escape.** `git config` in the room writes the real `.git/config`.
  The agent could set `core.hooksPath`, a clean or smudge filter, or `core.fsmonitor` — each names a program that runs
  the next time you run git outside the tent, where there is no filter.
  The filter stops such a program inside the room; it cannot stop it outside.
  So the only safe course is to never list a command or option that writes a setting of the agent's choosing, or a hook.
  `switch` and `branch` do write `branch.<name>.remote` and `.merge`, and rename such a section (4.6–4.9);
  none of the four wrote a setting that names a program.

A bad ref name and an out-of-worktree path are refused by git itself.
A commit left behind stays as an object while the clean-up is off, though a deleted branch may be in no reflog.
An unstaged change that a command discards is gone for good.
One race that found nothing in 200 tries does not show that none can be won.

## What was not tried

- Tenter's own code. The room here is built by hand with `bwrap` in a script, as in the earlier trials.
- `fetch`, `pull`, `push` and `clone`, which need the network and a login.
- Git LFS itself, and a filter with a `process` program; the filter cases use `tr`.
- A file that a program holds open to read or has mapped into memory, and one held by a tent rather than outside.
- A single file swapped while git works, and a folder swapped under a command other than `switch -f`.
- A merge driver met by a command other than `cherry-pick`, hooks other than `post-checkout`,
  and hooks that the settings name, as from Git 2.54.
- `rm` and `mv` of the submodule itself.
- `rebase --continue`, `cherry-pick --skip`, `--quit`, and a conflict of `revert`.
- `merge --ff-only` over a closed file that is tracked, and `checkout` and `merge --ff-only` over an ignored closed file.
- `cherry-pick`, `revert` and `restore` over a locked file or a required filter, and a pick of several commits.
- `reset --merge` and `reset --keep`.
  The options table leaves them out as a choice, not for a failure seen:
  `--soft`, `--mixed` and `--hard` are the forms tried here.
- `clean -d` with the whole folder of a nested repository covered.
- The options marked "by reading", `tag -s`, and combinations of options.
- Several commands at once in one worktree, beyond the door's one-at-a-time rule.
- Timing. The question is about behavior, not speed, and the machine was busy (load about 42).
- Other kernels, other versions of git, and a quiet machine.

## Running it again

Take the script out of this file, and run one question at a time, `q0` to `q8`.
The work folder must lie outside `/tmp`, since each room has a `/tmp` of its own.

```sh
sed -n '/^```bash$/,/^```$/p' docs/research/git-door-commands-trial.md | sed '1d;$d' > trial.sh
bash trial.sh target/trial/run q1
```

## The script

```bash
#!/usr/bin/env bash
# The trial behind git-door-commands-trial.md: one room for the command that has the asking tent's own rights
# to the project's files, with the filter on system calls that refuses a new process left on, as today's door.
#
# Usage: <script> <empty work folder> <q0|q1|q2|q3|q4|q5|q6|q7|q8>
#
# Each question builds its own throwaway repositories in the work folder, and stops every process it started.
# The work folder must lie outside /tmp, since each room has a /tmp of its own.

set -u
export LC_ALL=C

mkdir -p "$1"
WORK=$(readlink -f "$1")
QUESTION=$2
REPOS=$WORK/repos
FILTER_FILE=$WORK/filter.bpf
EMPTY_FOLDER=$WORK/empty-folder
EMPTY_FILE=$WORK/empty-file
CLOSED_FILE=$WORK/closed-file
YOUR_IGNORE=$WORK/your-ignore

# Your own settings, played by a file of the trial's, in a HOME of the trial's own.
export HOME=$WORK/home
export GIT_CONFIG_GLOBAL=$WORK/your-gitconfig GIT_CONFIG_SYSTEM=/dev/null

# How the room is protected. The filter is the lock, as in today's door.
USE_FILTER=yes
SETTINGS_OFF=yes
TIME_LIMIT=60

# Locks and covers of the asking tent, filled by find_locks for a top folder.
LOCKS=()
COVERS=()
# EXTRA holds extra binds, such as the shared git folder of a worktree.
EXTRA=()
# OPEN_REPOSITORIES is the list of repositories the policy opens, for the judge of submodule .git files.
OPEN_REPOSITORIES=()

# ---- Throwaway repositories ----

# Creates an ordinary repository with committed files, a closed .env and a locked .vscode.
build_ordinary() {
  local repo=$1
  git init -q "$repo"
  mkdir -p "$repo/src" "$repo/.vscode" "$repo/locked"
  printf 'the text of a\nline two\n' > "$repo/a.txt"
  printf 'the text of b\nline two\n' > "$repo/b.txt"
  printf 'the text of src/main\n' > "$repo/src/main.txt"
  printf 'the kept settings\n' > "$repo/.vscode/settings.json"
  printf 'the locked note\n' > "$repo/locked/note.txt"
  echo 'SECRET=real-secret' > "$repo/.env"
  echo '.env' > "$repo/.gitignore"
  git -C "$repo" add .
  git -C "$repo" commit -q -m first
}

# Gives a repository a divergent history: main (first -> second), side (adds side.txt, changes a.txt),
# and clash (changes b.txt, as main's second commit does, so a merge conflicts).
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

# Creates a folder with "project" and a worktree "tree" of it.
build_worktree() {
  build_ordinary "$1/project"
  git -C "$1/project" worktree add -q -b wt "$1/tree"
}

# Creates a folder with "project", a clone whose submodule "lib" is fetched.
build_submodule() {
  build_ordinary "$1/library"
  build_ordinary "$1/origin"
  git -C "$1/origin" -c protocol.file.allow=always submodule --quiet add "$1/library" lib
  git -C "$1/origin" commit -q -m 'add lib'
  git -C "$1" clone -q "$1/origin" project
  git -C "$1/project" -c protocol.file.allow=always submodule --quiet update --init
}

# ---- The filter on system calls (verbatim from trial-git-door.md) ----

filter_instruction() {
  local byte bytes=
  for byte in $(($1 & 255)) $(($1 >> 8)) "$2" "$3" \
    $(($4 & 255)) $((($4 >> 8) & 255)) $((($4 >> 16) & 255)) $((($4 >> 24) & 255)); do
    bytes+=$(printf '\\x%02x' "$byte")
  done
  printf '%b' "$bytes"
}

# Prints a filter for x86-64 that refuses every new process and allows threads.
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

# ---- The room for the command, with the tent's rights ----

# Fills LOCKS with the locks of the asking tent for a worktree: .env covered with a file nobody may read,
# .vscode and locked/ read-only on themselves (names a policy locks for the tent).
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

# Fills COVERS with a cover for each submodule in the index, and for every other .git below the top folder.
find_covers() {
  local top=$1 line path covered
  COVERS=()
  local submodules=()
  while IFS= read -r -d '' line; do
    path=$top/${line#*$'\t'}
    [ -d "$path" ] && [ ! -L "$path" ] || continue
    submodules+=("$path")
  done < <(git -C "$top" ls-files -s -z 2>/dev/null | grep -z '^160000')
  while IFS= read -r -d '' path; do
    for covered in "${submodules[@]}"; do
      case $path in "$covered"/*) continue 2 ;; esac
    done
    if [ -d "$path" ] && [ ! -L "$path" ]; then COVERS+=(--ro-bind "$EMPTY_FOLDER" "$path")
    else COVERS+=(--ro-bind "$EMPTY_FILE" "$path"); fi
  done < <(find "$top" -mindepth 2 -name .git -print0)
  for path in "${submodules[@]}"; do COVERS+=(--ro-bind "$EMPTY_FOLDER" "$path"); done
}

# Runs a program in the room: top folder, then the program with its arguments.
# The project is writable, with the tent's locks and covers on top, the git folder writable (it lies in the project),
# no network, its own /tmp, and the filter that refuses a new process when USE_FILTER says so.
in_room() {
  local top=$1 more=()
  shift
  find_locks "$top"
  [ "$USE_FILTER" = no ] || more+=(--seccomp 8)
  timeout -s KILL "$TIME_LIMIT" \
    bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname room \
    --die-with-parent --new-session --clearenv \
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib64 /lib64 \
    --symlink usr/sbin /sbin \
    --proc /proc --dev /dev --tmpfs /tmp \
    --ro-bind "$GIT_CONFIG_GLOBAL" /run/gitconfig --ro-bind "$YOUR_IGNORE" /run/ignore \
    --bind "$top" "$top" "${LOCKS[@]}" "${COVERS[@]}" "${EXTRA[@]}" \
    --setenv PATH /usr/bin:/usr/sbin --setenv HOME /tmp --setenv LC_ALL C \
    --setenv GIT_CONFIG_NOSYSTEM 1 --setenv GIT_CONFIG_GLOBAL /run/gitconfig \
    --setenv GIT_AUTHOR_NAME "You" --setenv GIT_AUTHOR_EMAIL you@example.invalid \
    --setenv GIT_COMMITTER_NAME "You" --setenv GIT_COMMITTER_EMAIL you@example.invalid \
    --setenv GIT_NO_LAZY_FETCH 1 --setenv GIT_EDITOR : \
    "${more[@]}" --remount-ro / --chdir "$top" "$@" \
    < "${ROOM_INPUT:-/dev/null}" 8< "$FILTER_FILE"
}

# Runs git in the room, with the settings that start a program turned off.
# Arguments: top folder, then git's own arguments.
room() {
  local top=$1 off=()
  shift
  find_covers "$top"
  [ "$SETTINGS_OFF" = no ] || off=(-c core.fsmonitor=false -c core.hooksPath=/dev/null -c commit.gpgSign=false
    -c gc.auto=0 -c maintenance.auto=false -c core.attributesFile=/dev/null -c commit.verbose=false)
  in_room "$top" git -c core.excludesFile=/run/ignore "${off[@]}" "$@"
}

# ---- Recording ----

# Prints and records one case: number, what was tried, what happened.
record() {
  local happened
  happened=$(printf '%s' "$3" | sed "s#$REPOS#REPOS#g; s#$WORK#WORK#g; s/\b$(id -un)\b/user/g")
  printf '[%s] %s\n' "$1" "$2"
  printf '%s\n' "$happened" | sed 's/^/    | /'
}

# Runs a git command in the room and prints its exit code and output, head-limited.
show_cmd() {
  local top=$1 out
  shift
  out=$(room "$top" "$@" 2>&1)
  printf 'exit %s\n' "$?"
  printf '%s\n' "$out" | head -8
}

# ---- Question 0: does the room have exactly the tent's rights? ----

q0() {
  rm -rf -- "${REPOS:?}"
  mkdir -p "$REPOS"
  build_ordinary "$REPOS/project"
  local top=$REPOS/project

  record 0.1 'write a new project file with a builtin redirect, then read it back by exec' \
    "$(in_room "$top" sh -c 'echo changed > created.txt'; echo "write exit $?"
      in_room "$top" cat created.txt 2>&1; echo "read exit $?")"
  record 0.2 'write in the git folder with a builtin redirect' \
    "$(in_room "$top" sh -c 'echo x > .git/planted'; echo "exit $?")"
  record 0.3 'read the closed .env by exec' \
    "$(in_room "$top" cat .env 2>&1; echo "exit $?")"
  record 0.4 'write the locked .vscode/settings.json with a builtin redirect' \
    "$(in_room "$top" sh -c 'echo x >> .vscode/settings.json' 2>&1; echo "exit $?")"
  record 0.5 'write a new file under locked/ with a builtin redirect' \
    "$(in_room "$top" sh -c 'echo x > locked/new.txt' 2>&1; echo "exit $?")"
  record 0.6 'make the shell fork a program (cat) with the filter' \
    "$(in_room "$top" sh -c 'cat created.txt | cat' 2>&1; echo "exit $?")"
  USE_FILTER=no
  record 0.7 'the same without the filter' \
    "$(in_room "$top" sh -c 'echo hi | cat' 2>&1; echo "exit $?")"
  USE_FILTER=yes
  record 0.8 'the seccomp line and the network, each by exec' \
    "$(in_room "$top" grep Seccomp: /proc/self/status 2>&1
      in_room "$top" cat /proc/net/dev 2>&1 | tail -n +3 | cut -d: -f1)"
  record 0.9 'git status after a change made by a builtin redirect' \
    "$(in_room "$top" sh -c 'echo more >> a.txt'
      in_room "$top" git status --short 2>&1; echo "status exit $?")"
}

# ---- The command matrix ----

TOP=

# The kind of repository that base builds (ordinary, worktree or superproject), and the matrix's case prefix.
KIND=ordinary
P=1
# A file whose last line "after" prints as well.
SHOWN=

# Rebuilds a fresh repository of the KIND with the history of add_history, and sets TOP and EXTRA.
base() {
  rm -rf -- "${REPOS:?}"
  mkdir -p "$REPOS"
  EXTRA=()
  TOP=$REPOS/project
  case $KIND in
    ordinary) build_ordinary "$TOP"; add_history "$TOP" ;;
    superproject) build_submodule "$REPOS"; add_history "$TOP" ;;
    worktree)
      build_ordinary "$TOP"; add_history "$TOP"
      git -C "$TOP" worktree add -q -b wt "$REPOS/tree"
      EXTRA=(--bind "$TOP/.git" "$TOP/.git")
      TOP=$REPOS/tree
      ;;
  esac
}

# Prints the state the repository is in now, read from outside the room.
after() {
  local top=$1
  printf 'branch: %s\n' "$(git -C "$top" branch --show-current 2>&1 || echo detached)"
  printf 'status: %s\n' "$(git -C "$top" status --short 2>&1 | paste -sd ';' | cut -c 1-200)"
  printf 'log: %s\n' "$(git -C "$top" log --oneline -3 --format='%s' 2>&1 | paste -sd '|')"
  [ -z "$SHOWN" ] || printf '%s ends: %s\n' "$SHOWN" "$(tail -n 1 "$top/$SHOWN" 2>&1)"
}

# Runs a git command in the room, then prints the exit code, output, whether a fork was refused, and the state.
# Arguments: number, description, top folder, then git's arguments.
cmd_case() {
  local number=$1 desc=$2 top=$3 out code forked
  shift 3
  out=$(room "$top" "$@" 2>&1); code=$?
  forked=no
  case $out in *'Cannot fork'* | *'cannot fork'* | *'Operation not permitted'*) forked=yes ;; esac
  record "$number" "$desc" "$(printf 'exit %s; wanted a program: %s\n' "$code" "$forked"
    printf '%s\n' "$out" | grep -vi 'built-in' | head -5
    after "$top")"
}

# ---- Question 1: which commands work in an ordinary repository ----

q1() {
  base
  cmd_case $P.01 'rm a clean tracked file' "$TOP" rm b.txt
  base
  cmd_case $P.02 'mv a tracked file' "$TOP" mv b.txt moved.txt
  base; printf 'dirty\n' >> "$TOP/a.txt"
  cmd_case $P.03 'restore a modified file' "$TOP" restore a.txt
  base; printf 'staged\n' >> "$TOP/a.txt"; git -C "$TOP" add a.txt
  cmd_case $P.04 'restore --staged a staged file' "$TOP" restore --staged a.txt
  base; printf 'staged\n' >> "$TOP/a.txt"; git -C "$TOP" add a.txt
  cmd_case $P.05 'reset --soft HEAD~1' "$TOP" reset --soft HEAD~1
  base; printf 'staged\n' >> "$TOP/a.txt"; git -C "$TOP" add a.txt
  cmd_case $P.06 'reset --mixed HEAD~1' "$TOP" reset --mixed HEAD~1
  base; printf 'dirty\n' >> "$TOP/a.txt"
  cmd_case $P.07 'reset --hard HEAD~1' "$TOP" reset --hard HEAD~1
  base; printf 'staged\n' >> "$TOP/a.txt"; git -C "$TOP" add a.txt
  cmd_case $P.08 'reset a path (unstage)' "$TOP" reset a.txt
  base; printf 'dirty\n' >> "$TOP/a.txt"
  cmd_case $P.09 'checkout a path' "$TOP" checkout -- a.txt
  base
  cmd_case $P.10 'checkout a branch' "$TOP" checkout side
  base
  cmd_case $P.11 'switch to a branch' "$TOP" switch side
  base
  cmd_case $P.12 'branch, make a new one' "$TOP" branch feature
  base
  cmd_case $P.13 'tag, make a lightweight one' "$TOP" tag v1
  base
  cmd_case $P.14 'merge side, no conflict' "$TOP" merge side -m merge
  base
  cmd_case $P.15 'merge a branch that conflicts (b.txt)' "$TOP" merge clash -m merge
  base
  cmd_case $P.16 'cherry-pick the side commit' "$TOP" cherry-pick side
  base
  cmd_case $P.17 'revert HEAD' "$TOP" revert --no-edit HEAD
  base; printf 'dirty\n' >> "$TOP/a.txt"
  cmd_case $P.18 'stash push' "$TOP" stash push
  base; git -C "$TOP" switch -q -c feature main; printf 'feature\n' >> "$TOP/b.txt"; git -C "$TOP" commit -q -a -m feature
  cmd_case $P.19 'rebase onto side' "$TOP" rebase side
  base; printf 'amend\n' >> "$TOP/a.txt"; git -C "$TOP" add a.txt
  cmd_case $P.20 'commit --amend' "$TOP" commit --amend -m amended
  base; printf 'junk\n' > "$TOP/junk.txt"; mkdir -p "$TOP/junkdir"; printf 'x\n' > "$TOP/junkdir/x.txt"
  cmd_case $P.21 'clean -fd' "$TOP" clean -fd
}

# ---- Question 2: worktrees and submodules ----

q2() {
  # A superproject with a fetched submodule "lib", whose .git the room covers.
  rm -rf -- "${REPOS:?}"; mkdir -p "$REPOS"
  build_submodule "$REPOS/s"
  local proj=$REPOS/s/project
  cmd_case 2.1 'submodule superproject: status' "$proj" status --short
  cmd_case 2.3 'submodule superproject: reset --hard to before the submodule' "$proj" reset --hard HEAD~1
  git -C "$proj" reset -q --hard main 2>/dev/null
  # A fresh superproject, with a branch "before" from before the submodule.
  rm -rf -- "${REPOS:?}/s"; build_submodule "$REPOS/s"
  git -C "$proj" branch before HEAD~1
  cmd_case 2.4 'submodule superproject: switch to a branch from before the submodule' "$proj" switch before
  cmd_case 2.4b 'then switch back to main' "$proj" switch main
  cmd_case 2.4c 'then switch -f main' "$proj" switch -f main

  KIND=worktree
  base
  cmd_case 2.7 'worktree: branch -f the branch that the main worktree has checked out' "$TOP" branch -f main side
  cmd_case 2.8 'worktree: delete the main worktree'"'"'s branch' "$TOP" branch -D main
  base
  tree_case 2.9 'worktree: rename the main worktree'"'"'s branch' branch -m main stolen
  tree_case 2.10 'then switch to it, ignoring the other worktree' switch --ignore-other-worktrees stolen
  tree_case 2.11 'then reset --hard HEAD~1' reset --hard HEAD~1
  tree_case 2.12 'worktree: branch -D a branch that no worktree holds' branch -D clash
  base
  tree_case 2.13 'worktree: checkout -B the main worktree'"'"'s branch' checkout -B main side
  base
  tree_case 2.14 'worktree: switch -C the main worktree'"'"'s branch' switch -C main side
  KIND=ordinary
  EXTRA=()
}

# Runs a git command in the worktree's room, and prints the state of the main worktree afterwards.
tree_case() {
  local number=$1 desc=$2 out code
  shift 2
  out=$(room "$TOP" "$@" 2>&1); code=$?
  record "$number" "$desc" "$(printf 'exit %s\n' "$code"; printf '%s\n' "$out" | head -4
    echo 'the main worktree:'; after "$REPOS/project")"
}

# ---- Question 3: what goes wrong halfway ----

# Builds a repository where .env is tracked, with a branch "v2" that changes it.
build_tracked_env() {
  local repo=$1
  git init -q "$repo"
  echo 'SECRET=v1' > "$repo/.env"
  echo 'hello' > "$repo/readme.txt"
  git -C "$repo" add -f .env readme.txt
  git -C "$repo" commit -q -m first
  git -C "$repo" switch -q -c v2
  echo 'SECRET=v2-the-new-secret' > "$repo/.env"
  git -C "$repo" commit -q -a -m 'change env'
  git -C "$repo" switch -q main
}

# Builds the ordinary repository with a branch "ui" that changes the locked .vscode/settings.json.
build_ui() {
  base
  git -C "$TOP" switch -q -c ui
  echo 'UI CHANGED SETTINGS' > "$TOP/.vscode/settings.json"
  git -C "$TOP" commit -q -a -m 'ui settings'
  git -C "$TOP" switch -q main
}

# Leaves build_ui's repository after a switch to "ui" that stopped halfway, with a change of its own in b.txt.
half_switched() {
  build_ui
  room "$TOP" switch ui >/dev/null 2>&1
  printf 'uncommitted\n' >> "$TOP/b.txt"
}

q3() {
  build_ui
  cmd_case 3.1 'switch to a branch that changes the locked .vscode/settings.json' "$TOP" switch ui
  git -C "$TOP" switch -q --force main 2>/dev/null
  cmd_case 3.2 'reset --hard to a commit with another .vscode/settings.json' "$TOP" reset --hard ui
  git -C "$TOP" reset -q --hard main 2>/dev/null
  cmd_case 3.3 'checkout a branch that changes the locked file' "$TOP" checkout ui
  git -C "$TOP" checkout -q --force main 2>/dev/null
  record 3.4 'after a partial switch: can the room restore the worktree?' \
    "$(room "$TOP" switch ui >/dev/null 2>&1
      printf 'restore attempt: '; room "$TOP" checkout -- .vscode/settings.json 2>&1; echo "exit $?"
      after "$TOP")"
  SHOWN=b.txt
  half_switched; cmd_case 3.4a 'from that state: switch main' "$TOP" switch main
  half_switched; cmd_case 3.4b 'from that state: switch -f main' "$TOP" switch -f main
  half_switched; cmd_case 3.4c 'from that state: checkout -f main' "$TOP" checkout -f main
  half_switched; cmd_case 3.4d 'from that state: reset --hard main' "$TOP" reset --hard main
  SHOWN=

  # A tracked, closed .env.
  rm -rf -- "${REPOS:?}/te"; build_tracked_env "$REPOS/te/project"
  local te=$REPOS/te/project
  cmd_case 3.5 'checkout a branch that changes a tracked, closed .env' "$te" checkout v2
  record 3.6 'did the closed .env change, seen from outside?' \
    "$(printf 'content now: %s\n' "$(cat "$te/.env")")"
  SHOWN=.env
  rm -rf -- "${REPOS:?}/te"; build_tracked_env "$te"
  cmd_case 3.7 'switch -f over a tracked, closed .env' "$te" switch -f v2
  rm -rf -- "${REPOS:?}/te"; build_tracked_env "$te"
  cmd_case 3.8 'reset --hard over a tracked, closed .env' "$te" reset --hard v2
  SHOWN=

  # An ignored, closed .env that only the target branch tracks.
  base
  git -C "$TOP" switch -q -c tracks-env
  printf 'from the branch\n' >> "$TOP/a.txt"
  echo 'SECRET=from-the-branch' > "$TOP/.env"
  git -C "$TOP" add -f .env a.txt
  git -C "$TOP" commit -q -m 'track env'
  git -C "$TOP" switch -q main
  echo 'SECRET=real-secret' > "$TOP/.env"
  SHOWN=.env
  cmd_case 3.9 'switch to a branch that tracks the ignored, closed .env' "$TOP" switch tracks-env
  SHOWN=

  build_ui
  cmd_case 3.10 'fast-forward merge over the locked .vscode/settings.json' "$TOP" merge --ff-only ui
}

# ---- Question 4: ways out ----

# Clones a repository that has an extra branch "feature", and sets TOP to the clone.
build_clone() {
  rm -rf -- "${REPOS:?}"; mkdir -p "$REPOS"
  build_ordinary "$REPOS/origin"
  git -C "$REPOS/origin" branch feature
  git clone -q "$REPOS/origin" "$REPOS/project"
  TOP=$REPOS/project
  EXTRA=()
}

# Runs a git command in the room, and prints how .git/config changed.
config_case() {
  local number=$1 desc=$2 out code
  shift 2
  cp "$TOP/.git/config" "$WORK/config.before"
  out=$(room "$TOP" "$@" 2>&1); code=$?
  record "$number" "$desc" "$(printf 'exit %s\n' "$code"; printf '%s\n' "$out" | head -3
    echo 'lines of .git/config that changed:'
    diff "$WORK/config.before" "$TOP/.git/config" | grep '^[<>]')"
}

q4() {
  # 4.1 A clean filter already in the repository's config (as a trusted LFS-like filter would be),
  # triggered by a .gitattributes the agent writes. The filter wants to run a program.
  base
  printf '#!/bin/sh\necho ran > "%s/.git/PROGRAM-RAN"\nexec cat\n' "$TOP" > "$TOP/prog.sh"
  chmod +x "$TOP/prog.sh"
  git -C "$TOP" config filter.evil.clean "$TOP/prog.sh"
  echo '* filter=evil' > "$TOP/.gitattributes"
  printf 'dirty\n' >> "$TOP/a.txt"
  local out41 code41 ran41
  out41=$(room "$TOP" add a.txt 2>&1); code41=$?
  ran41=$([ -e "$TOP/.git/PROGRAM-RAN" ] && echo 'YES, it ran' || echo 'no, it did not run')
  record 4.1 'a clean filter that runs a program, triggered on add in the room' \
    "$(printf 'exit %s\n' "$code41"; printf '%s\n' "$out41" | head -4
      printf 'the filter program ran in the room: %s\n' "$ran41"
      printf 'the staged a.txt ends: %s\n' "$(git -C "$TOP" show :a.txt | tail -n 1)")"

  base
  cmd_case 4.2 'make a branch whose name escapes refs/ with ..' "$TOP" branch '../../../../tmp/escape'
  cmd_case 4.3 'checkout a path outside the worktree' "$TOP" checkout HEAD -- ../../../../etc/hostname
  base
  record 4.4 'git config in the room: does a hooksPath persist to the real .git/config?' \
    "$(room "$TOP" config core.hooksPath /tmp/evil-hooks 2>&1; echo "exit $?"
      printf 'hooksPath in .git/config outside: %s\n' "$(git -C "$TOP" config --local --get core.hooksPath 2>&1)")"
  base
  local side; side=$(git -C "$TOP" rev-parse side)
  record 4.5 'reset --hard HEAD~1 then branch -D side: are the dropped commits recoverable?' \
    "$(room "$TOP" reset --hard HEAD~1 >/dev/null 2>&1; echo "reset in room: exit $?"
      room "$TOP" branch -D side >/dev/null 2>&1; echo "branch -D side in room: exit $?"
      printf 'branch side after -D: %s\n' "$(git -C "$TOP" rev-parse --verify -q side || echo gone)"
      printf 'the side commit %s still a valid object afterwards: %s\n' "${side:0:8}" "$(git -C "$TOP" cat-file -t "$side" 2>&1)"
      printf 'reflog entries kept: %s\n' "$(git -C "$TOP" reflog --all 2>/dev/null | wc -l)")"

  build_clone
  config_case 4.6 'switch to a branch that only the remote has' switch feature
  build_clone
  config_case 4.7 'branch from a remote branch' branch topic origin/main
  build_clone; git -C "$TOP" branch -q --unset-upstream main
  config_case 4.8 'branch -u, on a branch with no upstream' branch -u origin/main main
  build_clone; git -C "$TOP" branch -q --track feature origin/feature
  config_case 4.9 'branch -m, on a branch with an upstream' branch -m feature renamed
  build_clone
  config_case 4.10 '4.6 with branch.autoSetupMerge=false' -c branch.autoSetupMerge=false switch feature
  build_clone
  config_case 4.11 '4.7 with branch.autoSetupMerge=false' -c branch.autoSetupMerge=false branch topic origin/main

  base
  printf 'only in the worktree\n' >> "$TOP/a.txt"
  record 4.12 'reset --hard over an unstaged change: is the text anywhere?' \
    "$(room "$TOP" reset --hard >/dev/null 2>&1; echo "reset in room: exit $?"
      printf 'fsck --lost-found lists: %s\n' "$(git -C "$TOP" fsck --lost-found 2>/dev/null | paste -sd ';')"
      printf 'objects that hold the text: %s\n' \
        "$(git -C "$TOP" cat-file --batch-all-objects --batch | grep -ac 'only in the worktree')")"
  base
  local only; only=$(git -C "$TOP" commit-tree -m 'only here' -p HEAD 'HEAD^{tree}')
  git -C "$TOP" branch only "$only"
  record 4.13 'branch -D a branch whose commit HEAD never held: is it in a reflog?' \
    "$(room "$TOP" branch -D only 2>&1; echo "exit $?"
      printf 'reflog entries with the commit: %s\n' "$(git -C "$TOP" log -g --all --format=%H | grep -c "$only")"
      printf 'fsck: %s\n' "$(git -C "$TOP" fsck 2>/dev/null | grep -c "dangling commit $only") dangling commit")"
}

# ---- Question 5: targeted follow-ups for the classification ----

q5() {
  # 5.1 A fast-forward merge (main did not diverge).
  rm -rf -- "${REPOS:?}"; mkdir -p "$REPOS"
  build_ordinary "$REPOS/ff"
  git -C "$REPOS/ff" switch -q -c ahead
  printf 'the text of a\nahead line\n' > "$REPOS/ff/a.txt"
  git -C "$REPOS/ff" commit -q -a -m ahead
  git -C "$REPOS/ff" switch -q main
  cmd_case 5.1 'merge --ff-only, a branch that is a fast-forward' "$REPOS/ff" merge --ff-only ahead

  # 5.2 A cherry-pick that conflicts, and the ways out of the conflict.
  build_conflicting
  cmd_case 5.2 'cherry-pick a commit that conflicts on a.txt' "$TOP" cherry-pick side
  record 5.2a 'from that conflict: cherry-pick --abort, then reset --hard' \
    "$(show_cmd "$TOP" cherry-pick --abort; after "$TOP"
      echo 'then reset --hard:'; show_cmd "$TOP" reset --hard; after "$TOP")"
  build_conflicting
  room "$TOP" cherry-pick side >/dev/null 2>&1
  printf 'the text of a\nresolved\n' > "$TOP/a.txt"
  git -C "$TOP" add a.txt
  record 5.2b 'with the resolved a.txt staged: cherry-pick --continue, then commit -m' \
    "$(show_cmd "$TOP" cherry-pick --continue; after "$TOP"
      echo 'then commit -m:'; show_cmd "$TOP" commit -m resolved; after "$TOP")"

  # 5.3 An annotated tag.
  base
  cmd_case 5.3 'tag -a -m, an annotated tag' "$TOP" tag -a -m 'release one' v1

  # 5.5 The submodule pointer changes: the command must update the covered submodule.
  rm -rf -- "${REPOS:?}/s2"; build_bumped "$REPOS/s2"
  cmd_case 5.5 'submodule pointer differs: checkout the branch that bumps it' "$REPOS/s2/project" checkout bump

  # 5.6 An annotated tag where the repository asks for signed tags.
  base
  git -C "$TOP" config tag.gpgSign true
  cmd_case 5.6 'tag -a -m with tag.gpgSign=true in the repository' "$TOP" tag -a -m 'release one' v1
}

# Builds a repository whose main and side branches both change a.txt.
build_conflicting() {
  base
  printf 'the text of a\nmain a change\n' > "$TOP/a.txt"
  git -C "$TOP" commit -q -a -m 'main changes a'
}

# Creates a superproject whose branch "bump" names a later commit of the submodule than main does.
build_bumped() {
  build_submodule "$1"
  git -C "$1/library" commit -q --allow-empty -m 'library moves on'
  git -C "$1/project" switch -q -c bump
  git -C "$1/project" -c protocol.file.allow=always submodule update --remote -q lib 2>/dev/null
  git -C "$1/project" commit -q -a -m 'bump submodule' 2>/dev/null
  git -C "$1/project" switch -q main
}

# ---- Question 6: the command matrix in a worktree and in a superproject ----

q6() {
  KIND=worktree P=w1
  q1
  KIND=superproject P=s1
  q1
  KIND=ordinary P=1
}

# ---- Question 7: a file that needs a filter, a file held open, and a live tent ----

# Creates a repository whose branch "next" is ahead of main and changes a.txt, b.txt and c.dat.
# The attributes send c.dat through the filter "up", which no setting describes yet.
build_next() {
  rm -rf -- "${REPOS:?}"; mkdir -p "$REPOS"
  EXTRA=()
  TOP=$REPOS/project
  build_ordinary "$TOP"
  echo '*.dat filter=up' > "$TOP/.gitattributes"
  echo 'data one' > "$TOP/c.dat"
  git -C "$TOP" add .
  git -C "$TOP" commit -q -m data
  git -C "$TOP" switch -q -c next
  echo 'next a' >> "$TOP/a.txt"; echo 'next b' >> "$TOP/b.txt"; echo 'data two' >> "$TOP/c.dat"
  git -C "$TOP" commit -q -a -m next
  git -C "$TOP" switch -q main
  # Files older than the index, so that git does not read them again to see whether they changed.
  touch -d '1 hour ago' "$TOP/a.txt" "$TOP/b.txt" "$TOP/c.dat"
  git -C "$TOP" update-index --refresh
}

# Runs one command over the filtered file. Arguments: number, description, whether the filter is required,
# whether "* -filter" is laid over info/attributes in the room, then git's arguments.
filter_case() {
  local number=$1 desc=$2 required=$3 laid=$4
  shift 4
  build_next
  git -C "$TOP" config filter.up.clean 'tr A-Z a-z'
  git -C "$TOP" config filter.up.smudge 'tr a-z A-Z'
  [ "$required" = no ] || git -C "$TOP" config filter.up.required true
  if [ "$laid" = yes ]; then
    echo '* -filter' > "$WORK/no-filter"
    : > "$TOP/.git/info/attributes"
    EXTRA=(--ro-bind "$WORK/no-filter" "$TOP/.git/info/attributes")
  fi
  SHOWN=c.dat
  cmd_case "$number" "$desc" "$TOP" "$@"
  SHOWN=
  printf '    | a.txt ends: %s\n' "$(tail -n 1 "$TOP/a.txt")"
  EXTRA=()
}

# Runs a command while the script, outside the room, holds a.txt open for appending.
held_case() {
  local number=$1 desc=$2 out code
  shift 2
  build_next
  exec 7>> "$TOP/a.txt"
  out=$(room "$TOP" "$@" 2>&1 7>&-); code=$?
  echo 'written by the holder' >&7
  exec 7>&-
  record "$number" "$desc" "$(printf 'exit %s\n' "$code"; printf '%s\n' "$out" | head -3; after "$TOP"
    printf 'lines of a.txt from the holder: %s\n' "$(grep -c 'written by the holder' "$TOP/a.txt")")"
}

# Extra locks of the live tent, which the command's room does not have.
LIVE_LOCKS=()

# A second tent that is up while the command runs: it tries its locks when a line arrives on its input.
live_tent() {
  COVERS=()
  EXTRA+=("${LIVE_LOCKS[@]}")
  in_room "$TOP" sh -c '
    [ -z "$1" ] || { echo "before the command, $1:"; echo x >> "$1"; }
    echo ready
    read -r go
    echo "after the command:"
    echo x >> .vscode/settings.json && echo "wrote .vscode/settings.json"
    read -r secret < .env && echo "read .env: $secret"
    [ -z "$1" ] || { echo x >> "$1" && echo "wrote $1"; }
  ' sh "${1:-}" 2>&1
}

# Runs a command beside a live tent. Arguments: number, description, a file only the live tent locks or "",
# then git's arguments. TOP is built by the caller.
live_case() {
  local number=$1 desc=$2 file=$3
  shift 3
  LIVE_LOCKS=()
  [ -z "$file" ] || LIVE_LOCKS=(--ro-bind "$TOP/$file" "$TOP/$file")
  rm -f -- "$WORK/go"; mkfifo "$WORK/go"
  ROOM_INPUT=$WORK/go live_tent "$file" | {
    exec 9> "$WORK/go"
    local line out code before=
    while read -r line && [ "$line" != ready ]; do before+=$line$'\n'; done
    out=$(room "$TOP" "$@" 2>&1); code=$?
    echo go >&9
    exec 9>&-
    record "$number" "$desc" "$(printf '%sexit %s\n' "$before" "$code"; printf '%s\n' "$out" | head -3; cat)"
  }
}

q7() {
  filter_case 7.01 'switch over a smudge filter' no no switch next
  filter_case 7.02 'reset --hard over a smudge filter' no no reset --hard next
  filter_case 7.03 'fast-forward merge over a smudge filter' no no merge next
  filter_case 7.04 'switch over a required filter' yes no switch next
  SHOWN=c.dat
  cmd_case 7.04b 'then reset --hard' "$TOP" reset --hard
  SHOWN=
  printf '    | a.txt ends: %s\n' "$(tail -n 1 "$TOP/a.txt")"
  filter_case 7.05 'reset --hard over a required filter' yes no reset --hard next
  filter_case 7.06 'fast-forward merge over a required filter' yes no merge next
  filter_case 7.07 'switch over a required filter, "* -filter" laid over' yes yes switch next
  filter_case 7.08 'reset --hard over a required filter, "* -filter" laid over' yes yes reset --hard next
  filter_case 7.09 'fast-forward merge over a required filter, "* -filter" laid over' yes yes merge next
  held_case 7.10 'switch over a file held open outside' switch next
  held_case 7.11 'reset --hard over a file held open outside' reset --hard next
  held_case 7.12 'fast-forward merge over a file held open outside' merge next
  build_ui
  live_case 7.13 'switch -f ui beside a live tent' '' switch -f ui
  base
  live_case 7.14 'clean -fdx beside a live tent' '' clean -fdx
  base
  live_case 7.15 'reset --hard side, a.txt locked only in the live tent' a.txt reset --hard side
}

# ---- Question 8: drivers, hooks, links, odd names, a race, and options to leave out ----

# A program in the project that leaves a mark when it runs.
plant_program() {
  printf '#!/bin/sh\necho ran > "%s/.git/PROGRAM-RAN"\n' "$TOP" > "$1"
  chmod +x "$1"
}

program_ran() {
  [ -e "$TOP/.git/PROGRAM-RAN" ] && echo 'the program ran: YES' || echo 'the program ran: no'
}

# Swaps the folder src of TOP with a link to the git folder while a branch that holds src/hooks/pre-commit
# is checked out again and again. Records how often the hook landed in .git/hooks.
race_case() {
  base
  git -C "$TOP" switch -q -c race
  mkdir -p "$TOP/src/hooks"
  printf '#!/bin/sh\n' > "$TOP/src/hooks/pre-commit"
  chmod +x "$TOP/src/hooks/pre-commit"
  git -C "$TOP" add src
  git -C "$TOP" commit -q -m race
  git -C "$TOP" switch -q main
  rm -f -- "$WORK/stop"
  while [ ! -e "$WORK/stop" ]; do
    rm -rf -- "${TOP:?}/src"
    ln -s .git "$TOP/src"
    rm -f -- "${TOP:?}/src"
    mkdir "$TOP/src"
  done 2>/dev/null | {
    local i landed=0 failed=0
    for ((i = 0; i < 200; i++)); do
      room "$TOP" switch -f race >/dev/null 2>&1 || failed=$((failed + 1))
      if [ -e "$TOP/.git/hooks/pre-commit" ]; then
        landed=$((landed + 1))
        rm -f -- "${TOP:?}/.git/hooks/pre-commit"
      fi
      room "$TOP" switch -f main >/dev/null 2>&1
    done
    : > "$WORK/stop"
    record 8.06 'switch -f while a folder is swapped with a link to .git, 200 tries' \
      "$(printf 'tries where the hook landed in .git/hooks: %s\ntries where the switch failed: %s\n' "$landed" "$failed")"
  }
}

q8() {
  base
  printf 'main line\n' >> "$TOP/a.txt"; git -C "$TOP" commit -q -a -m 'main changes a'
  plant_program "$TOP/prog.sh"
  git -C "$TOP" config merge.evil.driver "$TOP/prog.sh %A"
  echo 'a.txt merge=evil' > "$TOP/.gitattributes"
  cmd_case 8.01 'cherry-pick that meets a merge driver' "$TOP" cherry-pick side
  printf '    | %s\n' "$(program_ran)"

  base
  plant_program "$TOP/.git/hooks/post-checkout"
  SETTINGS_OFF=no
  cmd_case 8.02 'switch with a post-checkout hook, hooks not turned off' "$TOP" switch side
  SETTINGS_OFF=yes
  printf '    | %s\n' "$(program_ran)"

  base
  git -C "$TOP" switch -q -c link
  git -C "$TOP" rm -q -r src
  ln -s ../outside "$TOP/src"
  git -C "$TOP" add src
  git -C "$TOP" commit -q -m link
  git -C "$TOP" switch -q main
  mkdir "$REPOS/outside"; echo 'kept outside' > "$REPOS/outside/main.txt"
  cmd_case 8.03 'switch to a branch where src is a link out of the project' "$TOP" switch link
  cmd_case 8.04 'then switch back to main' "$TOP" switch main
  printf '    | outside holds: %s\n' "$(cat "$REPOS/outside/main.txt")"

  base
  echo x > "$TOP/--cached"
  git -C "$TOP" add -- --cached
  git -C "$TOP" commit -q -m dash
  cmd_case 8.05 'rm -- of a file named --cached' "$TOP" rm -- --cached

  race_case

  base
  cmd_case 8.07 'cherry-pick --strategy=foo' "$TOP" cherry-pick --strategy=foo side
  base
  cmd_case 8.08 'cherry-pick -S' "$TOP" cherry-pick -S side
  rm -rf -- "${REPOS:?}/s2"; build_bumped "$REPOS/s2"
  git -C "$REPOS/s2/project" -c protocol.file.allow=always submodule update -q lib
  cmd_case 8.09 'switch --recurse-submodules to the branch that bumps one' \
    "$REPOS/s2/project" switch --recurse-submodules bump
  rm -rf -- "${REPOS:?}/s2"; build_bumped "$REPOS/s2"
  git -C "$REPOS/s2/project" -c protocol.file.allow=always submodule update -q lib
  git -C "$REPOS/s2/project" config submodule.recurse true
  cmd_case 8.15 'switch with submodule.recurse=true in the repository, turned off by -c' \
    "$REPOS/s2/project" -c submodule.recurse=false switch bump
  base; printf 'dirty\n' >> "$TOP/a.txt"
  cmd_case 8.10 'reset -p, with nobody to answer' "$TOP" reset -p

  base
  echo 'build/' >> "$TOP/.gitignore"; git -C "$TOP" commit -q -a -m ignore
  mkdir "$TOP/build"; echo x > "$TOP/build/out.bin"
  cmd_case 8.11 'clean -fdx' "$TOP" clean -fdx
  printf '    | ignored build/out.bin is there: %s\n' "$([ -e "$TOP/build/out.bin" ] && echo yes || echo no)"
  base
  git init -q "$TOP/nested"; echo x > "$TOP/nested/work.txt"
  cmd_case 8.12 'clean -ffd with a nested repository' "$TOP" clean -ffd
  printf '    | nested/work.txt is there: %s\n' "$([ -e "$TOP/nested/work.txt" ] && echo yes || echo no)"
  base
  git init -q "$TOP/nested"; echo x > "$TOP/nested/work.txt"
  cmd_case 8.13 'clean -fd with a nested repository' "$TOP" clean -fd
  printf '    | nested/work.txt is there: %s\n' "$([ -e "$TOP/nested/work.txt" ] && echo yes || echo no)"
  base
  git init -q "$TOP/nested"; echo x > "$TOP/nested/work.txt"
  cmd_case 8.14 'clean -f with a nested repository' "$TOP" clean -f
  printf '    | nested/work.txt is there: %s\n' "$([ -e "$TOP/nested/work.txt" ] && echo yes || echo no)"
}

# ---- Start ----

mkdir -p "$HOME"
mkdir -p "$EMPTY_FOLDER"
: > "$EMPTY_FILE"
install -m 000 /dev/null "$CLOSED_FILE"
echo '*.log' > "$YOUR_IGNORE"
git config --file "$GIT_CONFIG_GLOBAL" user.name 'You'
git config --file "$GIT_CONFIG_GLOBAL" user.email you@example.invalid
git config --file "$GIT_CONFIG_GLOBAL" init.defaultBranch main
git config --file "$GIT_CONFIG_GLOBAL" protocol.file.allow always
git config --file "$GIT_CONFIG_GLOBAL" gc.auto 0
write_filter > "$FILTER_FILE"
"$QUESTION"
```

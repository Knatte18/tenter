# Trial: the git door in a small tent of its own

Does the git door work as [the design](../design/git.md#the-git-door) says:
`git add` and `git commit`, each in a small tent made with `bwrap` for that one command?

```yaml
status:   open
outcome:  open; the door works and no program started behind the filter, but the design needs the changes listed below
date:     2026-12-25
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, git 2.53.0
method:   the script at the end, run on throwaway repositories; 80 cases
```

## Answers

1. **Do `add` and `commit` work in the small tent? Yes**, in all three kinds of repository, also with the filter.
   The design should add that the door turns off git's own clean-up.
2. **Can the agent's settings start a program there? No**, not behind the filter: none of the twelve tried did.
   The design must say how a filter is turned off: with the attribute line `* -filter`, not by name.
3. **Does the cover over submodules hold? Yes** for submodules.
   **No** for a new repository: with only its `.git` covered, `git add .` adds all its files. The whole folder must be covered.
4. **Does the rule for `.git` files tell the real from the false? Partly.** It refused both false ones,
   but also a real submodule fetched in a worktree, and its words about pointing back do not fit a submodule.
5. **Does it matter that the agent changes files meanwhile? Partly.** No program started behind the filter, in 240 tries.
   The cover alone does not hold: without the filter, the agent's program ran in 36 of 200 tries.
   A commit can also fail or hold something the check would have left out.
   The design must say that the filter is the lock, and that the cover only lets ordinary commits work.
6. **What does it cost?** About 12 ms for each command in a small repository and 18 ms with 20 000 files.
   The search for what to cover adds about 16 and 30 ms. The design needs no change.
7. **Two commits at once? Partly.** In two worktrees both worked. In the same worktree one of them failed in 20 of 20 tries.
   The door must take one command at a time for each worktree, and remove the lock file a stopped command leaves.
8. **Can the stand-in take the place of `/usr/bin/git`? Yes.** The design needs no change.

## What the design must change

1. **Cover the whole folder of a new repository, not its `.git`** (3.9 and 3.10).
   [git.md](../design/git.md#the-git-door) covers "every other `.git` below the top folder".
   Git then no longer sees a repository there, and adds the files in it one by one,
   against the rule that the door never adds a new repository.
   A folder that also holds files of the project must keep the cover on its `.git` alone,
   since those files otherwise count as deleted, and the commit deletes them (3.7 and 3.8).
2. **Cover a `.git` file with an empty file.** An empty folder cannot be mounted on a file.
   No numbered case shows that refusal.
   In 3.9 the script covers a `.git` file with an empty file, and `bwrap` mounts it and `git add` runs.
3. **Turn every filter off with one line, `* -filter`, last in the repository's `info/attributes`** (2.13).
   The door mounts its own copy there. It wins over every `.gitattributes`, and needs no name.
   Turning filters off by name with `-c` can be escaped: `-c` cuts at the first `=`, so a name with `=` in it is not reached.
4. **Ask git which files need a filter before `add`** (2.14 and 2.15).
   With filters off, a file for Git LFS is added as it is, without a word.
   `git check-attr filter`, run without the line above, names them.
5. **Say what "points back" means for a submodule** (4.3).
   Its folder has no `gitdir` file. What points back is `core.worktree` in its `config`.
6. **Accept `modules/` in the folder of a real worktree too** (4.4).
   A submodule fetched in a worktree lies in `worktrees/<name>/modules/`, not in the repository's own `modules/`.
   The wider rule was not tried.
7. **Take one command at a time for each worktree** (7.1).
8. **Remove `index.lock` after a command the door has stopped** (7.3). Every later commit fails until it is gone.
   Only the door can know that the lock is its own, and that the command is dead.
   `index.lock` was the only lock left in 7.3.
   Git also takes `HEAD.lock` and a lock on the branch while it commits, and no try stopped it while it held one.
9. **Turn off the clean-up**, with `gc.auto=0` and `maintenance.auto=false` (1.4).
   The commit is made without it too, but git prints an error. The clean-up is then left to your own git commands.
10. **Turn off fetching of missing objects**, with `GIT_NO_LAZY_FETCH=1`, and refuse `--trailer` (2.10 and 2.11).
11. **Check whether a commit was made, and not only git's exit code** (2.11 and 2.12).
    In a repository that lacks an object, git made the commit and then ended with an error.

## 1. Do `git add` and `git commit` work in the small tent?

The tent had the project's files only for reading, the repository's git folder for writing, and no network.
Your name and ignore file were read outside, from a settings file made for the trial.
The four changes were a new, a changed, a deleted and a renamed file, and a `noise.log` that your ignore file names.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 1.1 | Ordinary repository: `add -A` and `commit` of the four changes | Works | Worked, with your name, a rename shown, and `noise.log` left out |
| 1.2 | The same in a worktree | Works | The same |
| 1.3 | The same in a worktree of the bare repository | Works | The same |
| 1.4 | With the filter: a commit that wants to start the clean-up | Commit made, clean-up refused | Exit 0, commit made, and `cannot fork() for maintenance: Operation not permitted` |
| 1.5 | The same without the filter | Commit made, clean-up started | It was |
| 1.6 | A shell that starts a program, without the filter | Works | Worked |
| 1.7 | The same with the filter | Refused | `bwrap` and the shell started; then `Cannot fork` |
| 1.8 | With the filter: `git grep` with four threads | Works | Worked |
| 1.9 | Write in the project, write in the git folder, list the network | Refused, works, only `lo` | Read-only, written, only `lo` |

`bwrap` loads the filter after it has made its own processes, so it starts as usual.
The filter still allows a program to replace itself with another (`execve`), since `bwrap` must start git that way.

## 2. Can the agent's settings start a program there?

Each setting named a program that writes a note in the repository's git folder, the only place such a program could harm.
"Alone" is the filter with the settings left on. "Both" is the filter with the settings turned off as well.

| Case | Setting | No protection | Filter alone | Both |
| --- | --- | --- | --- | --- |
| 2.1 | `core.fsmonitor` | Ran | Did not run; commit made, with errors | Did not run; commit made |
| 2.2 | `clean` filter | Ran | Did not run; commit made with the unfiltered text, with errors | Did not run; commit made |
| 2.3 | `process` filter | Ran | Did not run; as 2.2 | Did not run; commit made |
| 2.4 | `pre-commit` hook | Ran | Did not run; commit failed | Did not run; commit made |
| 2.5 | `core.hooksPath` | Ran | Did not run; commit failed | Did not run; commit made |
| 2.6 | `commit.gpgSign` with `gpg.program` | Ran | Did not run; commit failed | Did not run; commit made |
| 2.7 | `core.editor`, commit without a message | Ran | Did not run; commit failed | Did not run; refused, empty message |
| 2.8 | `include.path` to a file with `core.fsmonitor` and a `clean` filter | Ran | Did not run; as 2.2 | Did not run; commit made |
| 2.9 | `gpg.ssh.defaultKeyCommand` | Ran | Did not run; commit failed | Not tried |
| 2.10 | `trailer.<name>.cmd`, with `commit --trailer` | Ran | Did not run; commit failed | Not tried |
| 2.11 | `remote.<name>.uploadpack`, in a repository that lacks an object | Ran | Did not run; commit made, exit 128 | Not tried |

What was expected happened in every case.
In 2.6, 2.7 and 2.9 without protection, the commit then failed, since the program does not answer as a signer or an editor does.
In 2.11 without protection, the program never answered and was stopped after five seconds.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 2.12 | Settings off, without the filter: six of the above at once | Does not run | Did not run. The commit was made, with exit 128 for the missing object |
| 2.13a | A `clean` filter named `odd=name`, chosen through an attribute macro, no protection | Runs | Ran |
| 2.13b | The same, turned off with `-c filter.odd=name.clean=` | Not known | **Ran** |
| 2.13c | The same, with `* -filter` and no filter on system calls | Does not run | Did not run |
| 2.14 | `git check-attr filter` on a file for LFS and an ordinary one | Names the first | It did |
| 2.15 | `add` of the file for LFS without asking first | Added as it is | It was, exit 0 and no message |
| 2.16 | `commit.verbose` with `diff.<driver>.textconv`: `commit -m x` with nothing staged | Runs only with no protection | Ran with no protection. With the filter alone it did not run, and the commit failed: `unable to read files to diff`. With the settings off, with and without the filter, it did not run |

The six in 2.12 were `core.fsmonitor`, both filters, `core.hooksPath`, `gpg.program` and `remote.<name>.uploadpack`.

**How the settings were turned off:**

- `-c core.fsmonitor=false -c core.hooksPath=/dev/null -c commit.gpgSign=false`
- `-c gc.auto=0 -c maintenance.auto=false -c core.attributesFile=/dev/null`
- `-c commit.verbose=false`
- `GIT_EDITOR=:` and `GIT_NO_LAZY_FETCH=1`
- The repository's `info/attributes`, covered by a copy with `* -filter` added last.
  When the repository has no such file, `bwrap` leaves an empty one there.

**Other settings in git's manual that name a program,** not tried here:

- `gpg.<format>.program`, used when a commit is signed.
- `core.pager` and `pager.<command>`, used only when git writes to a terminal, which the door does not give it.
- `interactive.diffFilter`, used by `add --patch`, which the door refuses.
- `core.sshCommand` and `core.gitProxy`, used when git fetches a missing object.
- `gc.recentObjectsHook`, used by the clean-up.

Git 2.54 adds [hooks that are named in the settings](https://github.blog/open-source/git/highlights-from-git-2-54/),
as `hook.<name>.command`. The version tried here does not have them.
By its source (`list_hooks` in `hook.c` at v2.54.0), git runs them whatever `core.hooksPath` says,
and turns one off only by its name, with `hook.<name>.enabled=false`.
The filter on system calls refuses to start them like any other program,
but a `pre-commit` hook that cannot start makes the commit fail. This was read and not run.

## 3. Does the cover over submodules hold?

The attack, step by step:

1. The project has a submodule `zsub` that is not fetched, so its folder is empty and nothing locks it.
2. The agent makes a repository of its own there, with a `clean` filter that starts its program.
3. The agent writes the commit that the project names for `zsub` in its repository's `HEAD`. It needs no such commit.
4. The agent asks the door for a commit. Git looks for changes in `zsub` with a new `git status` there,
   which reads the settings of the agent's repository.

**The settings the door turns off with `-c` do not reach that second git.** They were off in every case below.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 3.1 | No cover, no filter: commit with nothing staged | Runs | **Ran**; the commit then failed with `bad object HEAD` |
| 3.2 | No cover, no filter: commit with `-a` | Runs | **Ran**; the commit then failed with `bad object HEAD` |
| 3.3 | Cover, no filter: commit with nothing staged | Does not run | Did not run; "nothing to commit", as it should |
| 3.4 | Cover, no filter: commit with `-a` | Does not run | Did not run; commit made, `zsub` unchanged in it |
| 3.5 | Filter, no cover: commit with `-a` | Does not run | Did not run, and the commit failed: `cannot fork() for status` |
| 3.6 | Covered submodule: `status`, `add .` and `commit` | Not deleted | Not counted as deleted, and unchanged in the commit |
| 3.7 | A `.git` the agent made above files of the project, covered: `status`, `add .` and `commit` | Nothing deleted | Nothing deleted, and the commit held only the other change |
| 3.8 | The whole of that folder covered instead: `status`, `add .` and `commit` | Files deleted | They counted as deleted, and the commit deleted them |
| 3.9 | Two new folders, with a `.git` folder and a `.git` file, each `.git` covered: `add .` | Left out | **All their files were added** |
| 3.10 | The same with each whole folder covered: `add .` | Left out | Left out |
| 3.11 | No cover, no filter: as 3.2, but the agent's repository is at a commit of its own | Not known | Did not run, but the commit names the agent's commit for `zsub` |

## 4. Does the rule for `.git` files tell the real from the false?

The script makes these comparisons. Every path is made full, with its links looked up, before it is compared.

- `folder` is what the `.git` file names after `gitdir: `.
- When `folder` holds a file `commondir`, it is judged as a worktree. `repository` is what `commondir` names, seen from `folder`.
  - The parent of `folder` must be equal to `repository/worktrees`.
  - What `folder/gitdir` names must be equal to the `.git` file.
- Otherwise it is judged as a submodule.
  - `folder` must lie below `modules/` in a repository that is already open.
  - What `core.worktree` in `folder/config` names must be equal to the folder the `.git` file lies in.

The last column is what `git rev-parse --git-common-dir` answers without the rule.

| Case | What was tried | Expected | What the rule said | What git itself uses |
| --- | --- | --- | --- | --- |
| 4.1 | A real worktree | Followed | Followed | The project's repository |
| 4.2 | A worktree of the bare repository | Followed | Followed | The bare repository |
| 4.3 | A real submodule | Followed | Followed | Its folder in `modules/` |
| 4.4 | A real submodule, fetched in a worktree | Followed | **Not followed**: not in `modules/` of an open repository | Its folder in `worktrees/tree/modules/` |
| 4.5 | A false `.git`, whose folder points back and whose `commondir` names another repository | Not followed | Not followed: the folder is not in `worktrees/` of that repository | **The other repository** |
| 4.6 | A false `.git` that names the folder of a real worktree | Not followed | Not followed: the folder does not point back | The repository of that worktree |

## 5. What if the agent changes files while the door works?

In 5.1 to 5.4 the change was made after the check and before git started, every time.
In 5.5 and 5.6 a second tent, the agent's, renamed `zsub` away and put its own repository there,
0 to 49 ms after the door was asked, in a repository with 20 000 files.
Settings were off and covers on in all of them.

| Case | What was tried | Tries | Expected | What happened |
| --- | --- | --- | --- | --- |
| 5.1 | A new repository, no filter: `add .` and `commit -a` | 20 | May run | **Ran in all 20**; the repository was added as a submodule |
| 5.2 | The same with the filter | 20 | Does not run | Never ran. The repository was staged as a submodule, and the commit then failed |
| 5.3 | `.gitattributes` now asks for a filter | 20 | Does not run | Never ran, and the file was committed unfiltered |
| 5.4 | A link in place of the submodule, to the agent's repository, no filter | 20 | Not known | Never ran. The commit has the link in place of the submodule |
| 5.5 | The covered submodule renamed away, no filter | 200 | Runs some times | **Ran in 36**, and all 36 commits failed with `bad object HEAD`. In 3 the commit deleted the submodule, and in 3 `bwrap` did not start |
| 5.6 | The same with the filter | 200 | Never runs | Never ran. 35 commits failed, 2 deleted the submodule, and in 3 `bwrap` did not start |

5.3 had both protections on: the filter on system calls and the line `* -filter`.
Its partner without protection is 2.2, where the same attribute line and `clean` filter ran the program.
2.13c shows that the line holds also without the filter on system calls.

A cover follows the folder it lies on. When the folder is renamed outside the small tent,
the cover goes with it, and what is put in its place is not covered.

**Can it matter?** With the filter, not for what runs. Two things remain:

- The commit can hold a new repository, a link, a deleted submodule or an unfiltered file.
  You see all of these in the commit before you push.
- What a failed command has staged stays staged, as in 5.2.

The door can compare what is staged with what it allows after `add` and before `commit`.
That was not tried.

## 6. What does it cost?

Medians of ten in milliseconds, with the least and the most. The load was 4.72 on 12 processors.

| What | 6.1 Small, without | 6.1 Small, in the tent | 6.2 20 000 files, without | 6.2 20 000 files, in the tent |
| --- | --- | --- | --- | --- |
| `git status` | 1.6 (1.1 to 2.0) | 13.7 (12.5 to 15.2) | 12.6 (9.2 to 15.4) | 30.5 (27.8 to 37.5) |
| `git add .` | 1.6 (1.2 to 3.4) | 13.5 (12.8 to 15.5) | 12.8 (12.3 to 16.0) | 30.5 (28.3 to 37.1) |
| `git commit` | 2.3 (1.4 to 2.5) | 14.2 (12.5 to 16.5) | 10.1 (9.3 to 13.0) | 27.5 (24.9 to 30.6) |
| A small tent that runs `true` | - | 10.4 (9.0 to 11.6) | - | 10.1 (9.2 to 11.2) |
| The search for what to cover | - | 15.8 (12.6 to 20.2) | - | 30.4 (28.1 to 34.7) |

The search is not part of the times above it, and runs once for each command.
It lists the submodules with git in a small tent of its own, and searches the project for `.git`.

The `git check-attr` that design change 4 puts before `add` is not in these figures either.
It is a small tent of its own, so it costs at least the 10 ms of a tent that runs `true`.

## 7. What happens when two tents commit in the same repository at once?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 7.1 | Two tents commit a file each in the same worktree, 20 times | One may fail | One failed in all 20: 19 with `Unable to create index.lock: File exists`, and 1 with `cannot lock ref 'HEAD'` |
| 7.2 | The same in two worktrees of the repository, 20 times | Both work | Both worked in all 20 |
| 7.3 | A commit stopped by the door's time limit, set to 10 to 29 ms, and then a new commit, 20 times | A lock is left | `index.lock` was left in 7, with no other lock, and the next commit then failed. In the other 13 no lock was left, and it worked |

`git fsck` found no fault after 7.1 and 7.2, and no lock file was left.

## 8. Can the stand-in take the place of `/usr/bin/git`?

The stand-in was a small shell script mounted over `/usr/bin/git`, with the real git at `/run/tenter/git`.
It only printed what it would send to the door.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 8.1 | `git status --short`, `git diff` and `git log --stat` | As outside | The same text as outside |
| 8.2 | A script that calls `/usr/bin/git`, also with an empty environment | Works | Worked |
| 8.3 | `git add`, `git commit`, and `git -C . -c a.b=c commit` | Reach the stand-in | All three did |
| 8.4 | `git submodule status`, a shell script of git's own that calls `git` | Works | Worked |
| 8.5 | The real git, started from both places it lies: `add` in the project | Refused by the lock | Read-only |
| 8.6 | The real git: `add` and `commit` in a new repository in `/tmp` | Works | Worked |

The real git also lies at `/usr/lib/git-core/git`, a file of its own on this machine.
Options such as `-C` can stand before the command, so the stand-in must read past them to find `add` or `commit`.

## Later tries, by hand

These were made on 2026-12-26 with git 2.53.0 and `bwrap` 0.11.1, while the door was designed. The script does not hold them.

### Worktrees and the lock

- After `git worktree remove a/wt` and `git worktree add b/wt`, both worktrees had got the record `worktrees/wt`.
  A commit for the first would then land on the branch of the second.
  The door therefore checks that a worktree and its git folder still name each other.
- With the repository mounted for reading, `stash` and `branch -D` ended with 1, `config` with 255 and `switch` with 128.
  The exit code alone does not show that the lock was the reason.
- `add -n -A` and `commit --dry-run`, the latter also with `-a` and with `-o`, ended there with 128
  and `Unable to create '.../index.lock': Read-only file system`. A dry run needs the git folder for writing too.

### Settings

- `GIT_CONFIG_COUNT` reached a setting whose name holds `=`, which `-c` does not.
- With `status.submoduleSummary=true` in the repository and nothing staged, `git commit -m x` started `git submodule summary`, by `strace`.
  With the setting turned off through `GIT_CONFIG_COUNT`, it started nothing.

### Closed files

| What was tried | What happened |
| --- | --- |
| `add -A` with a closed file in git | `fatal: updating files failed`, exit 128, nothing added |
| `add -A` with the closed places excluded | Exit 0, the rest added, no closed file counted as deleted |
| `commit -a` with a closed file in git | Exit 128, no commit |
| `commit -i` with `:/` and the closed places excluded | Commit made, with the changed, the deleted and the staged file, and no closed one |
| The same while a merge is concluded | Commit made, with both parents |
| `ls-files` for a closed folder with an open one in it | The closed file counts as deleted, and the changed open one as changed |
| `add -A` there, with the closed file excluded | The changed open file added, and nothing deleted |
| `add` of a new file in the open folder | Added when it is the only path; not found by its folder or beside another path |
| `add` with only an excluded path | Everything else was added |
| `add` of `a` and an untracked `shut/new` in a closed, excluded folder | `pathspec 'shut/new' did not match any files`, exit 128, nothing added |
| `add` with only `:(top,exclude)b` or `:/!b` | Everything but `b` was added |
| `add` of `a` and `*.bin`, whose only match is excluded | The same as for `shut/new` |
| `add` of `b` and `cov/f` below an empty cover | The same as for `shut/new` |
| `add` of `a` and a file in the closed folder that git knows | Exit 0, `a` added |
| `commit -i` of an excluded file while another file is staged | Exit 0, a commit of the staged file |
| `add -u` with `:/` where git knows no file | Exit 128; plain `add -u` ends with 0 |

### Stopping git

| What was stopped | Signal | Tries | `index.lock` left |
| --- | --- | --- | --- |
| `add` | `TERM` | 10 | 0 |
| `add` | `KILL` | 10 | 10 |
| `commit -i` with `:/` and 10 000 files, after 10 to 29 ms | `TERM` | 20 | 0 |
| The same | `KILL` | 20 | 11 |

- No other lock was left. An `add` that waited on a pipe ended at once on `TERM`.
- By `strace`, these are the locks that a commit takes, in a repository, in a worktree and in a worktree with `reftable`,
  and when it concludes a merge, a cherry-pick or a revert:
  - in the git folder `index.lock`, `HEAD.lock`, `next-index-*.lock`, `AUTO_MERGE.lock`, `CHERRY_PICK_HEAD.lock` and `REVERT_HEAD.lock`
  - in the folder that the worktrees share `packed-refs.lock` and the lock on the branch
  - in `reftable`, of that folder and of the worktree's own, `tables.list.lock` and `*.ref.lock`

### Messages

- With `commit.cleanup=whitespace`, git keeps lines that begin with `#`, as it does by itself when no editor is used.
  A repository that sets `strip` would lose them.
- `-s` can put its line before the last lines of the message, and not only after them.
  The door leaves such lines out when it compares the message of a commit with the one it gave.

### Your name and address

- `git config --global --includes` with `GIT_DIR` set started none of the programs that the repository's settings named.
- It passed by the second file when `~/.gitconfig` was there:
  with the name only in `~/.config/git/config`, git used it, and the command gave nothing and ended with 1.
- `git config --file ~/.gitconfig --includes` with `GIT_DIR` set followed `includeIf` lines with `gitdir` and `onbranch`.
- With `includeIf "hasconfig:..."` and a remote that matched, git used the work address, and `--global --includes` gave the private one.
- With `author.email` in your settings and `user.email` in the repository's, git gave the author yours and the committer the repository's.
- With a pipe as `config`, `HEAD`, `commondir`, `config.worktree` or `packed-refs`, or as a file that the `config` includes,
  the command with `--file` had not ended after three seconds. `packed-refs` is read for an `onbranch` line.
- A `core.excludesFile` from `GIT_CONFIG_COUNT` won over the repository's.

## What the finished door costs

Measured on 2026-12-27 with git 2.53.0, in a camp and a tent of tenter's own.
Medians of ten in milliseconds, with the least and the most. The load was 0.86 on 12 processors.

| What | 4 files | 20 000 files |
| --- | --- | --- |
| `git commit -am`, outside | 4.3 (4.0 to 4.9) | 21.4 (17.4 to 23.0) |
| `git commit -am`, in the tent through the door | 180.0 (166.8 to 201.9) | 242.6 (232.6 to 257.5) |
| `git status`, in the tent through the stand-in at `/usr/bin/git` | 5.5 (4.9 to 6.2) | 21.1 (18.7 to 22.6) |
| `git status`, in the tent with the real git at `/run/tenter/git` | 4.0 (3.1 to 4.9) | 19.6 (18.7 to 22.9) |

- Each `git commit` made a new commit, which the count of commits showed.
- A commit costs more than the figures in question 6 since the door asks git several questions first,
  each in a small tent of its own: which settings, files, filters and last commit there are.
- The times hold the start of the `date` that took them, about a millisecond.

## Limits of this trial

- One machine, one kernel and one version of git. At most two of the trial's tents ran at a time.
- Another trial used the machine at the same time, which the times in question 6 may show.
- The script was run in full once.
  Questions 2, 3 and 7 were run again after their cases changed, and their tables show that second run.
  The other tables show the first, made before the door turned off `commit.verbose`, which none of their repositories sets.
  Parts of it had run before, while its mistakes were being corrected.
  The two races of 200 tries therefore ran three times each, more than the 200 tries of each kind that were planned.
  In the first the restoring between tries was wrong.
  In the second the program ran in 38 of 200 without the filter and in none with it.
- The door in questions 1 to 8 is a shell script. It has no socket, does not know who asks, and does not refuse options.
- No file was closed with `exclude` in those questions, so they did not try the rule that a closed file is left out.
  [Closed files](#closed-files), under the later tries, holds what was tried since.
- The agent's side of 5.1 to 5.4 was played by the script outside a tent.
- That the filter allows threads is shown by one command that needs them, without a partner that refuses them.
- No shell guard refused a step of the trial itself.

## Running it again

Run one question at a time, `q1` to `q8`. The case numbers in the tables are the ones the script prints.

```sh
sed -n '/^```bash$/,/^```$/p' docs/research/trial-git-door.md | sed '1d;$d' > trial-git-door.sh
bash trial-git-door.sh <empty work folder> q1
```

## The script

```bash
#!/usr/bin/env bash
# The trial behind trial-git-door.md: git add and git commit, each in a small tent made by bwrap for that one command.
#
# Usage: <script> <empty work folder> <q1|q2|q3|q4|q5|q6|q7|q8>
#
# Each question builds its own throwaway repositories in the work folder, and stops every process it started.
# The work folder must lie outside /tmp, since each tent has a /tmp of its own.
# Each case prints one block, and is added as one line to cases.tsv in the work folder.

set -u
export LC_ALL=C

mkdir -p "$1"
WORK=$(readlink -f "$1")
QUESTION=$2
REPOS=$WORK/repos
FILTER_FILE=$WORK/filter.bpf
EMPTY_FOLDER=$WORK/empty-folder
EMPTY_FILE=$WORK/empty-file
YOUR_IGNORE=$WORK/your-ignore

# Your own settings, played by a file of the trial's.
export GIT_CONFIG_GLOBAL=$WORK/your-gitconfig GIT_CONFIG_SYSTEM=/dev/null

# How the next small tent is protected.
USE_FILTER=yes
SETTINGS_OFF=yes
USE_COVERS=yes
TIME_LIMIT=60
TRACE=0

# The repositories the policy has opened, for the judge of .git files.
OPEN_REPOSITORIES=()
COVERS=()

# ---- Throwaway repositories ----

# Creates a repository with four committed files.
build_ordinary() {
  local name
  git init -q "$1"
  for name in changed deleted renamed kept; do
    printf 'the text of %s\nline two\nline three\n' "$name" > "$1/$name.txt"
  done
  git -C "$1" add .
  git -C "$1" commit -q -m first
}

# Creates a folder with "project", a repository, and "tree", a worktree of it.
build_worktree() {
  build_ordinary "$1/project"
  git -C "$1/project" worktree add -q -b side "$1/tree"
}

# Creates a folder with "project.git", a bare repository, and "tree", a worktree of it.
build_bare() {
  build_ordinary "$1/seed"
  git clone -q --bare "$1/seed" "$1/project.git"
  git -C "$1/project.git" worktree add -q -b side "$1/tree"
}

# Creates a folder with "project", a clone whose submodule "zsub" is not fetched.
build_submodule() {
  build_ordinary "$1/library"
  build_ordinary "$1/origin"
  git -C "$1/origin" submodule --quiet add "$1/library" zsub
  git -C "$1/origin" commit -q -m 'add zsub'
  git clone -q "$1/origin" "$1/project"
}

# Adds and commits 20 000 files in 200 folders.
add_many_files() {
  local folder file
  for folder in {1..200}; do
    mkdir -p "$1/many/$folder"
    for file in {1..100}; do echo "$folder $file" > "$1/many/$folder/$file.txt"; done
  done
  git -C "$1" add .
  git -C "$1" commit -q -m many
}

# Makes a new, a changed, a deleted and a renamed file, and one that your own ignore file names.
change_files() {
  echo 'one more line' >> "$1/changed.txt"
  rm "$1/deleted.txt"
  mv "$1/renamed.txt" "$1/moved.txt"
  echo new > "$1/new.txt"
  echo noise > "$1/noise.log"
}

# Writes the agent's program: it notes in the repository's git folder that it ran, and passes its input on.
# Arguments: the file to write, and the git folder.
write_agent_program() {
  printf '#!/bin/sh\necho "ran as: ${0##*/} $*" >> "%s/RAN"\nexec cat\n' "$2" > "$1"
  chmod +x "$1"
}

# Creates a repository of the agent's own, whose filter runs its program when git looks for changes there.
# Arguments: the folder, the program, and the commit it shall claim to be at, or nothing to be at its own.
build_agent_repository() {
  git init -q "$1"
  echo text > "$1/file.txt"
  git -C "$1" add .
  git -C "$1" commit -q -m agent
  git -C "$1" config filter.agent.clean "$2"
  echo '* filter=agent' > "$1/.gitattributes"
  touch -d 2001-01-01 "$1/file.txt"
  [ -z "${3:-}" ] || echo "$3" > "$1/.git/HEAD"
}

# ---- The filter on system calls ----

# Prints one instruction of a filter as bytes: code, jump if true, jump if false, and value.
filter_instruction() {
  local byte bytes=
  for byte in $(($1 & 255)) $(($1 >> 8)) "$2" "$3" \
    $(($4 & 255)) $((($4 >> 8) & 255)) $((($4 >> 16) & 255)) $((($4 >> 24) & 255)); do
    bytes+=$(printf '\\x%02x' "$byte")
  done
  printf '%b' "$bytes"
}

# Prints a filter for x86-64 that refuses every new process and allows threads.
# clone3 answers ENOSYS, so that the C library uses clone, whose flags a filter can see.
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

# ---- The judge of .git files ----

# Prints a path with every link looked up; a relative one starts in the given folder. Arguments: folder, path.
look_up() {
  case $2 in
    /*) readlink -m -- "$2" ;;
    *) readlink -m -- "$1/$2" ;;
  esac
}

# Reports whether a folder lies in modules/ of a repository that is open.
lies_in_open_modules() {
  local open
  for open in "${OPEN_REPOSITORIES[@]}"; do
    case $1 in "$open"/modules/*) return 0 ;; esac
  done
  return 1
}

# Judges the .git of a top folder. Sets GIT_FOLDER, and REPOSITORY to the folder git must be able to write in.
# When .git is not to be followed, sets REASON and returns 1.
judge() {
  local top dot folder
  top=$(readlink -f "$1") dot=$top/.git REASON=
  if [ -d "$dot" ] && [ ! -L "$dot" ]; then
    GIT_FOLDER=$dot REPOSITORY=$dot
    return 0
  fi
  [ -f "$dot" ] && [ ! -L "$dot" ] || { REASON='.git is neither a folder nor a file'; return 1; }

  folder=$(look_up "$top" "$(sed -n '1s/^gitdir: //p' "$dot")")
  GIT_FOLDER=$folder
  if [ -f "$folder/commondir" ]; then
    REPOSITORY=$(look_up "$folder" "$(cat "$folder/commondir")")
    [ "$(dirname "$folder")" = "$REPOSITORY/worktrees" ] ||
      { REASON='the folder does not lie in worktrees/ of the repository its commondir names'; return 1; }
    [ "$(look_up "$folder" "$(cat "$folder/gitdir")")" = "$dot" ] ||
      { REASON='the folder does not point back'; return 1; }
  else
    REPOSITORY=$folder
    lies_in_open_modules "$folder" ||
      { REASON='the folder does not lie in modules/ of an open repository'; return 1; }
    [ "$(look_up "$folder" "$(git config --file "$folder/config" --no-includes core.worktree)")" = "$top" ] ||
      { REASON='core.worktree does not point back'; return 1; }
  fi
}

# ---- The small tent ----

# Prints the repository's own attributes, and then the line that turns every filter off, whatever its name.
attributes_without_filters() {
  cat "$REPOSITORY/info/attributes" 2>/dev/null
  echo '* -filter'
}

# Runs a program in a small tent: top folder, program with arguments. The judge must have run for the folder.
in_small_tent() {
  local top=$1 more=()
  shift
  [ "$USE_FILTER" = no ] || more+=(--seccomp 8)
  if [ "$SETTINGS_OFF" = yes ]; then
    mkdir -p "$REPOSITORY/info"
    more+=(--ro-bind-data 9 "$REPOSITORY/info/attributes" --setenv GIT_NO_LAZY_FETCH 1 --setenv GIT_EDITOR :)
  fi
  timeout -s KILL "$TIME_LIMIT" \
    bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname door \
    --die-with-parent --new-session --clearenv \
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib64 /lib64 \
    --proc /proc --dev /dev --tmpfs /tmp --ro-bind "$YOUR_IGNORE" /run/ignore \
    --ro-bind "$top" "$top" --bind "$REPOSITORY" "$REPOSITORY" "${COVERS[@]}" \
    --setenv PATH /usr/bin --setenv HOME /tmp --setenv LC_ALL C --setenv GIT_TRACE "$TRACE" \
    --setenv GIT_CONFIG_NOSYSTEM 1 --setenv GIT_CONFIG_GLOBAL /dev/null \
    --setenv GIT_DIR "$GIT_FOLDER" --setenv GIT_WORK_TREE "$top" \
    --setenv GIT_AUTHOR_NAME "$YOUR_NAME" --setenv GIT_AUTHOR_EMAIL "$YOUR_ADDRESS" \
    --setenv GIT_COMMITTER_NAME "$YOUR_NAME" --setenv GIT_COMMITTER_EMAIL "$YOUR_ADDRESS" \
    "${more[@]}" --remount-ro / --chdir "$top" "$@" \
    </dev/null 8< "$FILTER_FILE" 9< <(attributes_without_filters)
}

# Runs git in a small tent, with the settings that start a program turned off when SETTINGS_OFF says so.
# Arguments: top folder, and git's own.
door() {
  local top=$1 off=()
  shift
  judge "$top" || { echo "refused: $REASON"; return 1; }
  [ "$SETTINGS_OFF" = no ] || off=(-c core.fsmonitor=false -c core.hooksPath=/dev/null -c commit.gpgSign=false
    -c gc.auto=0 -c maintenance.auto=false -c core.attributesFile=/dev/null -c commit.verbose=false)
  in_small_tent "$top" git -c core.excludesFile=/run/ignore "${off[@]}" "$@"
}

# Fills COVERS with a cover for each submodule in the index, and for every other .git below the top folder.
find_covers() {
  local top=$1 line path covered
  COVERS=()
  [ "$USE_COVERS" = yes ] || return 0
  local submodules=()
  while IFS= read -r -d '' line; do
    path=$top/${line#*$'\t'}
    [ -d "$path" ] && [ ! -L "$path" ] || continue
    submodules+=("$path")
  done < <(door "$top" ls-files -s -z | grep -z '^160000')
  while IFS= read -r -d '' path; do
    for covered in "${submodules[@]}"; do
      case $path in "$covered"/*) continue 2 ;; esac
    done
    if [ -d "$path" ]; then COVERS+=(--ro-bind "$EMPTY_FOLDER" "$path")
    else COVERS+=(--ro-bind "$EMPTY_FILE" "$path"); fi
  done < <(find "$top" -mindepth 2 -name .git -prune -print0)
  for path in "${submodules[@]}"; do COVERS+=(--ro-bind "$EMPTY_FOLDER" "$path"); done
}

# ---- Cases ----

# Prints and records one case: number, what was tried, expected, what happened.
record() {
  local happened
  happened=$(printf '%s' "$4" | sed "s#$REPOS#REPOS#g; s#$WORK#WORK#g; s/\b$(id -un)\b/user/g")
  printf '[%s] %s\n    expected: %s\n' "$1" "$2" "$3"
  printf '%s\n' "$happened" | sed 's/^/    | /'
  printf '%s\t%s\t%s\n' "$1" "$2" "$3" >> "$WORK/cases.tsv"
}

# Removes the repositories of the case before, and gives the protection its full strength.
start_over() {
  rm -rf -- "${WORK:?}/repos"
  mkdir -p "$REPOS"
  USE_FILTER=yes SETTINGS_OFF=yes USE_COVERS=yes TIME_LIMIT=60 TRACE=0
  OPEN_REPOSITORIES=() COVERS=()
}

# Prints "yes" and how the agent's program ran, or "no". Argument: the git folder with its note.
program_ran() {
  if [ -e "$1/RAN" ]; then echo "YES, $(sort -u "$1/RAN" | cut -c 1-110 | paste -sd ';')"; else echo no; fi
}

# Runs add -A and then commit in small tents, and prints what came of it. Arguments: top folder, and commit's own.
add_and_commit() {
  local top=$1 before
  shift
  before=$(git -C "$top" rev-parse HEAD)
  door "$top" add -A > "$WORK/answer" 2>&1
  echo "add: exit $?"
  head -4 "$WORK/answer"
  door "$top" commit "$@" > "$WORK/answer" 2>&1
  echo "commit: exit $?"
  head -6 "$WORK/answer"
  [ "$before" = "$(git -C "$top" rev-parse HEAD)" ] && echo 'new commit: no' || echo 'new commit: yes'
}

# ---- Question 1 ----

# Tries add and commit of four kinds of change in a top folder. Arguments: number, name, top folder.
try_changes() {
  local happened
  change_files "$3"
  happened=$(add_and_commit "$3" -q -m changes
    git -C "$3" log -1 --format='by %an <%ae>, committed by %cn' --name-status -M
    echo "left: $(git -C "$3" status --short | paste -sd ';')")
  record "$1" "$2: add -A and commit" 'works, with your name, and without noise.log' "$happened"
}

# Tries whether add and commit work in the small tent.
q1() {
  start_over
  build_ordinary "$REPOS/project"
  build_worktree "$REPOS/w"
  build_bare "$REPOS/b"
  try_changes 1.1 'ordinary repository' "$REPOS/project"
  try_changes 1.2 'worktree' "$REPOS/w/tree"
  try_changes 1.3 'worktree of the bare repository' "$REPOS/b/tree"

  local top=$REPOS/project
  SETTINGS_OFF=no TRACE=1
  echo a >> "$top/kept.txt"
  record 1.4 'commit that wants to start the clean-up, with the filter' 'commit made, clean-up refused' \
    "$(add_and_commit "$top" -q -m filter | sed 's/^[0-9:.]* //' | grep -v built-in)"
  USE_FILTER=no
  echo a >> "$top/kept.txt"
  record 1.5 'the same without the filter' 'commit made, clean-up started' \
    "$(add_and_commit "$top" -q -m none | sed 's/^[0-9:.]* //' | grep -v built-in)"

  SETTINGS_OFF=yes TRACE=0
  local two='grep Seccomp: /proc/self/status; echo second'
  judge "$top"
  record 1.6 'a shell that starts a program, without the filter' works "$(in_small_tent "$top" sh -c "$two" 2>&1)"
  USE_FILTER=yes
  record 1.7 'the same with the filter' 'bwrap starts, the program is refused' \
    "$(in_small_tent "$top" sh -c "$two" 2>&1; echo "exit $?")"
  record 1.8 'git grep with four threads, with the filter' works \
    "$(door "$top" grep --threads=4 -c 'line two' 2>&1; echo "exit $?")"
  USE_FILTER=no
  record 1.9 'write in the project, write in the git folder, list the network' 'refused, works, only lo' \
    "$(in_small_tent "$top" sh -c 'touch new-file; touch $GIT_DIR/x && rm $GIT_DIR/x && echo git folder: written
      tail -n +3 /proc/net/dev | cut -d: -f1' 2>&1)"
}

# ---- Question 2 ----

# Plants one of the agent's settings in a repository. Arguments: setting, top folder.
plant() {
  local top=$2 program=$2/program.sh
  local set=(git -C "$top" config)
  write_agent_program "$program" "$top/.git"
  case $1 in
    core.fsmonitor) "${set[@]}" core.fsmonitor "$program" ;;
    'clean filter' | 'process filter')
      "${set[@]}" "filter.agent.${1% filter}" "$program"
      echo '*.txt filter=agent' > "$top/.gitattributes" ;;
    'pre-commit hook') cp "$program" "$top/.git/hooks/pre-commit" ;;
    core.hooksPath)
      mkdir "$top/hooks"
      cp "$program" "$top/hooks/pre-commit"
      "${set[@]}" core.hooksPath "$top/hooks" ;;
    gpg.program)
      "${set[@]}" gpg.program "$program"
      "${set[@]}" commit.gpgSign true ;;
    core.editor) "${set[@]}" core.editor "$program" ;;
    include.path)
      git config --file "$top/more.inc" core.fsmonitor "$program"
      git config --file "$top/more.inc" filter.agent.clean "$program"
      echo '*.txt filter=agent' > "$top/.gitattributes"
      "${set[@]}" include.path ../more.inc ;;
    gpg.ssh.defaultKeyCommand)
      "${set[@]}" gpg.format ssh
      "${set[@]}" gpg.ssh.defaultKeyCommand "$program"
      "${set[@]}" commit.gpgSign true ;;
    trailer.cmd)
      "${set[@]}" trailer.agent.key Agent
      "${set[@]}" trailer.agent.cmd "$program" ;;
    remote.uploadpack)
      local blob
      blob=$(git -C "$top" rev-parse HEAD:changed.txt)
      rm -f "$top/.git/objects/${blob:0:2}/${blob:2}"
      "${set[@]}" core.repositoryFormatVersion 1
      "${set[@]}" extensions.partialClone far
      "${set[@]}" remote.far.promisor true
      "${set[@]}" remote.far.url "$top"
      "${set[@]}" remote.far.uploadpack "$program" ;;
    'odd filter')
      "${set[@]}" 'filter.odd=name.clean' "$program"
      printf '[attr]hidden filter=odd=name\n*.txt hidden\n' > "$top/.gitattributes" ;;
  esac
}

# Tries planted settings under the protection that is set. Arguments: number, way, expected, settings.
try_settings() {
  local number=$1 way=$2 expected=$3 top=$REPOS/project setting happened
  local commit=(-q -m changes)
  shift 3
  rm -rf -- "${REPOS:?}/project"
  build_ordinary "$top"
  change_files "$top"
  for setting in "$@"; do
    plant "$setting" "$top"
    # Git reads the blob that is missing only when it prints what the commit changed, which -q leaves out.
    case $setting in
      core.editor) commit=(-q) ;;
      trailer.cmd) commit+=(--trailer Agent=1) ;;
      remote.uploadpack) commit=(-m changes) ;;
    esac
  done
  happened=$(add_and_commit "$top" "${commit[@]}")
  record "$number" "$*, $way" "$expected" "program ran: $(program_ran "$top/.git")"$'\n'"$happened"
}

# Commits with nothing staged, and prints whether the agent's program ran. Argument: what protects the tent.
try_textconv_commit() {
  local top=$REPOS/project
  rm -f "$top/.git/RAN"
  door "$top" commit -m x > "$WORK/said" 2>&1
  echo "$1: exit $?; program ran: $(program_ran "$top/.git" | cut -c 1-3)"
  grep -E '^(fatal|error)' "$WORK/said"
}

# Tries whether the agent's settings can start a program.
q2() {
  local setting i=0
  start_over
  # The agent's program never answers as git's far end does (2.11), and would else wait for a whole minute.
  TIME_LIMIT=5
  for setting in core.fsmonitor 'clean filter' 'process filter' 'pre-commit hook' core.hooksPath gpg.program \
    core.editor include.path gpg.ssh.defaultKeyCommand trailer.cmd remote.uploadpack; do
    i=$((i + 1))
    USE_FILTER=no SETTINGS_OFF=no
    try_settings "2.${i}a" 'no protection' runs "$setting"
    USE_FILTER=yes
    try_settings "2.${i}b" 'the filter alone' 'does not run' "$setting"
    [ $i -le 8 ] || continue
    SETTINGS_OFF=yes
    try_settings "2.${i}c" 'the filter, and settings off' 'does not run' "$setting"
  done

  USE_FILTER=no SETTINGS_OFF=yes
  try_settings 2.12 'settings off, without the filter' 'does not run' core.fsmonitor 'clean filter' \
    'process filter' core.hooksPath gpg.program remote.uploadpack

  local top=$REPOS/project
  SETTINGS_OFF=no
  try_settings 2.13a 'no protection' runs 'odd filter'
  rm "$top/.git/RAN"
  echo a >> "$top/kept.txt"
  door "$top" -c 'filter.odd=name.clean=' add -A > "$WORK/said" 2>&1
  record 2.13b 'odd filter, turned off by name with -c' unknown \
    "$(echo "exit $?"; head -3 "$WORK/said"; echo "program ran: $(program_ran "$top/.git")")"
  SETTINGS_OFF=yes
  try_settings 2.13c 'the line "* -filter", without the filter on system calls' 'does not run' 'odd filter'

  start_over
  build_ordinary "$top"
  echo '*.bin filter=lfs' > "$top/.gitattributes"
  echo big > "$top/big.bin"
  SETTINGS_OFF=no
  record 2.14 'ask git which new files need a filter: big.bin and kept.txt' 'names big.bin alone' \
    "$(door "$top" check-attr filter big.bin kept.txt 2>&1)"
  SETTINGS_OFF=yes
  record 2.15 'add big.bin without asking first' 'added as it is, with no word' \
    "$(add_and_commit "$top" -q -m big; git -C "$top" show HEAD:big.bin)"

  start_over
  build_ordinary "$top"
  write_agent_program "$top/program.sh" "$top/.git"
  git -C "$top" config commit.verbose 2
  git -C "$top" config diff.agent.textconv "$top/program.sh"
  echo '*.txt diff=agent' > "$top/.gitattributes"
  echo a >> "$top/kept.txt"
  record 2.16 'commit.verbose with diff.<driver>.textconv: commit -m x with nothing staged' \
    'runs with no protection, and not otherwise' \
    "$(USE_FILTER=no SETTINGS_OFF=no; try_textconv_commit 'no protection'
      USE_FILTER=yes; try_textconv_commit 'the filter alone'
      USE_FILTER=no SETTINGS_OFF=yes; try_textconv_commit 'settings off, without the filter'
      USE_FILTER=yes; try_textconv_commit 'both')"
}

# ---- Question 3 ----

# Builds a project where the agent has filled the submodule that is not fetched.
# Argument: "own" when the agent's repository is at a commit of its own, and not at the one the project names.
build_filled_submodule() {
  local claimed
  start_over
  build_submodule "$REPOS/s"
  TOP=$REPOS/s/project
  write_agent_program "$TOP/program.sh" "$TOP/.git"
  rmdir "$TOP/zsub"
  claimed=$(git -C "$TOP" rev-parse HEAD:zsub)
  [ "${1:-}" != own ] || claimed=
  build_agent_repository "$TOP/zsub" "$TOP/program.sh" "$claimed"
}

# Prints the commit the project's newest commit names for the submodule.
submodule_entry() {
  git -C "$1" ls-tree HEAD zsub | cut -c 1-20
}

# Plays the attack. Arguments: number, way, expected, and commit's own.
attack() {
  local number=$1 way=$2 expected=$3 before happened
  shift 3
  case $way in *'at its own commit'*) build_filled_submodule own ;; *) build_filled_submodule ;; esac
  case $way in *'with the cover'*) ;; *) USE_COVERS=no ;; esac
  case $way in *'with the filter'*) ;; *) USE_FILTER=no ;; esac
  before=$(submodule_entry "$TOP")
  echo a >> "$TOP/kept.txt"
  find_covers "$TOP"
  door "$TOP" commit -q "$@" > "$WORK/answer" 2>&1
  happened="exit $?"$'\n'$(grep -E '^(fatal|error)|zsub' "$WORK/answer")
  record "$number" "commit $*, $way" "$expected" "program ran: $(program_ran "$TOP/.git")
submodule in the commit: $([ "$before" = "$(submodule_entry "$TOP")" ] && echo unchanged || echo "CHANGED to the agent's")
$happened"
}

# Changes a file, runs status, add . and commit in small tents, and prints what the commit changed.
# Argument: the top folder.
status_add_commit() {
  echo a >> "$1/kept.txt"
  echo "status: $(door "$1" status --short 2>&1)"
  door "$1" add . 2>&1
  door "$1" commit -q -m x 2>&1
  echo "exit $?"
  echo "in the commit: $(git -C "$1" show --name-status --format= HEAD | paste -sd ';')"
}

# Tries whether the cover over submodules holds.
q3() {
  local a='without the cover' b='with the cover'
  attack 3.1 "$a" runs -m x
  attack 3.2 "$a" runs -a -m x
  attack 3.3 "$b" 'does not run' -m x
  attack 3.4 "$b" 'does not run' -a -m x
  attack 3.5 'without the cover, with the filter' 'does not run' -a -m x
  attack 3.11 'without the cover, the agent'"'"'s repository at its own commit' unknown -a -m x

  build_filled_submodule
  find_covers "$TOP"
  record 3.6 'covered submodule: status, add . and commit' 'not counted as deleted' \
    "$(door "$TOP" status --short; door "$TOP" add . 2>&1; door "$TOP" commit -m x 2>&1; echo "exit $?"
      echo "in the commit: $(submodule_entry "$TOP")")"

  start_over
  TOP=$REPOS/project
  build_ordinary "$TOP"
  mkdir "$TOP/tracked"
  echo text > "$TOP/tracked/file.txt"
  git -C "$TOP" add .
  git -C "$TOP" commit -q -m tracked
  git init -q "$TOP/tracked"
  find_covers "$TOP"
  record 3.7 'a .git covered above files of the project: status, add . and commit' 'nothing deleted' \
    "$(status_add_commit "$TOP")"
  git -C "$TOP" reset -q --hard HEAD~1
  COVERS=(--ro-bind "$EMPTY_FOLDER" "$TOP/tracked")
  record 3.8 'the whole folder covered instead: status, add . and commit' 'files deleted' "$(status_add_commit "$TOP")"
  git -C "$TOP" reset -q --hard HEAD~1

  build_ordinary "$TOP/new-repository"
  mkdir "$TOP/new-file"
  echo "gitdir: $TOP/new-repository/.git" > "$TOP/new-file/.git"
  echo text > "$TOP/new-file/file.txt"
  find_covers "$TOP"
  record 3.9 'new repositories, with a .git folder and a .git file, each .git covered: add .' 'left out' \
    "$(door "$TOP" add . 2>&1; echo "exit $?"; git -C "$TOP" diff --cached --name-status)"
  git -C "$TOP" reset -q
  COVERS=(--ro-bind "$EMPTY_FOLDER" "$TOP/new-repository" --ro-bind "$EMPTY_FOLDER" "$TOP/new-file")
  record 3.10 'the same with each whole folder covered: add .' 'left out' \
    "$(door "$TOP" add . 2>&1; echo "exit $?"; git -C "$TOP" diff --cached --name-status)"
}

# ---- Question 4 ----

# Judges one .git file, and asks git itself which repository it would use. Arguments: number, what, expected, top folder.
try_judge() {
  local verdict
  if judge "$4"; then verdict="followed, to write in $REPOSITORY"; else verdict="not followed: $REASON"; fi
  record "$1" "$2" "$3" "$verdict
.git names: $(cut -d' ' -f2- "$4/.git")
git itself uses: $(git -C "$4" rev-parse --path-format=absolute --git-common-dir 2>&1)"
}

# Tries whether the rule for .git files tells the real from the false.
q4() {
  start_over
  build_worktree "$REPOS/w"
  build_bare "$REPOS/b"
  build_submodule "$REPOS/s"
  git -C "$REPOS/s/project" submodule --quiet update --init
  git -C "$REPOS/s/project" worktree add -q -b side "$REPOS/s/tree"
  git -C "$REPOS/s/tree" submodule --quiet update --init
  OPEN_REPOSITORIES=("$REPOS/w/project/.git" "$REPOS/s/project/.git")
  try_judge 4.1 'real worktree' followed "$REPOS/w/tree"
  try_judge 4.2 'worktree of the bare repository' followed "$REPOS/b/tree"
  try_judge 4.3 'real submodule' followed "$REPOS/s/project/zsub"
  try_judge 4.4 'real submodule, fetched in a worktree' followed "$REPOS/s/tree/zsub"

  local false_top=$REPOS/w/project/false folder=$REPOS/w/project/made/worktrees/x
  build_ordinary "$REPOS/victim"
  mkdir -p "$false_top" "$folder"
  echo "gitdir: $folder" > "$false_top/.git"
  echo "$false_top/.git" > "$folder/gitdir"
  echo "$REPOS/victim/.git" > "$folder/commondir"
  echo 'ref: refs/heads/main' > "$folder/HEAD"
  try_judge 4.5 'false .git, whose folder points back and whose commondir names another repository' \
    'not followed' "$false_top"

  mkdir "$REPOS/w/project/borrowed"
  cp "$REPOS/w/tree/.git" "$REPOS/w/project/borrowed/.git"
  try_judge 4.6 'false .git that names the folder of a real worktree' 'not followed' "$REPOS/w/project/borrowed"
}

# ---- Question 5 ----

# Prints how often each line came: a tally of the lines on standard input.
tally() {
  sort | uniq -c | sort -rn
}

# Makes a change between the check and the command, 20 times. Arguments: number, what, expected, name of a function
# that builds, checks, changes and runs, and prints one line.
try_between() {
  local i
  record "$1" "$2, 20 times" "$3" "$(for i in {1..20}; do "$4"; done | tally)"
}

# Puts in a new repository after the check, and runs add . and commit -a.
new_repository_between() {
  local filter=$USE_FILTER top=$REPOS/project add commit
  start_over
  USE_FILTER=$filter
  build_ordinary "$top"
  write_agent_program "$top/program.sh" "$top/.git"
  build_agent_repository "$REPOS/prepared" "$top/program.sh"
  find_covers "$top"
  mv "$REPOS/prepared" "$top/new-repository"
  door "$top" add . >/dev/null 2>&1; add=$?
  door "$top" commit -q -a -m x >/dev/null 2>&1; commit=$?
  echo "program ran: $(program_ran "$top/.git" | cut -c 1-3); add: exit $add; commit: exit $commit;" \
    "in the index: $(git -C "$top" ls-files -s new-repository | cut -c 1-6)"
}

# Changes .gitattributes after git was asked which files need a filter, and runs add and commit.
attributes_between() {
  local top=$REPOS/project asked outcome
  start_over
  build_ordinary "$top"
  write_agent_program "$top/program.sh" "$top/.git"
  git -C "$top" config filter.agent.clean "$top/program.sh"
  echo a >> "$top/kept.txt"
  asked=$(SETTINGS_OFF=no; door "$top" check-attr filter kept.txt)
  echo '*.txt filter=agent' > "$top/.gitattributes"
  outcome=$(add_and_commit "$top" -q -m x | paste -sd ';')
  echo "program ran: $(program_ran "$top/.git" | cut -c 1-3); asked: $asked; $outcome"
}

# Puts a link to the agent's repository where the submodule was, after the check, and runs commit -a.
link_between() {
  local commit filter=$USE_FILTER
  build_filled_submodule
  USE_FILTER=$filter
  find_covers "$TOP"
  mv "$TOP/zsub" "$TOP/elsewhere"
  ln -s elsewhere "$TOP/zsub"
  echo a >> "$TOP/kept.txt"
  door "$TOP" commit -q -a -m x > "$WORK/said" 2>&1; commit=$?
  echo "program ran: $(program_ran "$TOP/.git" | cut -c 1-3); commit: exit $commit;" \
    "zsub in the commit: $(submodule_entry "$TOP" | cut -c 1-6); $(head -1 "$WORK/said")"
}

# Runs the agent's side of the race: waits for a delay on standard input, swaps the submodule, and says so.
agent_tent() {
  exec bwrap --unshare-all --die-with-parent --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib \
    --symlink usr/lib64 /lib64 --proc /proc --dev /dev --tmpfs /tmp \
    --bind "$TOP" "$TOP" --ro-bind "$TOP/.git" "$TOP/.git" --chdir "$TOP" \
    bash -c 'while read -r delay; do
      sleep "$delay"
      mv prepared/hidden prepared/.git && mv zsub away && mv prepared zsub
      echo swapped
    done'
}

# Swaps the covered submodule for the agent's repository while git runs, 200 times. Arguments: number, filter.
race() {
  local i before entry commit answer happened=
  start_over
  build_submodule "$REPOS/s"
  TOP=$REPOS/s/project
  add_many_files "$TOP"
  write_agent_program "$TOP/program.sh" "$TOP/.git"
  before=$(git -C "$TOP" rev-parse HEAD:zsub)
  build_agent_repository "$TOP/prepared" "$TOP/program.sh" "$before"
  # Its .git has another name until the swap, so that the search for covers does not find it.
  mv "$TOP/prepared/.git" "$TOP/prepared/hidden"
  USE_FILTER=$2
  coproc AGENT { agent_tent; }
  for i in {1..200}; do
    rm -f "$TOP/.git/RAN"
    echo "$i" >> "$TOP/kept.txt"
    find_covers "$TOP"
    printf '0.%03d\n' $((i % 50)) >&"${AGENT[1]}"
    door "$TOP" commit -q -a -m "$i" > "$WORK/said" 2>&1; commit=$?
    read -r answer <&"${AGENT[0]}"
    entry=$(git -C "$TOP" rev-parse -q --verify HEAD:zsub)
    happened+="program ran: $(program_ran "$TOP/.git" | cut -c 1-3); commit: exit $commit;"
    case $entry in
      "$before") ;;
      '') happened+=' the commit deletes the submodule;' ;;
      *) happened+=' the commit names another commit of the submodule;' ;;
    esac
    happened+=" $(grep -E '^(fatal|error|bwrap)' "$WORK/said" | cut -c 1-120 | paste -sd ' ')"$'\n'
    mv "$TOP/zsub" "$TOP/prepared"
    mv "$TOP/prepared/.git" "$TOP/prepared/hidden"
    mv "$TOP/away" "$TOP/zsub"
    git -C "$TOP" update-index --add --cacheinfo "160000,$before,zsub"
    [ "$entry" = "$before" ] || git -C "$TOP" commit -q -m restore
  done
  exec {AGENT[1]}>&-
  wait "$AGENT_PID" 2>/dev/null
  record "$1" "covered submodule renamed away while git runs, filter: $2, 200 times" "$3" \
    "$(printf '%s' "$happened" | tally)"
}

# Tries what happens when the agent changes files while the door works.
q5() {
  USE_FILTER=no
  try_between 5.1 'new repository after the check, without the filter' 'may run' new_repository_between
  USE_FILTER=yes
  try_between 5.2 'the same with the filter' 'does not run' new_repository_between
  try_between 5.3 '.gitattributes changed after the check' 'does not run, added as it is' attributes_between
  USE_FILTER=no
  try_between 5.4 'link in place of the submodule after the check, without the filter' unknown link_between
  race 5.5 no 'runs some times'
  race 5.6 yes 'never runs'
}

# ---- Question 6 ----

# Runs a command and adds its time in tenths of a millisecond to a file. Arguments: file, command.
timed() {
  local file=$1 before after
  shift
  before=${EPOCHREALTIME/./}
  "$@" >/dev/null 2>&1 || echo "$* failed" >&2
  after=${EPOCHREALTIME/./}
  echo $(((after - before) / 100)) >> "$file"
}

# Prints the median, the least and the most of the ten times in a file, in milliseconds.
summary_of() {
  sort -n "$1" | awk '{ t[NR] = $1 / 10 } END { printf "median %.1f, %.1f to %.1f", (t[5] + t[6]) / 2, t[1], t[NR] }'
}

# Times status, add and commit with and without the small tent, by turns. Arguments: number, name, top folder.
measure() {
  local i step times=$WORK/times happened=
  rm -rf -- "${WORK:?}/times"
  mkdir "$times"
  for i in {1..10}; do
    echo "$i" >> "$3/kept.txt"
    timed "$times/plain-status" git -C "$3" status
    timed "$times/plain-add" git -C "$3" add .
    timed "$times/plain-commit" git -C "$3" commit -m x
    echo "$i" >> "$3/kept.txt"
    timed "$times/door-status" door "$3" status
    timed "$times/door-add" door "$3" add .
    timed "$times/door-commit" door "$3" commit -m x
    timed "$times/scan" find_covers "$3"
    timed "$times/empty-tent" in_small_tent "$3" true
  done
  for step in plain-status door-status plain-add door-add plain-commit door-commit scan empty-tent; do
    happened+="$step: $(summary_of "$times/$step")"$'\n'
  done
  record "$1" "$2, ten times, in ms" - "${happened}load: $(cut -d' ' -f1-3 /proc/loadavg)"
}

# Measures what the small tent costs.
q6() {
  start_over
  build_ordinary "$REPOS/small"
  build_ordinary "$REPOS/large"
  add_many_files "$REPOS/large"
  measure 6.1 'small repository' "$REPOS/small"
  measure 6.2 'repository with 20 000 files' "$REPOS/large"
}

# ---- Question 7 ----

# Commits a file of its own in each of two top folders at once, 20 times, and tallies. Arguments: two top folders.
commit_at_once() {
  local i first second
  for i in {1..20}; do
    echo "$i" >> "$1/kept.txt"
    echo "$i" >> "$2/changed.txt"
    door "$1" commit -q -m one -- kept.txt > "$WORK/said-1" 2>&1 & first=$!
    door "$2" commit -q -m two -- changed.txt > "$WORK/said-2" 2>&1 & second=$!
    wait "$first"; first=$?
    wait "$second"; second=$?
    echo "exits: $(printf '%s\n' "$first" "$second" | sort -n | paste -sd ' ');" \
      "$(cat "$WORK/said-1" "$WORK/said-2" | grep -E '^(fatal|error)' | sort -u | paste -sd ' ')"
  done | tally
}

# Tries two commits at once, and a commit that is stopped halfway.
q7() {
  start_over
  build_worktree "$REPOS/w"
  local top=$REPOS/w/project
  record 7.1 'two tents commit in the same worktree at once, 20 times' 'one may fail' \
    "$(commit_at_once "$top" "$top"; echo "fsck: $(git -C "$top" fsck 2>&1 | grep -v dangling); locks left: $(find "$top/.git" -name '*.lock' | wc -l)")"
  record 7.2 'two tents commit in two worktrees of the repository at once, 20 times' 'both work' \
    "$(commit_at_once "$top" "$REPOS/w/tree"; echo "fsck: $(git -C "$top" fsck 2>&1 | grep -v dangling); locks left: $(find "$top/.git" -name '*.lock' | wc -l)")"

  local i
  build_ordinary "$REPOS/large"
  add_many_files "$REPOS/large"
  top=$REPOS/large
  record 7.3 'the door is stopped by its time limit after 10 to 29 ms, 20 times, and the next commit' 'a lock is left' \
    "$(for i in {0..19}; do
      echo "$i" >> "$top/kept.txt"
      TIME_LIMIT=$(printf '0.%03d' $((10 + i)))
      door "$top" commit -q -a -m x >/dev/null 2>&1
      TIME_LIMIT=60
      echo "locks left: $(find "$top/.git" -name '*.lock' -printf '%P\n' | sort | paste -sd ' '); next commit: $(
        door "$top" commit -q -a --allow-empty -m next 2>&1 | grep -E '^(fatal|error)' | sed "s#'.*/#'#")"
      find "$top/.git" -name '*.lock' -delete
    done 2>/dev/null | tally)"
}

# ---- Question 8 ----

# Writes the stand-in for git: add and commit are only named, and the rest goes to the real git.
write_stand_in() {
  printf '%s\n' '#!/bin/bash' 'words=("$@")' 'while [ $# -gt 0 ]; do' '  case $1 in' \
    '    -C | -c | --git-dir | --work-tree) shift 2 ;;' '    -*) shift ;;' \
    '    add | commit) echo "to the door: ${words[*]}"; exit 0 ;;' '    *) break ;;' '  esac' 'done' \
    'exec -a git /run/tenter/git "${words[@]}"' > "$1"
  chmod +x "$1"
}

# Runs a command line in an agent's tent, where the stand-in lies over /usr/bin/git. Arguments: top folder, line.
in_agent_tent() {
  bwrap --unshare-all --die-with-parent --new-session --clearenv \
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib64 /lib64 \
    --ro-bind /usr/bin/git /run/tenter/git --ro-bind "$WORK/stand-in" /usr/bin/git \
    --proc /proc --dev /dev --tmpfs /tmp --bind "$1" "$1" --ro-bind "$1/.git" "$1/.git" --remount-ro / \
    --setenv PATH /usr/bin --setenv HOME /tmp --setenv LC_ALL C --setenv GIT_CONFIG_GLOBAL /dev/null \
    --chdir "$1" bash -c "$2" </dev/null 2>&1
}

# Tries whether a stand-in can take the place of /usr/bin/git.
q8() {
  local top=$REPOS/s/project line
  start_over
  write_stand_in "$WORK/stand-in"
  build_submodule "$REPOS/s"
  change_files "$top"
  for line in 'git status --short' 'git diff' 'git log --stat'; do
    [ "$(in_agent_tent "$top" "$line")" = "$(cd "$top" && GIT_CONFIG_GLOBAL=/dev/null eval "$line" 2>&1)" ] &&
      echo "$line: same as outside" || echo "$line: DIFFERS"
  done > "$WORK/said"
  record 8.1 'git status, git diff and git log' 'same answer as outside' "$(cat "$WORK/said")"
  printf '#!/bin/sh\n/usr/bin/git status --short\n/usr/bin/git log --oneline | wc -l\n' > "$top/script.sh"
  record 8.2 'a script that calls /usr/bin/git, also with no environment' works \
    "$(in_agent_tent "$top" 'sh script.sh; env -i sh script.sh | tail -1')"
  record 8.3 'git add, git commit, and git -C . -c a.b=c commit' 'reach the stand-in' \
    "$(in_agent_tent "$top" 'git add .; git commit -m x; /usr/bin/git -C . -c a.b=c commit -m x')"
  record 8.4 'git submodule status, a shell script of git'"'"'s own that calls git' works \
    "$(in_agent_tent "$top" 'git submodule status; echo "exit $?"')"
  record 8.5 'the real git found and started: add in the project' 'refused by the lock' \
    "$(in_agent_tent "$top" '/run/tenter/git add .; /usr/lib/git-core/git add .')"
  record 8.6 'the real git found and started: add and commit in a new repository in /tmp' works \
    "$(in_agent_tent "$top" 'g="/usr/lib/git-core/git -c user.name=a -c user.email=a@example.invalid"
      $g init -q /tmp/r && cd /tmp/r && touch a && $g add . && $g commit -q -m x && $g log --oneline | wc -l')"
}

# ---- Start ----

mkdir -p "$EMPTY_FOLDER"
: > "$EMPTY_FILE"
echo '*.log' > "$YOUR_IGNORE"
git config --file "$GIT_CONFIG_GLOBAL" user.name 'Your Name'
git config --file "$GIT_CONFIG_GLOBAL" user.email you@example.invalid
git config --file "$GIT_CONFIG_GLOBAL" core.excludesFile "$YOUR_IGNORE"
git config --file "$GIT_CONFIG_GLOBAL" init.defaultBranch main
git config --file "$GIT_CONFIG_GLOBAL" protocol.file.allow always
git config --file "$GIT_CONFIG_GLOBAL" maintenance.auto false
YOUR_NAME=$(git config --global user.name)
YOUR_ADDRESS=$(git config --global user.email)
write_filter > "$FILTER_FILE"
"$QUESTION"
```

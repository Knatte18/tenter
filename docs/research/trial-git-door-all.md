# Trial: the git door with every command and many kinds of repository

Does the git door do the same as git outside, for every command it can take and in every kind of repository,
and where it does not, does the agent get told what to do?

```yaml
status:   open
outcome:  open; the door does the same as git outside in nearly all cases, but a git folder that lies apart from its checkout is not locked, a partial clone can lose a file, some settings are passed over in silence, and a repository that borrows objects is slow with 40 tents
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 30 GB of memory and 33 GB of swap
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built once from commit 220f607; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1
method:   scripts that ran each case in a real tent and again outside in the same repository at the same path, and compared the two; throwaway camps on a machine that was busy with other work
```

## The answer

**Nearly always yes.**
Every command and option in [the list](../design/git.md#options-the-door-takes) was run, 288 cases.
The 285 cases of commands that the door takes were run with success and failure.
The other 3 were commands that only ask, such as `git status`, with success alone.
Each left the same commits, files, index and settings as git outside, but for what the design says is different.
Every error of git gave an error through the door too, though with other words and in a few cases another exit code.
Names of any bytes, messages up to 1 MB, a file of 500 MB and 20 000 new files work.
Ten tents and a git outside that committed in one worktree lost no commit.

**Thirteen faults were found.** The sign after each is the handle of the entry that holds it.

Three of them can cost something:

1. **An agent can write in a git folder that `git init --separate-git-dir` has put in an opened folder** (T16).
   It made a hook and changed the settings there, and nothing warned.
   This breaks [the promise](../design/limits.md#promised) that it cannot change a `.git` that lay there at the start.
   In an ordinary repository and in a bare one with a worktree, the same was refused.
2. **In a partial clone, `git restore`, `git checkout` and `git switch` can remove a file and then fail** (T15).
   The door fetches no missing object, and finds out too late that one is missing.
   [The limits](../design/limits.md#commits) say that such a command can stop halfway when git itself fails,
   but they do not name a partial clone, and here the missing object could be found before any file is changed.
3. **A repository that borrows objects is very slow with many tents** (T15).
   With 40 tents over 30 worktrees, and 5 to 6 s between commits,
   a `git add` took 14.4 s in the median, against 0.17 s in an ordinary repository.
   With under 1 s between commits, it took 6.9 s against 1.6 s.
   The first figure rests on 44 commands and was taken while tents were still being started
   ([case 7](#case-7-40-tents-and-borrowed-objects)).

In three, the result differs from outside and nobody is told:

4. **Your own settings for content do not count**, such as `core.autocrlf` in `~/.gitconfig` (T15).
   The commit then holds other line ends or file modes.
   The encoding of a message and the form of a conflict differ too, by settings that T15 does not list.
   The design does not say so of any of these.
5. **The attributes file that a repository names in `core.attributesFile` does not count**,
   nor does its `commit.cleanup` (T15).
6. **`git status` in a tent lists files that your own ignore file names**, and `git add` then calls them ignored (T15).

In seven, the refusal is right or to be expected, but its text is wrong or leads nowhere:

7. A file whose attribute names a filter that no setting describes is left out as in need of a program (T15).
8. When the repository that lends objects is closed, git says `bad object HEAD`, and tenter says nothing (T15).
9. In a submodule that is not fetched, the door says that the folder lies in itself (T15).
10. `git merge --continue` and `--abort` send the agent out of the tent, though `git commit -m` and `git reset --hard` work (T15).
11. `git cherry-pick -m 1` says to leave `-m` out, and is then refused for the lack of it (T15).
12. The warning about `GIT_AUTHOR_DATE` speaks of the name on the commit and not of its time (T15).
13. When `.git` is a link, `tenter run` says to remove the link, which leaves a folder without a repository (T16).

## How it was run

- **Each case was set up twice from one copy**, at the same path and with the same dates.
  One ran in a new tent and one outside, with the same user settings.
- **Compared were** the exit code, the output, and what was left:
  the commits with their names and messages, branches, tags, the index, `git status`, the log of `HEAD`,
  the settings, locks, what was under way, and the mode, target and checksum of each file.
  Hashes in the output were not compared, since the times of new commits differ.
- **The policy** opened the project for writing, closed `.env`, and listed the pack `git` and all fourteen words under `git`.
- **Cases 1 to 5 ran in up to eight camps at once**, with one tent in each.
- **The first run of the kinds of repository, the settings and the refused options was thrown away**,
  since a mistake in the script left a file in each repository and gave some of them the settings of another case.
  They ran once more after the mending. Nothing else was repeated.
- **The commands ran for about six minutes together.**

| Part | Load average over one minute | Least memory available |
| --- | --- | --- |
| Case 1 | 22 | 15.9 GB |
| Cases 2 to 5, first run | 23 to 39 | 13.8 GB |
| Cases 2 and 3 again, and more kinds | 16 to 20 | 15.0 GB |
| A file of 500 MB, 20 000 files and a growing file | 13 to 15 | 15.2 GB |
| Case 6 | 24 at the end | Not read |
| Case 7, borrowing repository | 25 to 53 | 12.9 GB |
| Case 7, ordinary repository | 35 to 51 | 15.2 GB |

In case 6 the memory was not read, though it should have been, each second. Its ten tents ran for about 40 s.
Other trials of tenter and other work ran on the machine all the time, and their share was not measured.

## Case 1: every command and option

Expected in each row: the same as outside, but for what [git.md](../design/git.md) says.
"Same" covers the exit code and all that was left.
A row holds every option in [the list](../design/git.md#options-the-door-takes), short and long, and failures that git itself gives.

| Command | Cases | Failures tried | What happened |
| --- | --- | --- | --- |
| `git add`, `git stage` | 35 | A missing file, one outside the repository, an ignored one, a wrong mode, no path | Same |
| `git commit` | 36 | Nothing staged, a missing path or message file, `-m` with `-F`, `-a` with paths, a conflict | Same |
| `git rm` | 21 | A changed, staged, unknown or missing file, a folder without `-r` | Same |
| `git mv` | 18 | Over a file, a missing or unknown source, into itself, out of the repository | Same |
| `git restore` | 18 | A missing or unknown file, a wrong source, a conflict | Same |
| `git reset`, with and without paths | 19 | A wrong commit, `--soft` with paths | Same, but the log of `HEAD` has the full hash in place of a name such as `HEAD~1` |
| `git checkout` | 28 | A branch that is not there, one that exists, a bad name, changes in the way | Same, with the exceptions below |
| `git switch` | 24 | The same, and a tag without `--detach` | Same, but it notes no branch to follow, as the design says |
| `git branch` | 22 | A bad name, one that exists, a wrong start | Same, also for the lists in the tent |
| `git tag` | 17 | A bad name, one that exists, a wrong start, no message | Same |
| `git revert` | 11 | A conflict, changes in the way, a wrong commit | Same |
| `git cherry-pick` | 16 | A conflict, a second one during the first, an unknown file in the way | Same, but one whose change is there already is refused, as the design says |
| `git clean` | 11 | Without `-f`, a missing path | Same |
| `git merge --ff-only` | 9 | Branches that have parted, a wrong name, a file in the way | Same |
| `git status`, `log`, `diff`, `show`, `blame`, `grep`, `fsck` and others that only ask | 3 | None | Same |

- **The exit code differs in three errors:** 128 in place of 1 for a wrong name with `git checkout` and `git merge`,
  and for a `git cherry-pick` whose change is there already.
- **Two forms of `git checkout` work outside and are refused in the tent**: without a name, and with a file but no `--`.
  The design names the second one, and both answers say what is missing.
- **After a conflict**, the answer names `git commit -m` and `git reset --hard` in place of git's own advice. Both then worked.

**Options that the door does not take.** 18 lists with 195 commands were run.

| What was tried | Expected, from [git.md](../design/git.md) | What happened |
| --- | --- | --- |
| Options outside the list, such as `--amend`, `-p`, `--author`, `-D` and `-C` | Refused | Refused. The answer says what to do instead, or names all the options that count |
| `git cherry-pick -m 1`, `git revert -m 1` | Refused with advice that helps | **The advice leads to the next refusal** (fault 11) |
| `git stash`, `rebase`, `config`, `remote`, `worktree`, `bisect`, `gc`, `fetch` and `pull` | Fail, with a line that names the commands of the tent | They did |
| An alias | The line says to write the command out | It did |
| `GIT_LITERAL_PATHSPECS`, `GIT_ICASE_PATHSPECS`, `:(attr:foo)` | Refused with the reason | They were |
| `GIT_AUTHOR_NAME`, `GIT_AUTHOR_DATE` | Not used, and one line says so | So it was, but **the reason given for a time is that of a name** (fault 12) |
| `GIT_DIR`, `GIT_INDEX_FILE`, `--git-dir`, `--work-tree` | The real git runs in the tent | It did, and failed with git's words alone: `Read-only file system` |

## Case 2: kinds of repository

In each, one tent ran `git status`, changed and made a file, `git add -A`, `git commit -m`, `git status`, `git restore`,
`git switch` to a branch, back, and to a new one.
Expected in each row: the same as outside, by [what the door does](../design/git.md#the-git-door).

| Kind | What happened |
| --- | --- |
| An ordinary one | Same |
| A linked worktree, and its main checkout | Same |
| A worktree inside the main checkout, and that checkout | Same |
| A worktree of a bare repository, and one with settings of its own | Same |
| A project with a submodule, fetched | Same for its own files. A new commit in the submodule cannot be staged in the project: it is left out and named, as the design says |
| In the submodule itself, also when it was fetched in a worktree | Same |
| A submodule that is not fetched, from the project | Same |
| The same, from its empty folder | Refused, but **the text cannot be understood** (fault 9) |
| A submodule in a submodule | Same, but `git switch` to a branch without the inner one is refused, as the design says |
| One that borrows objects from an opened one | Same. For the time, see [case 7](#case-7-40-tents-and-borrowed-objects) |
| One that borrows from a closed one | Only `git add` works. **Nothing says why** (fault 8) |
| A shallow one | Same |
| A sparse one, also with a sparse index, and with files outside what is checked out | Same |
| One with SHA-256, one with `reftable`, one with a split index | Same |
| One after `git gc`, with a commit graph and an index of packs, and one with `feature.manyFiles` | Same |
| A partial clone, for files whose objects are there | Same |
| A partial clone, for files whose objects are missing | **Fails, and can remove a file** (fault 2), as below |
| An empty one with no commit | Same |
| A detached `HEAD` | Same |
| One whose git folder was put elsewhere by `git init --separate-git-dir` | Same, since the real git does it in the tent: **the git folder is not locked** (fault 1) |
| One whose `.git` is a link | No tent starts, and **the advice would leave no repository** (fault 13) |

**A partial clone.** Outside, git fetches what is missing, and each of these works.

| Command in the tent | What happened |
| --- | --- |
| `git restore --source=side a.txt` | Exit code 255, `unable to read sha1 file of a.txt`, and `a.txt` is gone |
| `git checkout side -- a.txt` | The same, and the index has the content that is missing, so a plain `git restore a.txt` fails too |
| `git switch side` | Exit code 128. The branch stays, but a file that only it has is gone, until `git restore` brings it back |
| `git reset --hard side`, `git cherry-pick side` | Exit code 128, and nothing is changed |
| `git show side:a.txt`, `git diff side` | Exit code 128, since git cannot write in `.git/objects` |

**Something that was begun outside:**

| Under way | What was done in the tent | Expected | What happened |
| --- | --- | --- | --- |
| A merge with a conflict | A commit too early, `switch`, `restore`, then solve, `add` and `commit -m` | As outside | Same |
| The same | `git reset --hard` | As outside | Same |
| The same | `git merge --continue` and `--abort` | Refused with advice that helps | **The advice sends the agent out** (fault 10) |
| A merge without a conflict, not yet committed | `switch`, `commit -m` | As outside | Same |
| A merge that has set changes aside | `commit`, `switch`, `reset --hard` | [Refused](../design/git.md#the-git-door) | Refused, and the text says that someone outside must conclude it |
| A rebase with a conflict, and one stopped to edit | `add`, `commit -m`, `switch`, `restore` | As outside | Same |
| The same | `git rebase --continue` and `--abort` | Fail, with the line about the lock | They did |
| A cherry-pick or a revert with a conflict | As for the merge | As outside | Same |
| The same | `--continue`, `--abort`, `--skip`, `--quit` | The first three refused, the last as outside | They were |
| A bisect | `add`, `commit`, `restore`, `switch` | As outside | Same. `git bisect good` fails with the line about the lock |

## Case 3: settings

| Setting | Expected | What happened |
| --- | --- | --- |
| `includeIf` with `gitdir` and `onbranch` in your settings, `include.path` in the repository | They count, by [git.md](../design/git.md#new-repositories) | They did |
| Signing on, in the repository and in your settings | [Never signs](../design/git.md#the-git-door) | Commits and tags were made without a signature |
| `commit.template` | Not used with `-m`, as outside | Same. Without `-m`, the answer says to use it |
| Hooks in the repository, and through its `core.hooksPath` | Skipped and named | They were. A commit that a failing hook stops outside is made, and the hook is named |
| Hooks through `core.hooksPath` in your settings | Only those of the repository are named | They were skipped, and not named |
| A filter, required or not | The file is left out and named, and `switch` is refused | So it was |
| A filter named in the attributes that no setting describes | Taken, as outside | **Left out, as if it needed a program** (fault 7) |
| `core.autocrlf` and `core.safecrlf` in the repository | They count | They did |
| `core.autocrlf` in your settings | Not said | **Does not count, and nobody is told** (fault 4) |
| `core.fileMode`, off in the repository | Counts | It did |
| `core.fileMode`, off in your settings alone | Not said | **Does not count** (fault 4) |
| An attributes file of yours, named or in its usual place | Not said | **Does not count** (fault 4) |
| `info/attributes` | Counts | It did |
| `core.attributesFile` in the repository, with a file inside it and one outside | Counts, as [the rooms](../design/git.md#the-git-door) read | **Does not count** (fault 5) |
| `commit.cleanup` in the repository and in your settings | Not said | **Does not count** (faults 4 and 5) |
| An ignore file of yours, named or in its usual place | Counts for the door | It did, but **`git status` in the tent does not know it** (fault 6) |
| An ignore file outside the tent that the repository names | [Does not count](../design/limits.md#commits) | It did not |
| `info/exclude`, `status.showUntrackedFiles`, `core.commentChar`, and `i18n.commitEncoding` in the repository | They count | They did |
| `i18n.commitEncoding` and `merge.conflictStyle` in your settings | Not said | **Does not count** (fault 4). The message is stored as UTF-8, and a conflict has git's usual form |
| No name or address | A text that says what to set | It did |

## Case 4: names and content

Expected: the same as outside, but for what [the door leaves out](../design/git.md#what-the-doorman-leaves-out).

| What | What happened |
| --- | --- |
| Names with spaces, line breaks, tabs, quotes, `*`, `:`, `#`, `\`, other letters, bytes that are no UTF-8, 255 letters, a leading dash, and two that differ only in case | Same for `add`, `commit`, `rm`, `mv`, `restore`, `switch`, `clean` and lists of paths |
| A file of 500 MB that does not compress | Same. `git add` took 13.6 s, and 12.2 outside |
| 20 000 new files | Same. `git add` took 1.0 s, and 0.6 outside. `git switch` away from them took 0.4 s, and 0.2 outside |
| A file of 60 MB that grew while it was added | Added and committed, and `git fsck` found no fault. The two runs caught it at different lengths |
| Links inside the project, to nothing, and by a full path | Same |
| Links that lead out | Left out of `add`, and `switch` to a branch with one is refused. Both name where the link leads |
| Changed modes, a file in place of a folder or link, and the other way round | Same |
| A file and a folder that may not be read, a pipe, an empty folder, a second name for a file | Same |
| A new repository in the project | Left out and named. Outside, git adds it as a submodule |
| `.env`, closed, new and already in git | Left out and named. A `git switch` that would change it is refused |
| A file behind a link to a folder | Same |

## Case 5: messages

Expected: the same as outside, by [git.md](../design/git.md#the-git-door).

| Message | What happened |
| --- | --- |
| `-m`, several `-m`, 500 of them, `-F` with a file, a relative one, one with `-C`, standard input, `/dev/stdin` and `<(...)` | Same |
| 1 MB in lines and in one line, from a file and from standard input, and for a tag | The same message is stored. The answer of `git commit` is cut, and says so |
| 4.3 MB | Refused, with the most that a file can hold. Outside it works |
| Empty, only spaces, and standard input that is empty | Same: git refuses it |
| Without a message, also with `GIT_EDITOR` | Refused with exit code 128, where git ends with 1, and the answer says to use `-m` |
| Blank lines, `#` at the start of a line, `\r\n`, a zero byte, bytes that are no UTF-8, quotes, `$`, a leading dash, emoji | Same |

## Case 6: many at once in one worktree

Ten tents each added and committed a file of their own eight times,
while a git outside did so 60 times in the same worktree.

| What was looked at | Expected | What happened |
| --- | --- | --- |
| Commits that the tents were told of | [One command at a time](../design/git.md#the-git-door), and none lost | 80 of 80 were made and stand in the history, each with its own file and no other |
| Commands of the tents that failed | Git's own message when the git outside has the lock | None failed |
| The git outside | Does not wait with the tents | 42 of its 60 commits were made. The others failed with git's own `index.lock: File exists` |
| `git fsck`, and locks left | No fault, none | No fault, none |

- A `git add` took 2.4 s in the median and 3.4 s at most, and a `git commit` 2.3 and 3.5, with the wait for the other tents.
- **Git's message to the user outside ends with the advice to remove the lock by hand.**
  That is wrong while a tent commits, and is the same with two ordinary gits. The design names only the other direction.

## Case 7: 40 tents and borrowed objects

[An earlier trial](scale-trial.md#what-the-later-trial-did-not-try) left out a repository that keeps every checkout in the room.
Here a repository with 2000 small files had 30 worktrees, all opened by the policy.
40 tents each added and committed a file of their own.
The ordinary repository was a full clone of the same source. Its run came after, and was as loaded.

Times are in milliseconds, as median, 95 % and slowest.

| Pause between commits | Command | Borrows objects | Ordinary |
| --- | --- | --- | --- |
| 5 to 6 s, for 30 s | `git add` | 14 429, 25 331, 26 345 | 165, 1491, 2645 |
| | `git commit` | 12 930, 20 886, 23 840 | 199, 1425, 2070 |
| Under 1 s, for 15 s | `git add` | 6919, 13 201, 13 732 | 1596, 4236, 4820 |
| | `git commit` | 5987, 12 676, 13 154 | 1922, 3574, 4875 |

- **The slow times fit the checkouts in the room**, which [the design](../design/git.md#the-git-door) keeps there on purpose.
  Only the repository that lends is needed (fault 3).
  That the checkouts are the cause is concluded from the design
  and from [the earlier trial](scale-trial.md#why-the-git-door-gets-slow), and was not measured apart here.
- **Nothing failed or was lost**: 103 commits with borrowed objects and 354 without, all in the history. No lock was left.
- The times hold the wait for a turn, since ten worktrees had two tents each.
- The first step with borrowed objects rests on 44 commands of each kind.
  Its tents were also being started then, so the second step can be the faster one.
- `--write` with one worktree gives a tent fewer places. It was not tried here.

## Ideas

- When the shim becomes the real git because of `GIT_DIR` or `--git-dir`, and `.git` is locked,
  one line could say so. Git's `Read-only file system` does not tell the agent to leave the variable out.
- The answer about a changed submodule could say that someone outside must stage it.

## Not tried

- **A hook or a setting that an agent leaves in a git folder that lies apart, started by a git outside.**
  Only that the agent can write there was shown.
- **Hooks that the settings name**, which came with git 2.54. The version here does not have them.
- **Git LFS itself**, which is not installed here. A filter of the trial's own stood in for it.
- **`includeIf` with `hasconfig`**, and other things that [limits.md](../design/limits.md#commits) names as known.
- **Each command in each kind of repository.** The kinds had the five commands of the question and `git switch -c`,
  and the other commands ran in an ordinary repository, and some in a merge, a partial clone or a submodule.
- **A partial clone where the server is gone also outside**, and a shallow one that is made deeper.
- **A file that is replaced or cut short while it is added.** Only one that grows was tried.
- **More than ten tents in one worktree**, and a git outside that switches branches meanwhile.
- **Case 7 for a repository whose settings include a file**, or name an attributes or ignore file.
  By the design it keeps every checkout too.
- **A failure of the commands that only ask**, such as `git status`, in case 1.
- **A terminal.** All output went to files, so colours and pagers were not seen.
- **Another version of git, another file system** and a quiet machine.

## What was left

After the last part, no process ran from the trial's folder or worked in it, by the program and the folder of each process in `/proc`.
No mount named it, no socket lay in it, and no lock file was left in its repositories.
`tenter camps` listed none of its camps, which also means that their marks in the runtime folder were gone.
No empty protected folder, such as `.vscode`, was left in its projects.
The trial's folder was then removed. Other camps on the machine were not touched.

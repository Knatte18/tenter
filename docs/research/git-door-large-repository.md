# Measurement: why the git door takes longer in a large repository

[The measurement of everyday use](everyday-use-bench.md#2-work-without-a-model) found that
[the git door](../design/git.md#the-git-door) adds more to a command in 5 000 files than in 200.
What in the git guard grows with the number of files, and can it be cut?

```yaml
status:   answered 2026-12-30
outcome:  most of what an add took longer was one question, git ls-files --modified, which for a path in the top folder looks at every file that git knows, and for a path in a folder only at the known files below it, so the gain is smaller there. The guard now asks git diff-files, and looks for other repositories while git lists its files. With 50 000 files a git add of one file went from 209 to 301 ms down to 92 to 97 ms, and with 5 000 from 52 to 103 ms down to 39 to 42. A commit of what is staged does not ask that question and showed no clear gain as a whole, 109 ms before and 111 after in the second series with 50 000 files
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, ext4 on an NVMe disk
tools:    tenter at a9d6e44, without and with the change; bubblewrap 0.11.1, git 2.53.0, Rust 1.100.1
method:   a small program that calls the guard's own code, in throwaway repositories of 200, 5 000 and 50 000 files, on a machine that was busy with other work
```

All times are medians in milliseconds, with the shortest in brackets.

## Where the time went

11 rounds before the change, at a load average of about 27 to 30.
Each question is timed from the guard, in a room that is made already:

| Part | 200 files | 5 000 files | 50 000 files |
| --- | --- | --- | --- |
| Make the room for questions, and ask for the settings | 27 (16) | 28 (12) | 34 (14) |
| `git ls-files --stage`: which files git knows | 4.1 (1.9) | 4.7 (2.8) | 26 (17) |
| Go through the folders for other repositories | 0.2 (0.2) | 4.2 (2.7) | 38 (26) |
| **`git ls-files --modified --deleted --others` for one path: what an `add` would take** | 3.5 (2.7) | 21 (16) | 161 (141) |
| The same for the whole checkout | 3.7 (2.2) | 23 (20) | 208 (162) |
| The room for the command, with `git add` of one file | 30 (16) | 35 (19) | 69 (39) |
| The room for the command, with `git commit` | 41 (18) | 51 (25) | 110 (66) |

- **`git ls-files --modified` looks at every file that git knows, one after the other**,
  when a path asked for lies in the top folder, or when the paths share no folder.
  Otherwise it looks only at the known files below the folder that the paths share.
  `git add` itself looks only at the files of the path.
- The rooms take the same time in every size. What grows in the last two rows is git's own work.

## What was changed

1. **`git diff-files` tells which known files have changed**, and `git ls-files --others` alone tells which are new:

   | Question | 200 files | 5 000 files | 50 000 files |
   | --- | --- | --- | --- |
   | `git diff-files` for one path | 3.3 (2.0) | 4.7 (2.6) | 12 (6.6) |
   | `git ls-files --others` for one path | 4.0 (1.9) | 4.1 (2.1) | 11 (6.9) |
   | `git diff-files` for the whole checkout | 4.2 (2.5) | 11 (5.5) | 50 (35) |
   | `git ls-files --others` for the whole checkout | 4.0 (2.3) | 8.3 (5.8) | 59 (45) |

2. **The guard goes through the folders while `git ls-files --stage` runs**, on a thread of its own.

One thing differs: `git diff-files` also names a file that has a new time and the same content as git holds.
When such a file needs a filter, it is now named as left out, and before it was not;
a file that its filter changes, as with Git LFS, was named before too, since the guard asks with the filters off.
Git finds nothing to add in any other such file,
but a path that holds one beside files that are left out now counts as having something to take,
so git runs, and an `add` of it ends with 0 and not 1.

## What it gave

Two series of 8 rounds with each build, by turns, at load averages between 17 and 26:

| Command through the guard | Before, series 1 and 2 | After, series 1 and 2 |
| --- | --- | --- |
| `git add` of one file, 200 files | 67 (32), 33 (27) | 35 (30), 32 (29) |
| `git add` of one file, 5 000 files | 103 (58), 52 (46) | 39 (31), 42 (35) |
| `git add` of one file, 50 000 files | 301 (231), 209 (188) | 92 (82), 97 (89) |
| `git commit`, 200 files | 70 (36), 34 (28) | 35 (29), 36 (26) |
| `git commit`, 5 000 files | 76 (44), 43 (36) | 39 (32), 45 (33) |
| `git commit`, 50 000 files | 194 (124), 109 (105) | 102 (90), 111 (99) |

- **The machine was busier in the first series before the change**, so the second is the fairer comparison.
- **An `add` gains the most.** With 50 000 files it took 112 ms less in the second series.
- **A `commit` of what is staged does not ask what has changed**, and gains from the second change alone.
  `git ls-files --stage` and the folders took 63 and 42 ms together before it with 50 000 files, and 32 after it.
  The whole `commit` in the second series does not show that gain.
- Outside, `git add` took 21 to 34 ms with 50 000 files, and `git commit` 31 to 50.

## What still grows

With 50 000 files, git's own work in the room for the command is the largest part that grows.
Then come `git ls-files --stage` and the folders, at about 32 ms for both together.
The guard needs them to find submodules and new repositories.

## How it was measured

- The repositories held small text files, 20 in each folder, and one more file that was changed before each `add`.
- The list of the tent was a short one: `/usr` and the project. The shim, the socket and the daemon are in no figure.
- One round went before the timed ones and was not counted. The sizes took turns within a round.
- Where the changed file of the timed `add` lay was not recorded.
  The gain is smaller for a path in a folder, as plain git shows on the same machine
  in a repository of 50 001 files, all but one of them in 2 500 folders of 20.
  These are 11 rounds for one changed file, at a load average of about 9:

| Path asked for | `git ls-files --modified --deleted` | `git diff-files` |
| --- | --- | --- |
| A file in the top folder | 53 (47) | 8.6 (7.6) |
| A file in a subfolder | 7.5 (6.8) | 8.2 (6.8) |

## What was not tried

- `git commit -a` as a whole, and an `add` of many paths: only their questions were timed.
- A quiet machine, a disk that had not been read yet, and another file system.

# Measurement: what the git door costs

How much time does [the git door](../design/git.md#the-git-door) add to `git add` and `git commit`, against ordinary git,
where does that time go, and what happens when many tents commit at once?

```yaml
status:   open
outcome:  open; the door added about 0.2 s to a command, and seconds with 40 busy tents, nearly all of it for mounts that git does not need; leaving out the programs halves the time or better
date:     2026-12-27
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory, ext4 on an NVMe disk
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, processor governor powersave
tools:    git 2.53.0, bubblewrap 0.11.1, Go 1.26.8
method:   the Go package at the end, in real camps and tents on throwaway repositories, on a machine that was busy with other work
```

## After the programs were left out

The small tents now leave out the listed programs and the links to them,
except those that [the design](../design/git.md#the-git-door) keeps, and keep all else that the asking tent has.
The rest of this report describes the door before that change.
**A small tent has 22 places in place of 254. An `add` or a `commit` takes about half the time with one tent,
and between a seventh and a half of it with 40.**

These are medians, with both ways in the same run. Each part ran twice.

| Tents | Load | `add`, all places | `add`, no programs | `commit`, all places | `commit`, no programs |
| --- | --- | --- | --- | --- | --- |
| 1 | 14 to 38 | 292 ms | 137 ms | 280 ms | 140 ms |
| 1 | 37 to 31 | 557 ms | 261 ms | 469 ms | 233 ms |
| 40 | 21 to 60, then 53 to 56 | 14.1 s | 6.3 s | 19.1 s | 3.8 s |
| 40 | 46 to 62, then 56 to 52 | 19.7 s | 4.1 s | 18.9 s | 2.7 s |

- With 40 tents, the commits in a second rose from 1.0 to 4.0 in the first run and from 1.0 to 6.0 in the second.
  No command failed, and no commit was lost.
- The trial below, with 8 places, gained more: to 0.41 of the time for an `add` with one tent, where this is 0.47,
  and to 1.9 s with 40 tents.
  The 14 places more are part of that. The machine was also busier now, so the two do not compare directly.
- Finding out what to leave out takes about 2 ms for each command.
- One tent took turns, 30 times each, as in `TestBenchFew`.
  With 40 tents, each in a repository of its own, each way ran as one block, as in `TestBenchRepositories`,
  but with three rounds in place of five and without the other numbers of tents.
  The first load in such a row is that of the block with all places, and the second that of the block without programs.

## Answers

1. **The door adds about 180 to 270 ms to an `add` and 150 to 210 ms to a `commit`**, where git itself takes 2 to 3 ms.
   That is in the quieter runs. With the machine busier, it added 0.4 to 1.1 s.
2. **The number of files matters little.** 20 000 files in place of 10 add about 40 ms to an `add` and 60 to a `commit`,
   by [the parts that grow with the files](#where-the-time-goes). Ordinary git pays a part of that too.
   The whole commands differed by 28 to 100 ms in two runs.
3. **The number of tents matters a lot.**
   With 40 tents that commit without a pause, the median `add` took 4.8 and 18.9 s in the two runs with worktrees,
   and 18.1 and 20.2 s in the two with repositories.
   A `commit` took 3.9 and 16.1 s, and 13.7 and 17.2 s.
   Three of the four runs lie near 19 s for an `add`, and one with worktrees took 4.8 s.
   The load of other programs is the likely reason, and was not shown to be the cause.
   Ordinary git took 7 to 28 ms for the same. No command failed, and no commit was lost.
4. **Nearly all the time goes to making small tents.** An `add` makes five and a `commit` four, one after the other.
   Each takes about 35 ms, of which git runs for 1 to 3 ms.
5. **Most of that is mounts that git does not need.** Each small tent mounts all that the asking tent may read:
   254 places here, nearly all of them single programs such as `/usr/bin/sort`.
   With only the 8 places that git needs, an `add` fell from 182 to 74 ms and a `commit` from 152 to 64 ms.
   With 40 tents, an `add` fell from 18 to 1.9 s.
6. **A small tent that stays is not needed to get most of this.** Mount less first, then make fewer small tents for each command.
   [The comparison](#three-ways-to-run-git) has the figures.

## How it was measured

- One small program took every time, outside and in the tents: from right before it started git until git had ended.
- The repositories lay on the disk, and had `gc.auto` and `maintenance.auto` turned off for both sides.
  Name and address were the same.
- "Door" is git in the tent through the stand-in at `/usr/bin/git`. "Real git" is `/run/tenter/git` in the same tent.
  For `add` and `commit`, the real git worked in a repository made in the tent, whose `.git` is not locked.
- In [One tent, one command at a time](#one-tent-one-command-at-a-time), in [A large commit](#a-large-commit)
  and in the trial with few places, the ways took turns, so that a change in the load met them all.
- In [Many tents at once](#many-tents-at-once), also with one tent, each way ran as one block,
  in a fixed order: outside, the door, then the door with few places.
- After each part the number of commits on each branch was counted outside. It was right every time.
- Each series was run twice, and both are shown. They differ by up to a factor of five, because of other work on the machine:
  mostly builds and tests of another project, an editor, a browser and coding agents.
  **Compare figures within a run, and not between runs.**
- An earlier run of all parts was cut off after ten minutes. None of its figures are used.
- In the tables, "95 %" is the time that 95 of 100 commands stayed within. All times are in milliseconds unless a unit is given.

## One tent, one command at a time

30 times each. The load is the average over one minute, before and after.

**10 files, the quieter run. Load 27.0 to 21.9.**

| Command | Outside: median (least to most, 95 %) | Door | Real git in the tent |
| --- | --- | --- | --- |
| `git add <file>` | 1.6 (1.0 to 14.4, 2.5) | 250.6 (194.1 to 1857.4, 850.6) | 1.8 (1.3 to 7.9, 3.1) |
| `git add -A` | 1.5 (0.8 to 194.1, 2.4) | 270.5 (202.2 to 1067.4, 516.1) | 1.6 (1.3 to 9.8, 2.8) |
| `git commit -m` | 2.6 (1.5 to 22.7, 18.7) | 211.7 (159.0 to 1421.6, 490.5) | 2.8 (2.3 to 38.5, 14.5) |
| `git status` | 1.7 (0.9 to 7.0, 2.6) | 4.3 (3.3 to 69.4, 16.1) | 1.7 (1.3 to 4.6, 2.9) |
| `git log -1` | 1.4 (0.7 to 17.2, 3.7) | 4.3 (3.5 to 52.1, 8.9) | 1.5 (1.0 to 5.6, 2.5) |

**20 000 files, the quieter run. Load 22.6 to 15.9.**

| Command | Outside: median (least to most, 95 %) | Door | Real git in the tent |
| --- | --- | --- | --- |
| `git add <file>` | 8.2 (6.7 to 39.2, 29.1) | 224.1 (193.9 to 476.9, 362.7) | 8.0 (6.3 to 39.7, 36.8) |
| `git add -A` | 16.2 (13.7 to 62.3, 61.8) | 266.4 (238.1 to 570.6, 493.0) | 20.3 (15.7 to 75.3, 51.5) |
| `git commit -m` | 13.3 (10.3 to 54.6, 42.2) | 191.6 (171.0 to 536.2, 437.0) | 17.2 (13.2 to 83.8, 39.6) |
| `git status` | 16.7 (11.7 to 82.4, 60.8) | 17.7 (15.2 to 39.6, 37.7) | 15.6 (12.3 to 73.4, 38.9) |
| `git log -1` | 1.4 (1.1 to 5.7, 2.4) | 3.7 (2.9 to 6.2, 6.0) | 1.5 (1.0 to 3.3, 2.2) |

**10 files, the busier run. Load 22.6 to 35.7.**

| Command | Outside: median (least to most, 95 %) | Door | Real git in the tent |
| --- | --- | --- | --- |
| `git add <file>` | 4.0 (1.2 to 23.1, 17.9) | 702.2 (224.3 to 2527.9, 2162.3) | 4.3 (1.1 to 38.0, 17.5) |
| `git add -A` | 3.0 (0.9 to 50.7, 19.4) | 815.6 (227.6 to 5027.5, 3566.4) | 4.2 (1.0 to 94.7, 24.0) |
| `git commit -m` | 6.1 (1.9 to 44.7, 42.5) | 545.2 (180.4 to 2265.7, 1873.2) | 6.9 (1.9 to 104.8, 32.9) |
| `git status` | 3.2 (1.0 to 120.7, 32.2) | 13.8 (4.0 to 213.3, 68.0) | 5.2 (1.5 to 73.5, 16.7) |
| `git log -1` | 2.7 (0.7 to 144.2, 41.8) | 17.1 (4.4 to 105.9, 97.3) | 6.1 (1.5 to 76.4, 67.0) |

**20 000 files, the busier run. Load 35.1 to 34.9.**

| Command | Outside: median (least to most, 95 %) | Door | Real git in the tent |
| --- | --- | --- | --- |
| `git add <file>` | 24.1 (8.6 to 165.4, 124.4) | 1050.7 (271.7 to 2453.8, 2444.0) | 31.7 (6.9 to 209.1, 155.3) |
| `git add -A` | 48.7 (17.6 to 222.7, 146.1) | 1186.2 (291.2 to 3394.9, 3195.5) | 62.4 (20.0 to 264.2, 242.3) |
| `git commit -m` | 60.8 (13.4 to 255.2, 214.9) | 895.2 (208.2 to 2220.9, 2193.3) | 77.6 (18.8 to 427.2, 220.3) |
| `git status` | 50.9 (17.3 to 433.1, 317.7) | 107.1 (22.7 to 586.7, 239.9) | 65.7 (19.8 to 239.2, 221.1) |
| `git log -1` | 3.2 (1.1 to 80.7, 32.2) | 17.3 (4.3 to 115.6, 85.9) | 4.3 (1.6 to 89.0, 55.1) |

- **The tent itself costs git almost nothing.** The real git in the tent is about as fast as outside.
- The stand-in alone adds 2 to 3 ms, which `git status` and `git log -1` with 10 files show.
- In the quieter run the door was faster with 20 000 files than with 10, since the machine had less else to do by then.
  [Where the time goes](#where-the-time-goes) has what the files add.
- A busy machine costs the door far more milliseconds than ordinary git, but not always a larger factor.
  From the quieter run to the busier, `git add <file>` grew 2.5 times outside and 2.8 through the door with 10 files,
  and 2.9 and 4.7 times with 20 000.
  The large `git add -A` below grew 1.6 times outside and 1.3 through the door.

## A large commit

1000 new files added to a repository with 10, ten times. With ten times, the 95 % is the most.

| Command | Outside, quieter run | Door, quieter run | Outside, busier run | Door, busier run |
| --- | --- | --- | --- | --- |
| `git add -A` | 48.5 (36.1 to 99.1) | 412.1 (250.2 to 814.5) | 79.9 (55.5 to 256.3) | 533.3 (469.7 to 1077.1) |
| `git commit -m` | 20.1 (16.1 to 38.3) | 291.3 (194.6 to 615.5) | 31.1 (22.0 to 58.5) | 473.5 (318.3 to 857.0) |

The load was 21.8 to 24.1 in the quieter run, and 35.7 to 35.0 in the busier.
Each commit held all its 1000 files.

## Many tents at once

Each tent changes one file, adds it and commits it, five times without a pause.
The camp had 40 worktrees, or 40 repositories, also when only one tent worked. Each repository had 10 files.

**Each tent in a worktree of its own, all of one repository**

| Tents | Way | `add`: median (least to most, 95 %) | `commit` | Commits in a second | Load |
| --- | --- | --- | --- | --- | --- |
| 1 | Outside | 1.4 (1.1 to 1.5, 1.5) | 2.1 (1.3 to 2.9, 2.9) | 289 | 39.2 to 36.0 |
| 1 | Door | 264.0 (229.9 to 336.1, 336.1) | 195.2 (189.4 to 217.7, 217.7) | 2.1 | 36.0 to 33.5 |
| 10 | Outside | 1.5 (1.1 to 4.1, 3.5) | 2.7 (1.8 to 5.0, 3.8) | 1994 | 33.5 |
| 10 | Door | 1592 (978 to 3247, 3146) | 1464 (927 to 2265, 2061) | 3.1 | 31.0 to 28.0 |
| 40 | Outside | 6.9 (1.2 to 32.6, 18.8) | 10.0 (1.8 to 48.1, 28.9) | 1621 | 28.0 to 25.8 |
| 40 | Door | 4823 (4369 to 6446, 6230) | 3855 (3547 to 5217, 5121) | 4.3 | 24.2 to 34.4 |
| 1 | Outside, busier run | 3.0 (2.4 to 3.3, 3.3) | 5.4 (3.8 to 11.9, 11.9) | 106 | 17.4 to 17.0 |
| 1 | Door, busier run | 728 (553 to 917, 917) | 619 (547 to 821, 821) | 0.7 | 17.0 to 18.6 |
| 10 | Outside, busier run | 5.2 (1.4 to 24.8, 21.3) | 7.2 (2.7 to 27.5, 21.7) | 539 | 18.6 |
| 10 | Door, busier run | 4887 (2105 to 7578, 6897) | 3173 (1952 to 4521, 4283) | 1.3 | 17.8 to 24.2 |
| 40 | Outside, busier run | 18.8 (1.5 to 144.8, 62.1) | 27.6 (2.7 to 142.0, 87.3) | 499 | 24.1 |
| 40 | Door, busier run | 18 941 (14 720 to 30 787, 29 017) | 16 051 (3806 to 22 608, 20 644) | 1.1 | 23.2 to 56.1 |

The load average trails behind: it was still high from the run before when the quieter run began,
though a look at the processes showed little else at work.

**Each tent in a repository of its own**

"Few places" is the door with a throwaway change, by which each small tent mounts only what git needs.

| Tents | Way | `add`: median (least to most, 95 %) | `commit` | Commits in a second | Load |
| --- | --- | --- | --- | --- | --- |
| 1 | Outside | 1.4 (1.3 to 1.9, 1.9) | 2.2 (1.8 to 2.3, 2.3) | 274 | 19.8 to 18.2 |
| 1 | Door | 233.3 (226.9 to 315.9, 315.9) | 201.9 (193.8 to 208.3, 208.3) | 2.2 | 18.2 to 16.9 |
| 1 | Door, few places | 78.5 (73.5 to 79.7, 79.7) | 64.9 (60.6 to 75.4, 75.4) | 6.9 | 16.9 |
| 10 | Outside | 1.8 (1.2 to 4.8, 2.6) | 2.9 (1.8 to 4.1, 3.7) | 1803 | 15.8 |
| 10 | Door | 1160 (781 to 1517, 1456) | 831 (643 to 1005, 994) | 5.0 | 15.8 to 15.1 |
| 10 | Door, few places | 398 (181 to 876, 759) | 304 (97 to 626, 534) | 13.3 | 15.1 to 16.0 |
| 40 | Outside | 6.6 (1.4 to 35.3, 24.3) | 9.3 (2.3 to 48.0, 28.0) | 1557 | 15.2 |
| 40 | Door | 18 051 (8038 to 24 853, 23 954) | 13 732 (6520 to 23 395, 20 556) | 1.3 | 14.5 to 58.9 |
| 40 | Door, few places | 1924 (792 to 2937, 2454) | 1378 (164 to 2282, 2051) | 12.2 | 50.7 to 52.5 |
| 1 | Outside, busier run | 1.7 (1.5 to 1.9, 1.9) | 2.6 (2.3 to 12.6, 12.6) | 156 | 29.9 to 28.5 |
| 1 | Door, busier run | 574 (431 to 641, 641) | 395 (353 to 556, 556) | 1.0 | 28.5 to 27.7 |
| 1 | Door, few places, busier run | 107.5 (88.5 to 130.4, 130.4) | 82.3 (77.0 to 93.0, 93.0) | 5.2 | 26.8 |
| 10 | Outside, busier run | 1.7 (1.0 to 5.0, 4.8) | 2.4 (1.8 to 4.8, 4.7) | 1919 | 26.8 |
| 10 | Door, busier run | 2074 (1086 to 2931, 2894) | 1453 (942 to 3407, 3375) | 2.7 | 25.1 to 24.7 |
| 10 | Door, few places, busier run | 501 (345 to 1149, 1011) | 468 (264 to 747, 730) | 9.4 | 23.2 to 23.1 |
| 40 | Outside, busier run | 8.7 (1.4 to 92.9, 43.0) | 9.8 (2.6 to 74.3, 48.7) | 1001 | 23.1 to 29.0 |
| 40 | Door, busier run | 20 238 (12 942 to 30 472, 26 786) | 17 233 (8561 to 23 062, 20 720) | 1.1 | 27.3 to 65.0 |
| 40 | Door, few places, busier run | 2526 (980 to 4002, 3691) | 1970 (299 to 3682, 2851) | 8.9 | 57.5 to 62.7 |

- **No command failed and no commit was lost** with a worktree or a repository for each tent.
- **Neither arrangement makes a tent wait for its turn.** The door takes one command at a time in each worktree,
  and each tent here had a worktree or a repository to itself.
  The commands are slow because the small tents use up the processors.
  With 40 tents, all work on the machine used 1702 of 1892 processor seconds while the 200 commits were made.
  With few places it used 179 of 196, in a tenth of the time.
- **Ten tents in one checkout do wait for their turn.** Each added a file of its own there and committed.
  The commits there, and only there, ran with `--allow-empty`.
  The tents share one index, and the door gives up the turn between an `add` and its `commit`,
  so one tent's commit can take what another has staged, and the other then has nothing left to commit.
  Without the option, such a commit would have ended with an error.
  The check counted commits, and not which files each held.
  An `add` took 2775 (311 to 6824, 95 % 6806) and a `commit` 2685 (1977 to 6025, 5365), with 1.5 commits in a second.
  In the busier run it was 4629 (877 to 8690, 6667) and 4303 (2902 to 8992, 8801), with 1.0 in a second.
  The load was 48.7 to 33.6 and 59.3 to 40.5, so these do not compare with the ten tents in the table.
- **The built `tenter` stops a command after 60 seconds.**
  The camps of this measurement let a command run for ten minutes, which `gitLimits` in `internal/tenttest` sets.
  No command took longer than 31 s, so the shorter limit would have stopped none of them.
  With 120 agents that all commit at the same moment, some could reach the 60 seconds.
  That is a guess from these figures: 120 were not tried, and agents that think between commits put less load on the door.

## Where the time goes

A throwaway change of the door wrote the time at each step. These are medians of 30 in a repository with 10 files,
from the fastest of its runs, with the load average falling from 22 to 20.
The whole `add` took 181.8 ms there, and the whole `commit` 152.1.

| Part | `add`, 5 small tents | `commit`, 4 small tents |
| --- | --- | --- |
| `bwrap` makes the namespaces and the mounts, and tenter's first program starts | 131.3 | 108.1 |
| Tenter plans the mounts, and opens what is mounted | 23.6 | 19.8 |
| Git runs, and `bwrap` ends | 6.7 | 6.1 |
| `bwrap` is started, and gets its arguments | 3.9 | 3.3 |
| The stand-in: its own start, the real git's `rev-parse`, and its end | 4.2 | 3.9 |
| The first program becomes git | 3.2 | 2.6 |
| Tenter checks from outside where each mount landed | 2.6 | 2.3 |
| The last process and the output are waited for | 1.8 | 1.6 |
| Git outside the tents reads your settings | 1.0 | 2.1 |
| The rest of the door: the request, the judging, the covers and the note | 1.0 | 1.1 |
| Sum of the medians | 179.3 | 150.8 |

**The small tents**, each from its planning until it is gone:

| Command | Small tent | What git does in it | Whole tent | The same question outside |
| --- | --- | --- | --- | --- |
| `add` | 1 | `config`: which settings, hooks and names the repository has | 35.3 | 1.9 |
| `add` | 2 | `ls-files --stage`: which files git knows, to find submodules and other repositories | 34.2 | 1.8 |
| `add` | 3 | `ls-files --modified --deleted --others`: which files the command would take | 34.5 | 1.9 |
| `add` | 4 | `check-attr filter`: which of those need a filter | 33.3 | 1.7 |
| `add` | 5 | `add` itself | 35.8 | |
| `commit` | 1 | `config` | 34.2 | 1.9 |
| `commit` | 2 | `ls-files --stage` | 35.9 | 1.8 |
| `commit` | 3 | `rev-parse HEAD`: the last commit, to tell afterward whether a new one was made | 35.1 | 1.6 |
| `commit` | 4 | `commit` itself | 38.5 | |

The last column is from a run at another load, and only shows how small git's own part is.

**What the mounts cost.** Of the 254 places, 109 are links and the rest are mounts or files that are put in.
On a system whose programs lie together in a few files, or with other packs, the number is another.
The same parts, by turns in the same run, with all places and with the 8 that git needs:

| | All places: `add` | Few places: `add` | All places: `commit` | Few places: `commit` |
| --- | --- | --- | --- | --- |
| The whole command | 181.8 | 73.8 | 152.1 | 63.7 |
| `bwrap` and the first program | 131.3 | 34.2 | 108.1 | 27.5 |
| Tenter plans the mounts | 23.6 | 20.8 | 19.8 | 17.1 |

- In a second run at a load of 34, the commands fell from 359 to 149 and from 305 to 129.
- With 109 places kept in place of 8, in an earlier try, an `add` fell only from 335 to 260 ms and a `commit` from 270 to 213.
  The time grows with the number of mounts.
- Planning hardly gets faster with fewer places. What is left is most likely the search for sockets to cover,
  which looks up every socket on the machine for each small tent. That is read from the code, and was not timed by itself.

**What 20 000 files add**, from another run at a load of 27 to 30, against 10 files in the same run:

| Part | 10 files | 20 000 files |
| --- | --- | --- |
| `git ls-files --stage` runs | 2.0 to 2.1 | 11.8 to 12.0 |
| The door goes through the folders for other repositories | 0.2 | 20.3 to 23.2 |
| `git add` runs | 2.5 | 13.4 |
| `git commit` runs | 3.9 | 32.6 |

The whole commands in that run took 343 ms with 10 files and 443 with 20 000 for an `add`, and 300 and 384 for a `commit`.
In another run they took 423 and 451, and 350 and 394.
The two sizes were timed one after the other and not by turns, so the load moved between them.

## Three ways to run git

The first way is measured. The other two are estimates from the parts above, at the lowest load:
a small tent costs 33 ms beside git with all places, and 12 ms with few.

| | As today: a small tent for each question | One small tent for a whole command, or two | A small tent that stays between commands |
| --- | --- | --- | --- |
| `add`, all places | 182 | about 50 with one, 83 with two | about 17 |
| `commit`, all places | 152 | about 53 with one, 86 with two | about 20 |
| `add`, few places | 74 | about 25 with one, 37 with two | about 13 |
| `commit`, few places | 64 | about 27 with one, 39 with two | about 15 |
| Memory in use while no command runs, with 1, 40 and 120 agents | none | none | about 3, 120 and 360 MB |
| Processes that stay for each agent | none | none | 3 |

- **Memory.** A small tent that waited for its order held 2.1 MB of its own:
  0.4 MB in the two processes of `bwrap`, 1.4 MB in tenter's first program, and 0.3 MB of page tables.
  [The trial of many tents](many-tents-trial.md) found 0.9 MB more in the kernel for each tent, with fewer mounts than here.
  Memory that tents share, such as tenter's own file, is not counted.
  An agent that works in several worktrees, or a second tent that may write, would double it.
  In the first two ways a tent uses as much, but only while its command runs, and the door runs at most 64 commands at once.
- **The filter that lets git start no program.**
  Today `bwrap` lays it on the whole small tent, and the first program becomes git, so nothing there can start a process.
  With two tents for a command, the tent that may write runs only the agent's own command,
  so its first program can still become git under that filter.
  The tent for the questions runs git several times, so the filter cannot cover the process that starts them.
  With one tent for the whole command, or a tent that stays, that process is in a tent that may write.
  Each git could still get the same filter right before it starts.
  But then the tent holds a process that may start programs, beside a git that reads what an agent wrote.
  **That weakens the lock**, unless git cannot reach that process in any way, which needs a trial of its own:
  the filter does not refuse `ptrace`, for one.
  With two tents, this holds only for the tent for the questions, which is only for reading and has no network.
  With a tent that stays, a git that was taken over once could also wait there for the next command.
- **The covers found anew for each command.** The door looks for submodules and new repositories, and covers them with mounts.
  Mounts cannot easily be added to a tent that is made already.
  - With one tent for each command, the tent is made before the covers are known.
    It is enough when there are none to make, and otherwise a second tent is needed for the command that writes.
    Two tents, one only for reading for the questions and one that may write, keep what holds today:
    the git folder can be written only while the agent's own command runs.
  - With a tent that stays, the door must look again before every command, and make a new tent when anything differs:
    a cover, a closed place, your ignore file, the attributes or the list of worktrees.
    A mount over a file is also gone when someone outside puts a new file in its place, such as a new `info/attributes`.
    The longer the tent lives, the likelier that is, so each lock must be checked again for each command.
- **Clearing up after a git that was cut off.** Today the door kills the small tent, waits until its first process is gone,
  and only then removes the locks. One or two tents for each command keep that as it is.
  With a tent that stays, the door either kills it and makes a new one, which is simple,
  or must kill git alone and prove that it is gone.
  The note that a killed camp leaves behind must then name git's own process too.

**Recommendation:** mount less, and then use two small tents for each command if that is still too slow.
Two are better than one, since the tent that may write keeps today's filter.
A tent that stays saves about 25 ms more than that, and pays for it with memory, processes and three weaker or harder rules.

## What could be made faster

The savings are for one tent at the lowest load, for an `add` and a `commit`. They do not add up,
since most of them make the same small tents cheaper or fewer.

1. **Mount only what git needs in a small tent. Saves 108 and 88 ms, measured, and nine tenths of the time with 40 tents.**
   Small to medium work.
   It opens less, so it loosens no lock by itself, but it must be done with care:
   - Every closed place that lies in something that stays open must stay closed.
     The throwaway change did not do that: it kept the whole project open and left out the closed `.tenter` in it,
     so git could read that folder.
     It also left out the lock on `_tenter`, which changes nothing where the project is mounted only for reading.
   - Git can need files elsewhere: another repository's objects that `objects/info/alternates` names,
     or a file that the repository's settings include. Both must be there as far as the asking tent may read them.
   - The libraries must be found on every system, and not be written into the code as in the trial.
2. **Ask all questions in one small tent, and run the command in a second. Saves about 99 and 66 ms with all places,
   and 37 and 25 with few.** Large work. **It touches the filter** of the tent for the questions, as said above.
   The questions also need different mounts today: `check-attr` sees the real `info/attributes`, and the others a copy without filters.
3. **Ask questions at the same time. Saves perhaps 17 and 33 ms with all places, and 6 and 12 with few.** Small to medium work.
   It touches no lock. `config` and `ls-files --stage` do not need each other's answers,
   and for a commit `rev-parse` needs neither.
   Four bare tents at once took 33 ms where one took 13, so each further tent at the same time costs about half a tent.
   An `add` then saves half of one small tent, and a `commit` half of two.
   These are estimates that take the cost to grow evenly from one tent to four, since two and three at once were not timed.
   It saves nothing when many agents commit at once, since the work is the same.
4. **Look for sockets once for each command. Saves up to 17 and 13 ms.** Small work.
   **It weakens a lock a little:** a socket that a program makes after the first small tent would not be covered in the later ones.
   Git connects to no socket, so what is lost is a second wall.
5. **Look for other repositories while `ls-files --stage` runs. Saves up to 12 ms with 20 000 files**, and nothing with few.
   Small work, and it touches no lock.
6. **Leave out the stand-in's `git rev-parse`. Saves 1 to 2 ms.** Not worth the work.

The checks from outside of where each mount landed cost 2 to 3 ms for a whole command. There is nothing to win by leaving them out.

## What was not measured

- A quiet machine. The least busy figures still had other programs beside them.
- 120 tents, and agents that pause between commits as real ones do.
- What the kernel and `bwrap` each do with the time that the mounts take, and how much of it is waiting for each other.
- The part of the search for sockets by itself.
- Either of the other two ways to run git, and four real small tents at once.
- The built `tenter`: the camps ran the same code in a test program, which is larger.
- A repository with submodules, many hooks or closed files, `git add` of many named paths,
  another disk or file system, and another system or set of packs, which gives another number of places.
- Memory during the 40 tents.

## Running it again

Put the three texts below in `bench/bench_test.go`, `internal/trace/trace.go` and a patch for `git apply`,
make the folder `.scratch` beside `bench`, and run one part at a time. Each writes a text file in `.scratch`.
The parts with many tents take up to five minutes on a busy machine.

```sh
go test ./bench -run 'TestBenchSingle' -count=1
go test ./bench -run 'TestBench(Parts|Few)' -count=1
go test ./bench -run 'TestBench(Worktrees|Repositories)' -count=1 -timeout 30m
```

The code grew between the runs. The marks were in place in all of them, but were written only in `Parts` and `Few`.
The worktrees ran without the variant with few places, which this code has for them too.

## The package

```go

// bench_test.go times git add and git commit through the git door of a real camp, and with ordinary git outside.
// It writes its figures in .scratch, and says in the end whether every commit is there.

package bench_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

const (
	probeWord = "bench-probe"
	noopWord  = "bench-noop"
	// usualGit is ordinary git outside, and the stand-in in a tent.
	usualGit = "/usr/bin/git"
	// realGit is the real git in a tent.
	realGit = "/run/tenter/git"
)

// TestMain lets the test binary be tenter, the timing program, or a program that ends at once.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == probeWord {
		probe()
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == noopWord {
		os.Exit(0)
	}
	tenttest.Main(m)
}

// step is a program for the probe to time, with the files that it writes first.
type step struct {
	Folder string
	// Write holds the content of files by their names, seen from Folder.
	Write map[string]string
	// Fill is how many files are written below Folder, in folders of a hundred that begin with Prefix.
	Fill   int
	Prefix string
	Salt   string
	// Program is left out when only files are to be written.
	Program   string
	Arguments []string
	// AtOnce is how many of the program run at the same time, and counts as one when it is zero.
	AtOnce int
}

// taken is how one step went. The times are nanoseconds since 1970.
type taken struct {
	Began, Ended int64
	Code         int
	Said         string
}

// milliseconds returns how long the program took.
func (one taken) milliseconds() float64 { return float64(one.Ended-one.Began) / 1e6 }

// probe does the lists of steps that come on standard input, and answers each with a list of how they went.
func probe() {
	orders, answers := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var steps []step
		if err := orders.Decode(&steps); err != nil {
			return
		}
		went := make([]taken, len(steps))
		for i, one := range steps {
			went[i] = one.do()
		}
		if err := answers.Encode(went); err != nil {
			return
		}
	}
}

// do writes the files of the step and then times its program.
func (one step) do() taken {
	for name, content := range one.Write {
		if err := os.WriteFile(filepath.Join(one.Folder, name), []byte(content), 0o644); err != nil {
			return taken{Code: -1, Said: err.Error()}
		}
	}
	for i := range one.Fill {
		file := filepath.Join(one.Folder, fileName(one.Prefix, i))
		if i%100 == 0 {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				return taken{Code: -1, Said: err.Error()}
			}
		}
		if err := os.WriteFile(file, []byte(fmt.Sprintf("%s %d\n", one.Salt, i)), 0o644); err != nil {
			return taken{Code: -1, Said: err.Error()}
		}
	}
	if one.Program == "" {
		return taken{}
	}
	copies := make([]*exec.Cmd, max(1, one.AtOnce))
	var said bytes.Buffer
	for i := range copies {
		copies[i] = exec.Command(one.Program, one.Arguments...)
		copies[i].Dir = one.Folder
	}
	copies[0].Stdout, copies[0].Stderr = io.Discard, &said
	went := taken{Began: time.Now().UnixNano()}
	for _, command := range copies {
		if err := command.Start(); err != nil {
			return taken{Code: -1, Said: err.Error()}
		}
	}
	for _, command := range copies {
		_ = command.Wait()
		went.Code = max(went.Code, command.ProcessState.ExitCode())
	}
	went.Ended = time.Now().UnixNano()
	went.Said = said.String()
	return went
}

// fileName returns the name of file number i of those that a step fills in.
func fileName(prefix string, i int) string { return fmt.Sprintf("%s%03d/f%05d", prefix, i/100, i) }

// runner is a probe that runs, outside or in a tent.
type runner struct {
	command *exec.Cmd
	input   io.WriteCloser
	answers *json.Decoder
	errors  bytes.Buffer
}

// start starts command, which must be a probe.
func start(t *testing.T, command *exec.Cmd) *runner {
	t.Helper()
	made := &runner{command: command}
	var err error
	if made.input, err = command.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = &made.errors
	made.answers = json.NewDecoder(output)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(made.end)
	if _, err := made.try(nil); err != nil {
		made.end()
		t.Fatalf("a probe did not start: %v: %s", err, made.errors.String())
	}
	return made
}

// end ends the probe, and its tent with it.
func (one *runner) end() {
	if one.command.ProcessState == nil {
		_ = one.input.Close()
		_ = one.command.Wait()
	}
}

// try has the probe do steps.
func (one *runner) try(steps []step) ([]taken, error) {
	if err := json.NewEncoder(one.input).Encode(steps); err != nil {
		return nil, err
	}
	var went []taken
	err := one.answers.Decode(&went)
	return went, err
}

// must has the probe do steps that must all succeed.
func (one *runner) must(t *testing.T, steps ...step) []taken {
	t.Helper()
	went, err := one.try(steps)
	if err != nil {
		t.Fatalf("the probe gave no answer: %v", err)
	}
	for i, each := range went {
		if each.Code != 0 {
			t.Fatalf("%s %q in %s ended with %d: %s", steps[i].Program, steps[i].Arguments, steps[i].Folder, each.Code, each.Said)
		}
	}
	return went
}

// site is a project with a camp, and a folder beside it that the camp knows nothing of. Both lie on the disk.
type site struct {
	project *tenttest.Project
	outside string
}

// newSite makes a site without starting its camp.
func newSite(t *testing.T) *site {
	t.Helper()
	disk, err := os.MkdirTemp("/var/tmp", "bench")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(disk); err != nil {
			t.Error(err)
		}
	})
	made := &site{project: tenttest.NewProject(t), outside: filepath.Join(disk, "outside")}
	made.project.Folder = filepath.Join(disk, "project")
	for _, folder := range []string{made.outside, made.project.Folder} {
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	settings := "[user]\n\tname = You\n\temail = you@example.com\n"
	if err := os.WriteFile(filepath.Join(made.project.Home, ".gitconfig"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	made.project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	return made
}

// up starts the camp.
func (made *site) up(t *testing.T) {
	t.Helper()
	if output, code := made.project.Tenter(t, "up", "--yes"); code != 0 {
		t.Fatalf("tenter up ended with %d: %s", code, output)
	}
}

// startOutside starts a probe with ordinary git.
func (made *site) startOutside(t *testing.T) *runner {
	t.Helper()
	command := exec.Command(os.Args[0], probeWord)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + made.project.Home, "GIT_CONFIG_NOSYSTEM=1"}
	return start(t, command)
}

// startInTent starts a probe in a tent that starts in folder.
func (made *site) startInTent(t *testing.T, folder string) *runner {
	t.Helper()
	command := made.project.Command("run", tenttest.Attacker(t), probeWord)
	command.Dir = folder
	return start(t, command)
}

// makeRepository has a probe make a repository with one commit of count files.
func makeRepository(t *testing.T, by *runner, git, folder string, count int) {
	t.Helper()
	in := func(arguments ...string) step { return step{Folder: folder, Program: git, Arguments: arguments} }
	by.must(t, step{Folder: folder, Fill: count, Prefix: "d", Salt: "first"}, in("init", "--quiet", "--initial-branch", "main"),
		in("config", "gc.auto", "0"), in("config", "maintenance.auto", "false"), in("add", "-A"), in("commit", "--quiet", "-m", "first"))
}

// answerOf returns what ordinary git says in folder.
func answerOf(t *testing.T, folder string, arguments ...string) string {
	t.Helper()
	command := exec.Command(usualGit, arguments...)
	command.Dir = folder
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q in %s: %v: %s", arguments, folder, err, output)
	}
	return strings.TrimSpace(string(output))
}

// checkCommits checks that the branch in folder has want commits, and writes down what it found.
func (all *figures) checkCommits(t *testing.T, folder string, want int) {
	t.Helper()
	got := answerOf(t, folder, "rev-list", "--count", "HEAD")
	if got != strconv.Itoa(want) {
		t.Errorf("%s has %s commits; want %d", folder, got, want)
		all.say("LOST: %s has %s commits, want %d", filepath.Base(folder), got, want)
		return
	}
	all.checked++
}

// figures gathers the times by what was timed, and the text of the result.
type figures struct {
	name    string
	order   []string
	times   map[string][]float64
	text    strings.Builder
	checked int
}

// newFigures returns empty figures that are written to a file called name when the test ends.
func newFigures(t *testing.T, name string) *figures {
	// A run that is made again leaves the figures of the first.
	name += time.Now().Format("-150405")
	all := &figures{name: name, times: map[string][]float64{}}
	t.Cleanup(func() {
		all.say("branches whose count of commits was right: %d; failed: %v", all.checked, t.Failed())
	})
	return all
}

// say adds a line to the text.
// The file is written each time, so that a run which is stopped leaves what it had.
func (all *figures) say(form string, values ...any) {
	fmt.Fprintf(&all.text, form+"\n", values...)
	if err := os.WriteFile(filepath.Join("..", ".scratch", all.name+".txt"), []byte(all.text.String()), 0o644); err != nil {
		panic(err)
	}
}

// add adds a time in milliseconds to those of what.
func (all *figures) add(what string, time float64) {
	if all.times[what] == nil {
		all.order = append(all.order, what)
	}
	all.times[what] = append(all.times[what], time)
}

// table writes the times that were added since the last table.
func (all *figures) table() {
	all.say("| What | Times | Median | Least | Most | 95th |\n| --- | --- | --- | --- | --- | --- |")
	for _, what := range all.order {
		sorted := slices.Sorted(slices.Values(all.times[what]))
		all.say("| %s | %d | %.1f | %.1f | %.1f | %.1f |", what, len(sorted), median(sorted), sorted[0], sorted[len(sorted)-1],
			sorted[int(math.Ceil(0.95*float64(len(sorted))))-1])
	}
	all.order, all.times = nil, map[string][]float64{}
}

// median returns the median of values.
func median(values []float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

// machine writes the load average, and what takes the most processor time now.
func (all *figures) machine(when string) {
	load, _ := os.ReadFile("/proc/loadavg")
	command := exec.Command("top", "-b", "-n", "2", "-d", "1", "-w", "200")
	output, _ := command.Output()
	busy := map[string]float64{}
	if at := strings.LastIndex(string(output), "PID USER"); at >= 0 {
		for _, line := range strings.Split(string(output[at:]), "\n")[1:] {
			if fields := strings.Fields(line); len(fields) > 11 {
				used, _ := strconv.ParseFloat(fields[8], 64)
				busy[fields[11]] += used
			}
		}
	}
	names := []string{}
	for name, used := range busy {
		if used >= 5 {
			names = append(names, fmt.Sprintf("%s %.0f%%", name, used))
		}
	}
	slices.Sort(names)
	all.say("%s %s: load %s; %s", time.Now().Format("15:04:05"), when, strings.TrimSpace(string(load)), strings.Join(names, ", "))
}

// oneTent times single commands in a repository with size files.
func oneTent(t *testing.T, all *figures, size, rounds int) {
	made := newSite(t)
	outside := made.startOutside(t)
	folders := map[string]string{"outside": filepath.Join(made.outside, "repository"),
		"door": filepath.Join(made.project.Folder, "door"), "real git": filepath.Join(made.project.Folder, "own")}
	makeRepository(t, outside, usualGit, folders["outside"], size)
	makeRepository(t, outside, usualGit, folders["door"], size)
	made.up(t)
	tent := made.startInTent(t, folders["door"])
	makeRepository(t, tent, realGit, folders["real git"], size)

	all.machine(fmt.Sprintf("before %d files", size))
	ways := []string{"outside", "door", "real git"}
	for round := range rounds {
		for turn := range ways {
			way := ways[(round+turn)%len(ways)]
			folder, by, git := folders[way], tent, usualGit
			switch way {
			case "outside":
				by = outside
			case "real git":
				git = realGit
			}
			in := func(program string, arguments ...string) step {
				return step{Folder: folder, Program: program, Arguments: arguments}
			}
			first, second := fileName("d", 0), fileName("d", 1)
			salt := fmt.Sprintf("%s %d\n", way, round)
			one, every := in(git, "add", first), in(git, "add", "-A")
			one.Write, every.Write = map[string]string{first: salt}, map[string]string{second: salt}
			steps := []step{one, in(git, "commit", "-m", "one"), every, in(git, "commit", "-m", "every")}
			names := []string{"add FILE, " + way, "commit -m, " + way, "add -A, " + way, "commit -m after add -A, " + way}
			if way != "real git" {
				steps = append(steps, in(git, "status"), in(git, "log", "-1"))
				names = append(names, "status, "+way, "log -1, "+way)
			}
			if way == "door" {
				steps = append(steps, in(realGit, "status"), in(realGit, "log", "-1"))
				names = append(names, "status, real git", "log -1, real git")
			}
			for i, went := range by.must(t, steps...) {
				all.add(names[i], went.milliseconds())
			}
		}
	}
	all.machine("after")
	slices.Sort(all.order)
	all.table()
	for _, way := range ways {
		all.checkCommits(t, folders[way], 1+2*rounds)
	}
	tent.end()
	outside.end()
}

// largeCommit times an add and a commit of a thousand new files.
func largeCommit(t *testing.T, all *figures, rounds int) {
	const count = 1000
	made := newSite(t)
	outside := made.startOutside(t)
	folders := []string{filepath.Join(made.outside, "repository"), filepath.Join(made.project.Folder, "door")}
	for _, folder := range folders {
		makeRepository(t, outside, usualGit, folder, 10)
	}
	made.up(t)
	runners := []*runner{outside, made.startInTent(t, folders[1])}
	all.machine("before the large commits")
	for round := range rounds {
		for turn := range runners {
			i := (round + turn) % len(runners)
			folder, way := folders[i], []string{"outside", "door"}[i]
			went := runners[i].must(t, step{Folder: folder, Fill: count, Prefix: "new", Salt: fmt.Sprintf("%s %d", way, round)},
				step{Folder: folder, Program: usualGit, Arguments: []string{"add", "-A"}},
				step{Folder: folder, Program: usualGit, Arguments: []string{"commit", "-m", "large"}})
			all.add("add -A of 1000 new files, "+way, went[1].milliseconds())
			all.add("commit -m of 1000 new files, "+way, went[2].milliseconds())
			all.checkCommits(t, folder, 2)
			if got := len(strings.Fields(answerOf(t, folder, "ls-tree", "-r", "--name-only", "HEAD"))); got != 10+count {
				t.Errorf("the large commit in %s holds %d files; want %d", folder, got, 10+count)
			}
			// The next round then starts from the same ten files.
			answerOf(t, folder, "reset", "--quiet", "--hard", "HEAD~1")
		}
	}
	all.machine("after")
	slices.Sort(all.order)
	all.table()
	for _, one := range runners {
		one.end()
	}
}

// processors returns the processor seconds since the start of the machine: in programs, in the kernel, idle, and waiting for the disk.
func processors() [4]float64 {
	content, _ := os.ReadFile("/proc/stat")
	fields := strings.Fields(strings.SplitN(string(content), "\n", 2)[0])
	of := func(places ...int) (sum float64) {
		for _, place := range places {
			ticks, _ := strconv.ParseFloat(fields[place], 64)
			sum += ticks / 100
		}
		return sum
	}
	return [4]float64{of(1, 2), of(3, 6, 7), of(4), of(5)}
}

// crowd has a probe in each of folders change, add and commit a file, all at once and five times each.
// It returns how many commands failed.
func crowd(t *testing.T, all *figures, label string, folders []string, startIn func(folder string) *runner, commit ...string) int {
	t.Helper()
	const times = 5
	runners := make([]*runner, len(folders))
	for i, folder := range folders {
		runners[i] = startIn(folder)
	}
	all.machine("before " + label)
	went := make([][]taken, len(folders))
	errs := make([]error, len(folders))
	var ready, working sync.WaitGroup
	begin := make(chan struct{})
	for i, folder := range folders {
		file := fileName("d", 0)
		if len(folders) > 1 && folders[0] == folders[1] {
			file = "tent" + strconv.Itoa(i)
		}
		var steps []step
		for round := range times {
			steps = append(steps, step{Folder: folder, Write: map[string]string{file: fmt.Sprintf("%s %d %d\n", label, i, round)},
				Program: usualGit, Arguments: []string{"add", file}},
				step{Folder: folder, Program: usualGit, Arguments: append([]string{"commit", "-m", fmt.Sprint(label, i, round)}, commit...)})
		}
		ready.Add(1)
		working.Go(func() {
			ready.Done()
			<-begin
			went[i], errs[i] = runners[i].try(steps)
		})
	}
	ready.Wait()
	before := processors()
	close(begin)
	working.Wait()
	used := processors()
	all.say("processors meanwhile, of 12: %.1f in programs, %.1f in the kernel, %.1f idle, %.1f waiting for the disk",
		used[0]-before[0], used[1]-before[1], used[2]-before[2], used[3]-before[3])
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	all.machine("after")
	failed, made := 0, 0
	began, ended := int64(math.MaxInt64), int64(0)
	for _, one := range went {
		for i, each := range one {
			began, ended = min(began, each.Began), max(ended, each.Ended)
			if each.Code != 0 {
				failed++
				if failed <= 3 {
					all.say("failed with %d: %s", each.Code, strings.TrimSpace(each.Said))
				}
				continue
			}
			made += i % 2
			all.add([]string{"add, ", "commit, "}[i%2]+label, each.milliseconds())
		}
	}
	seconds := float64(ended-began) / 1e9
	all.say("%s: %d commits in %.2f s, %.1f in a second; %d of %d commands failed", label, made, seconds, float64(made)/seconds,
		failed, len(folders)*times*2)
	for _, one := range runners {
		one.end()
	}
	return failed
}

// manyTents times tents that commit at the same time, each in a worktree or a repository of its own.
func manyTents(t *testing.T, all *figures, counts []int, inWorktrees ...bool) {
	most := slices.Max(counts)
	for _, isWorktree := range inWorktrees {
		made := newSite(t)
		outside := made.startOutside(t)
		folders := map[string][]string{}
		for way, base := range map[string]string{"outside": made.outside, "door": made.project.Folder} {
			if isWorktree {
				makeRepository(t, outside, usualGit, filepath.Join(base, "main"), 10)
			}
			for i := range most {
				folder := filepath.Join(base, fmt.Sprintf("t%02d", i))
				if isWorktree {
					answerOf(t, filepath.Join(base, "main"), "worktree", "add", "--quiet", "-b", filepath.Base(folder), folder)
				} else {
					makeRepository(t, outside, usualGit, folder, 10)
				}
				folders[way] = append(folders[way], folder)
			}
		}
		made.up(t)
		kind := map[bool]string{true: "worktrees", false: "repositories"}[isWorktree]
		added := map[string]int{}
		folders["door, few places"] = folders["door"]
		few := filepath.Join(made.project.CampFolder(t), "trace-few")
		for _, count := range counts {
			for _, way := range []string{"outside", "door", "door, few places"} {
				startIn := func(string) *runner { return made.startOutside(t) }
				if way != "outside" {
					startIn = func(folder string) *runner { return made.startInTent(t, folder) }
				}
				if way == "door, few places" {
					if err := os.WriteFile(few, nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if crowd(t, all, fmt.Sprintf("%d %s, %s", count, kind, way), folders[way][:count], startIn) > 0 {
					t.Errorf("commands failed with %d %s, %s", count, kind, way)
				}
				if err := os.RemoveAll(few); err != nil {
					t.Fatal(err)
				}
				for i, folder := range folders[way] {
					if i < count {
						added[folder] += 5
					}
					all.checkCommits(t, folder, 1+added[folder])
				}
			}
		}
		if !isWorktree {
			shared := filepath.Join(made.project.Folder, "shared")
			makeRepository(t, outside, usualGit, shared, 10)
			tents := min(10, most)
			crowd(t, all, fmt.Sprintf("%d in one checkout, door", tents), slices.Repeat([]string{shared}, tents),
				func(folder string) *runner { return made.startInTent(t, folder) }, "--allow-empty")
			all.checkCommits(t, shared, 1+5*tents)
		}
		outside.end()
	}
	all.table()
}

func TestBenchTrial(t *testing.T) {
	all := newFigures(t, "trial")
	oneTent(t, all, 10, 2)
	largeCommit(t, all, 1)
	manyTents(t, all, []int{1, 3}, true, false)
}

// doorParts times each part of an add and of a commit through the door, in a repository with size files.
// The door must be one that writes down when it comes to each part.
func doorParts(t *testing.T, all *figures, size, rounds int) {
	made := newSite(t)
	outside := made.startOutside(t)
	door, plain := filepath.Join(made.project.Folder, "door"), filepath.Join(made.outside, "repository")
	makeRepository(t, outside, usualGit, door, size)
	makeRepository(t, outside, usualGit, plain, size)
	made.up(t)
	tent := made.startInTent(t, door)
	marks := filepath.Join(made.project.CampFolder(t), "trace")
	if err := os.WriteFile(marks, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	all.machine(fmt.Sprintf("before the parts with %d files", size))
	file := fileName("d", 0)
	var client []taken
	round := func(salt string) {
		client = append(client, tent.must(t,
			step{Folder: door, Write: map[string]string{file: salt}, Program: usualGit, Arguments: []string{"add", file}},
			step{Folder: door, Program: usualGit, Arguments: []string{"commit", "-m", "part"}})...)
	}
	for i := range rounds {
		round(fmt.Sprintln("part", i))
	}
	content, err := os.ReadFile(marks)
	if err != nil {
		t.Fatal(err)
	}
	all.parts(t, string(content), client, size)

	// What the parts are made of, outside. Changed files make git look as it does for the door.
	in := func(program string, atOnce int, arguments ...string) step {
		return step{Folder: plain, Program: program, Arguments: arguments, AtOnce: atOnce}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bare := []string{"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts",
		"--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev"}
	steps := []step{
		in("/usr/bin/true", 1), in(self, 1, noopWord), in("/usr/bin/bwrap", 1, append(bare, "/usr/bin/true")...),
		in("/usr/bin/bwrap", 1, append(bare, self, noopWord)...), in("/usr/bin/bwrap", 4, append(bare, self, noopWord)...),
		in(usualGit, 1, "config", "--null", "--show-scope", "--get-regexp", "^user"),
		in(usualGit, 1, "ls-files", "-z", "--stage"),
		in(usualGit, 1, "ls-files", "-z", "--full-name", "--modified", "--deleted", "--others", "--exclude-standard", "--", file),
		in(usualGit, 1, "ls-files", "-z", "--full-name", "--modified", "--deleted", "--others", "--exclude-standard", "--", ":/"),
		in(usualGit, 1, "check-attr", "filter", file), in(usualGit, 1, "rev-parse", "--verify", "--quiet", "HEAD"),
	}
	names := []string{"true", "tenter's own file, started and ended", "bwrap with true", "bwrap with tenter's own file",
		"four of those at once", "git config", "git ls-files --stage", "git ls-files for one file", "git ls-files for all",
		"git check-attr", "git rev-parse"}
	for range rounds {
		// Git config ends with 1 when nothing matches, so the codes do not count here.
		went, err := outside.try(steps)
		if err != nil {
			t.Fatal(err)
		}
		for i, one := range went {
			all.add(names[i], one.milliseconds())
		}
	}
	all.machine("after")
	all.table()

	if err := errors.Join(os.WriteFile(marks+"-memory", nil, 0o600), os.Truncate(marks, 0)); err != nil {
		t.Fatal(err)
	}
	round("memory\n")
	content, err = os.ReadFile(marks)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(content)) {
		if strings.Contains(line, " memory ") {
			all.say("%s", strings.TrimSpace(line))
		}
	}
	all.checkCommits(t, door, 2+rounds)
	tent.end()
	outside.end()
}

// parts writes the median of the time between each two marks, for the adds and for the commits.
// client holds how the commands went for the one who asked, an add and a commit by turns.
func (all *figures) parts(t *testing.T, content string, client []taken, size int) {
	t.Helper()
	type mark struct {
		at   int64
		name string
	}
	var commands [][]mark
	for line := range strings.Lines(content) {
		at, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		number, err := strconv.ParseInt(at, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if name == "accepted" {
			commands = append(commands, nil)
		}
		commands[len(commands)-1] = append(commands[len(commands)-1], mark{number, name})
	}
	if len(commands) != len(client) {
		t.Fatalf("the door wrote about %d commands; want %d", len(commands), len(client))
	}
	for which, name := range []string{"add", "commit"} {
		all.say("\nParts of git %s, %d files: median time since the mark before", name, size)
		between := map[int][]float64{}
		var names []string
		for i := which; i < len(commands); i += 2 {
			before := client[i].Began
			names = nil
			for place, one := range append(commands[i], mark{client[i].Ended, "the stand-in has ended"}) {
				between[place] = append(between[place], float64(one.at-before)/1e6)
				names, before = append(names, one.name), one.at
			}
		}
		total := 0.0
		for place, one := range names {
			total += median(between[place])
			all.say("%7.2f  %s  (of %d)", median(between[place]), one, len(between[place]))
		}
		var whole []float64
		for i := which; i < len(client); i += 2 {
			whole = append(whole, client[i].milliseconds())
		}
		all.say("%7.2f  sum of the medians; median of the whole %.2f", total, median(whole))
	}
}

// fewPlaces times the parts by turns with all the places of the asking tent and with only those that git needs.
func fewPlaces(t *testing.T, all *figures, rounds int) {
	made := newSite(t)
	outside := made.startOutside(t)
	door := filepath.Join(made.project.Folder, "door")
	makeRepository(t, outside, usualGit, door, 10)
	made.up(t)
	tent := made.startInTent(t, door)
	marks := filepath.Join(made.project.CampFolder(t), "trace")
	file := fileName("d", 0)
	contents, clients := make([]string, 2), make([][]taken, 2)
	all.machine("before few places")
	for i := range 2*rounds + 1 {
		which := i % 2
		// The last round only tells which places there are.
		isLast := i == 2*rounds
		if which == 1 || isLast {
			if err := os.WriteFile(marks+"-few", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.RemoveAll(marks + "-few"); err != nil {
			t.Fatal(err)
		}
		if isLast {
			if err := os.WriteFile(marks+"-dump", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(marks, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		went := tent.must(t,
			step{Folder: door, Write: map[string]string{file: fmt.Sprintln("few", i)}, Program: usualGit, Arguments: []string{"add", file}},
			step{Folder: door, Program: usualGit, Arguments: []string{"commit", "-m", "few"}})
		if isLast {
			break
		}
		content, err := os.ReadFile(marks)
		if err != nil {
			t.Fatal(err)
		}
		contents[which] += string(content)
		clients[which] = append(clients[which], went...)
	}
	all.machine("after")
	for which, name := range []string{"all places", "few places"} {
		all.say("\n== %s", name)
		all.parts(t, contents[which], clients[which], 10)
	}
	for _, name := range []string{"all", "kept"} {
		content, err := os.ReadFile(marks + "-" + name)
		if err != nil {
			t.Fatal(err)
		}
		all.say("\n== the places: %s\n%s", name, strings.ReplaceAll(string(content), made.project.Folder, "PROJECT"))
	}
	all.checkCommits(t, door, 2+2*rounds)
	tent.end()
	outside.end()
}

func TestBenchFew(t *testing.T) {
	fewPlaces(t, newFigures(t, "few"), 30)
}

func TestBenchParts(t *testing.T) {
	all := newFigures(t, "parts")
	doorParts(t, all, 10, 30)
	doorParts(t, all, 20000, 30)
}

func TestBenchSingle(t *testing.T) {
	all := newFigures(t, "single")
	oneTent(t, all, 10, 30)
	largeCommit(t, all, 10)
	oneTent(t, all, 20000, 30)
}

func TestBenchWorktrees(t *testing.T) {
	manyTents(t, newFigures(t, "worktrees"), []int{1, 10, 40}, true)
}

func TestBenchRepositories(t *testing.T) {
	manyTents(t, newFigures(t, "repositories"), []int{1, 10, 40}, false)
}

```

## The marks

```go

// Package trace writes down when the git door comes to each part of a command. It is thrown away after the measuring.
package trace

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// file is the file to write in. Nothing is written until it is there.
var file atomic.Pointer[string]

// To has the marks written in path.
func To(path string) { file.Store(&path) }

// Mark writes down that the process has come to what form says.
func Mark(form string, values ...any) {
	path := file.Load()
	if path == nil {
		return
	}
	now := time.Now().UnixNano()
	opened, err := os.OpenFile(*path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return
	}
	defer opened.Close()
	fmt.Fprintf(opened, "%d %s\n", now, strings.ReplaceAll(fmt.Sprintf(form, values...), "\n", " "))
}

// Memory marks the memory of a process and of those below it, as the kernel counts it for each.
func Memory(what string, process int) {
	path := file.Load()
	if path == nil {
		return
	}
	if _, err := os.Stat(*path + "-memory"); err != nil {
		return
	}
	Mark("memory %s %d %s", what, process, about(process))
}

// Is reports whether the bench has turned on what is called name.
func Is(name string) bool {
	path := file.Load()
	if path == nil {
		return false
	}
	_, err := os.Stat(*path + "-" + name)
	return err == nil
}

// Dump puts text in the file called name, when the bench has turned on dumping.
func Dump(name, text string) {
	if Is("dump") {
		_ = os.WriteFile(*file.Load()+"-"+name, []byte(text), 0o600)
	}
}

// about returns the name and the memory of a process and of its children.
func about(process int) string {
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", process))
	var told []string
	for line := range strings.Lines(string(status)) {
		for _, name := range []string{"Name:", "VmRSS:", "RssAnon:", "RssFile:", "VmPTE:"} {
			if strings.HasPrefix(line, name) {
				told = append(told, strings.Join(strings.Fields(line), " "))
			}
		}
	}
	children, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", process, process))
	for child := range strings.FieldsSeq(string(children)) {
		var number int
		_, _ = fmt.Sscan(child, &number)
		told = append(told, "[", about(number), "]")
	}
	return strings.Join(told, " ")
}

```

## The throwaway change

```diff

diff --git a/internal/door/door.go b/internal/door/door.go
index f9168c4..fc527b9 100644
--- a/internal/door/door.go
+++ b/internal/door/door.go
@@ -23,6 +23,7 @@ import (
 	"github.com/Knatte18/tenter/internal/gitsettings"
 	"github.com/Knatte18/tenter/internal/place"
 	"github.com/Knatte18/tenter/internal/program"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // socketName is the name of the door's socket in the socket folder of each tent that holds git.
@@ -74,6 +75,7 @@ func (*Door) SocketNames(list place.List) []string {
 // Start implements program.Part. It clears up after the camp's last program when that was killed.
 func (door *Door) Start(given program.Given) error {
 	door.given = given
+	trace.To(filepath.Join(given.CampFolder, "trace"))
 	if err := ClearKilled(given.CampFolder); err != nil {
 		given.Report("the git door could not clear up after the last program: " + err.Error())
 	}
@@ -135,6 +137,7 @@ func (door *Door) reportFault(caught any) {
 
 // serveOne answers the one request that comes on connection, and closes it.
 func (door *Door) serveOne(ended context.Context, tent program.Tent, connection net.Conn) {
+	trace.Mark("accepted")
 	stop := context.AfterFunc(ended, func() { connection.Close() })
 	defer stop()
 	_ = connection.SetReadDeadline(time.Now().Add(longestSending))
@@ -145,7 +148,10 @@ func (door *Door) serveOne(ended context.Context, tent program.Tent, connection
 	}
 	asked, stopWatching := whileAsked(ended, connection)
 	defer stopWatching()
-	reply(connection, door.answer(asked, tent, request))
+	trace.Mark("request read")
+	answer := door.answer(asked, tent, request)
+	trace.Mark("answered")
+	reply(connection, answer)
 }
 
 // answer does what request asks for in the name of tent, and returns what the agent is told.
@@ -175,6 +181,7 @@ func (door *Door) answer(asked context.Context, tent program.Tent, request Reque
 	case <-asked.Done():
 		return refusalOf(asked.Err())
 	}
+	trace.Mark("got its turn")
 	limited, cancel := context.WithTimeout(asked, door.limits.Command)
 	defer cancel()
 	did, err := door.do(limited, tent, request)
@@ -209,12 +216,14 @@ func (door *Door) do(ctx context.Context, tent program.Tent, request Request) (o
 	if err != nil {
 		return outcome{}, err
 	}
+	trace.Mark("judged and prepared")
 	if err := small.takeSettings(ctx, reader); err != nil {
 		return outcome{}, err
 	}
 	if err := small.takeCovers(ctx); err != nil {
 		return outcome{}, err
 	}
+	trace.Mark("covers found")
 	if request.Command == commitCommand {
 		return small.commit(ctx, reader, request)
 	}
diff --git a/internal/door/smalltent.go b/internal/door/smalltent.go
index fe242aa..7a58574 100644
--- a/internal/door/smalltent.go
+++ b/internal/door/smalltent.go
@@ -22,6 +22,7 @@ import (
 	"github.com/Knatte18/tenter/internal/repo"
 	"github.com/Knatte18/tenter/internal/safepath"
 	"github.com/Knatte18/tenter/internal/tent"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // Where the files that the door makes for git lie in a small tent.
@@ -207,9 +208,32 @@ func (small *smallTent) placesFor(one run) []place.Place {
 	if one.message != nil {
 		put(place.Place{Path: messageFile, Kind: place.PutIn, Content: one.message})
 	}
+	if trace.Is("few") {
+		var all, few []string
+		for _, other := range places {
+			all = append(all, fmt.Sprintf("%d %s", other.Kind, other.Path))
+		}
+		places = slices.DeleteFunc(places, func(other place.Place) bool { return !small.needs(other) })
+		for _, other := range places {
+			few = append(few, fmt.Sprintf("%d %s", other.Kind, other.Path))
+		}
+		trace.Dump("all", strings.Join(all, "\n"))
+		trace.Dump("kept", strings.Join(few, "\n"))
+	}
 	return places
 }
 
+// needs is a trial: it reports whether git itself needs a place, by a rough rule.
+func (small *smallTent) needs(one place.Place) bool {
+	for _, own := range []string{small.checkout.Folder, small.checkout.CommonFolder, small.git, "/run/tenter",
+		"/usr/lib/x86_64-linux-gnu", "/usr/lib64", "/usr/lib/locale", "/etc/ld.so.cache"} {
+		if place.Covers(one.Path, own) || place.Covers(own, one.Path) {
+			return true
+		}
+	}
+	return false
+}
+
 // ending says how a small tent is ended before git has ended by itself, and what is done before git is started.
 type ending struct {
 	// asked asks git to end when it is closed, and may be nil.
@@ -277,6 +301,8 @@ func (small *smallTent) start(one run, ending ending) (outcome, error) {
 		folder = small.folder
 	}
 	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
+	trace.Mark("tent for %s with %d places", one.arguments[0], len(small.placesFor(one)))
+	defer trace.Mark("tent gone")
 	code, err := tent.Run(tent.Input{
 		Bwrap:  small.bwrap,
 		Filter: filter.BytesWithoutProcesses(),
diff --git a/internal/gitsettings/gitsettings.go b/internal/gitsettings/gitsettings.go
index 5e014c0..7e5da88 100644
--- a/internal/gitsettings/gitsettings.go
+++ b/internal/gitsettings/gitsettings.go
@@ -17,6 +17,7 @@ import (
 	"time"
 
 	"github.com/Knatte18/tenter/internal/repo"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // names holds the settings that are read, as git writes them.
@@ -104,7 +105,9 @@ func (reader Reader) readMatching(folder, pattern string) (Settings, error) {
 			"--get-regexp", pattern)
 		// Outside a repository, git would look for one from the folder it starts in.
 		git.Dir, git.Env = "/", environment
+		trace.Mark("git outside the tents starts")
 		output, err := git.Output()
+		trace.Mark("git outside the tents ended")
 		const noneFound = 1
 		var ended *exec.ExitError
 		switch {
diff --git a/internal/tent/start.go b/internal/tent/start.go
index fe28563..786b994 100644
--- a/internal/tent/start.go
+++ b/internal/tent/start.go
@@ -13,6 +13,7 @@ import (
 
 	"github.com/Knatte18/tenter/internal/inside"
 	"github.com/Knatte18/tenter/internal/place"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // waitUntilReady waits until the tent is made, and returns the number that its first process has outside.
@@ -23,6 +24,7 @@ func (made *tent) waitUntilReady() (int, error) {
 	if err != nil {
 		return 0, made.refusal()
 	}
+	trace.Mark("tent ready")
 	if message.Kind != inside.Ready {
 		return 0, fmt.Errorf("the first program in the tent said %d before it was ready", message.Kind)
 	}
diff --git a/internal/tent/tent.go b/internal/tent/tent.go
index aae7dc3..7abc73c 100644
--- a/internal/tent/tent.go
+++ b/internal/tent/tent.go
@@ -17,6 +17,7 @@ import (
 	"github.com/Knatte18/tenter/internal/inside"
 	"github.com/Knatte18/tenter/internal/place"
 	"github.com/Knatte18/tenter/internal/terminal"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // Program is what a tent is made for.
@@ -168,6 +169,7 @@ func makeAndRun(input Input) (code int, err error) {
 	if err != nil {
 		return 0, err
 	}
+	trace.Mark("bwrap started")
 	defer made.end()
 	defer made.killWhen(input.Ended)()
 	stopEarlyEnd := made.endOnSignal(input)
@@ -181,6 +183,8 @@ func makeAndRun(input Input) (code int, err error) {
 	if err != nil {
 		return 0, err
 	}
+	trace.Mark("mounts checked")
+	trace.Memory("of the tent", made.bwrap.Process.Pid)
 	// The first process cannot have ended while the program in it waits for the start message,
 	// so its number is still its own.
 	waitForTent, err := watchProcess(firstProcess)
@@ -203,6 +207,7 @@ func makeAndRun(input Input) (code int, err error) {
 	if err := made.startProgram(input); err != nil {
 		return 0, err
 	}
+	trace.Mark("git started")
 	defer asker.askWhen(input.Asked)()
 	return made.finish(input, waitForTent), nil
 }
@@ -257,6 +262,7 @@ func begin(input Input) (made *tent, err error) {
 			checked.release()
 		}
 	}()
+	trace.Mark("mounts planned")
 	if err := checkOpenFiles(planned); err != nil {
 		return nil, err
 	}
@@ -328,6 +334,7 @@ func (made *tent) finish(input Input, waitForTent func()) int {
 	code, isKnown := made.waitUntilEnded(input)
 	// What an agent sends as an end counts only when bwrap ends too.
 	_ = made.bwrap.Wait()
+	trace.Mark("bwrap ended")
 	if !isKnown {
 		code = inside.ExitCode(made.bwrap.ProcessState.Sys().(syscall.WaitStatus))
 	}

```

# Trial: is the git door slower in a repository that borrows objects?

With 40 tents, `git add` and `git commit` through [the git door](../design/git.md#the-git-door) had been up to ten times slower
in a repository that borrows objects, through `objects/info/alternates`, than in an ordinary one.
Is there such a gap, and what makes it?

```yaml
status:   open
outcome:  open; no gap was found that comes from the borrowing, and the earlier tenfold gap was not reproduced. Taken in turn, the borrowing repository was the slower one in 74 of 156 pairs, and used the same processor time. The time goes to waiting, by all signs for the kernel's lock on mounts, which the whole machine shares, so a kind that is timed at another moment gets another time. There is nothing to mend for borrowed objects
date:     2027-01-02
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 30 GB of memory and 33 GB of swap
tools:    tenter and tenter-proxy built from commit c6cb382; bubblewrap 0.11.1, git 2.53.0, Rust 1.100.1
method:   stand-ins for agents in real tents, in throwaway camps that took the two kinds of repository in turn, command by command, on a machine that was very busy with other work
```

## The answer

**No gap was found that comes from the borrowed objects.**
The two kinds took turns, with 1, 5, 10, 20 and 40 tents for each kind.
The stronger evidence is that both used the same processor time.
The times say less where the earlier gap was seen: with 40 tents there are only 10 pairs,
with `git add` at 1964 ms borrowing against 1554 ordinary, and `git commit` at 1227 against 1488.
That rules out a tenfold gap there, but not one of a fourth.

**The time goes to making the two git rooms of a command, and there to waiting.**
By all signs, each `mount` and each look at the list of mounts waits for a lock that all mounts on the machine share.
A command uses 40 to 100 ms of processor time, however long it takes.

**So its time follows how much others on the machine mount at that moment**, other tents included.
Mount work beside an ordinary repository made its `git add` twice as slow, which is a gap of the same sort with nothing borrowed.
The earlier figures timed one kind after the other, minutes apart.
Timing one kind after the other, tried here at a higher load, gave no such gap:
the borrowing repository came first and had the shortest `git add`, 3605 ms against 4172 and 4215.
So the tenfold gap was not reproduced.
Mount work of others at that moment could have made it, but those runs cannot be looked at again.

**Nothing needs mending for borrowed objects.**
A borrowing repository has one place more in each room, of about 60.

## Is there a gap?

Two projects were alike in all but one thing: in one, the repository was made with `git clone --shared`, and in the other as a full clone.
Both held the same lender, 2000 small files and 30 worktrees.
Each command was sent to all tents of one kind, and then to all of the other. The order was turned around every other round.
Times are medians in milliseconds, borrowing / ordinary. *Pairs* counts how often the borrowing one took longer for a whole command of all its tents.

| Tents for each kind | Rounds | `git add` | `git commit` | Pairs | Load |
| --- | --- | --- | --- | --- | --- |
| 1 | 20 | 229 / 245 | 164 / 212 | 19 of 40 | 70 to 112 |
| 1, with timers | 15 | 410 / 575 | 390 / 604 | 14 of 30 | 62 to 72 |
| 5 | 13 | 551 / 554 | 502 / 525 | 14 of 26 | 64 to 86 |
| 10, with timers | 6 | 821 / 917 | 833 / 884 | 5 of 12 | 55 to 60 |
| 10 | 7 | 1440 / 1947 | 1768 / 1512 | 6 of 14 | 79 to 88 |
| 10, with timers | 8 | 410 / 425 | 504 / 534 | 7 of 16 | 57 to 76 |
| 20, over 4 s, with timers | 4 | 938 / 980 | 1010 / 992 | 4 of 8 | 46 to 49 |
| 40 that served both kinds, over 2 s | 5 | 1964 / 1554 | 1227 / 1488 | 5 of 10 | 45 to 57 |

- **In all, the borrowing one was slower in 74 of 156 pairs**, as chance would give.
  Of the pairs, 70 are from runs with one tent for each kind, 26 from 5 tents, 42 from 10, 8 from 20 and 10 from 40.
  With 40 tents it was slower for `add` and faster for `commit`.
- **Processor time was the same**: 72.7 ms for a command with borrowed objects and 72.3 ms without.
  These are means over 1140 commands of each kind, in all runs of the table but the first.
  They count the camp daemon and all that it started.
- **The same repository was more than four times slower in another run with as many tents**,
  as with 10 tents and 425 against 1947 ms. That is more than any difference between the kinds.

**The earlier figures** had 40 tents over 30 worktrees, 5 rounds with a pause of 5 s, and a load of 21 to 47.
Medians of `git add` / `git commit`, in the order timed:

| Run | First | Second | Third |
| --- | --- | --- | --- |
| 1 | borrowing 1915 / 1625 | ordinary 197 / 205 | |
| 2 | borrowing 1901 / 1703 | ordinary 186 / 214 | |
| 3 | ordinary 484 / 508 | borrowing 1018 / 834 | ordinary 1003 / 883 |
| 4 | ordinary 947 / 978 | borrowing 1813 / 1810 | ordinary 581 / 672 |

**One kind after the other** here, as the earlier figures were taken,
each with 40 tents and 5 rounds, over 4.5 s for each command:

| Order | Kind | `git add` | `git commit` | Load |
| --- | --- | --- | --- | --- |
| First | Borrowing | 3605 | 4187 | 91 to 112 |
| Second | Ordinary | 4172 | 4607 | 79 to 90 |
| Third, cut off in the last round | Ordinary | 4215 | 3945 | 96 to 102 |

In the last round of the third, 37 commands of the ordinary repository took 19 s in the median and up to 30 s,
where its four rounds before took 3.6 to 4.2 s.
Nothing in the repository had changed.

## Where the time goes

A copy of tenter wrote the time of each step. Medians in milliseconds of `git add`, borrowing / ordinary:

| Step | 10 tents | 20 tents |
| --- | --- | --- |
| Wait for a turn | 0 / 0 | 0 / 0 |
| Read the list and decide the places | 20 / 18 | 5 / 5 |
| Make the room for questions, and the first question | 307 / 304 | 420 / 413 |
| Look for other repositories and ask which files git knows | 12 / 16 | 8 / 10 |
| The room for the command, with git in it | 317 / 374 | 447 / 438 |
| End the room for questions | 9 / 12 | 8 / 8 |
| **The whole command** | 797 / 898 | 912 / 960 |
| Load | 55 to 60 | 46 to 49 |

The two columns are the runs of the first table with timers, of 6 rounds with 10 tents and of 4 with 20.

- Medians of steps do not add up to the median of the whole.
  With 10 tents the named steps sum to 665 / 724 ms against 797 / 898,
  so some 130 to 170 ms lie outside them or come from taking medians.
- The room for the command holds making it, git itself and ending it.
  Making it took 245 / 248 ms with 10 tents, as a median over `git add` and `git commit`,
  so the time left for git and the ending of a `git add` cannot be read from these figures.
  The two were not timed apart.
- The whole command is timed here in the camp daemon, and in the first table in the tent.
- No worktree had two tents in these two runs, so none waited for a turn.
- **Making the rooms is most of it.**
- Each question to git in a room that is made took 5 to 15 ms in the median.

## What differs in a room

With one tent of each kind, at a load of 56 to 68,
every system call of the camp was written down for 12 commands of each kind:

| | Borrowing | Ordinary |
| --- | --- | --- |
| Rooms for each command | 2 | 2 |
| Git processes for each command | 6 | 6 |
| Lines in the record of system calls | 407 726 | 407 582 |
| `mount` calls | 3384 | 3336 |
| Looks at a list of mounts | 1720 | 1696 |
| Looks at the lender's single objects | 1200 | 0 |
| Places in the room for questions, and mounts | 60, 72 | 59, 71 |
| Places in the room for the command of a `commit`, and mounts | 61, 75 | 60, 74 |

The 1200 looks are 100 for each command: git looks for an object in the repository's own folder, then in the lender's.
All system calls differ by only 144 of some 407 700, so these looks are offset elsewhere or not explained.
The equal processor time shows that they cost nothing that can be seen.

**Line by line, the places differ in one**: the lender's `.git/objects`, open for reading.
The closed folder over the lender is there in both, since the lender lay in both projects.
The one place takes two `mount` calls of some 140 in a room, or 1.4 %.

## Why making a room takes so long

A bare `bwrap` with 72 mounts, without tenter, showed the same at a load of about 120.
**It used 2.6 ms of processor time, and took 822 ms in the median**, between 62 and 3323.
In one that was followed with `strace`, 126 `mount` calls took 10.8 ms each on average.

So little processor time in so long a run shows waiting, but not for what, since a process that waits for a processor uses none either.
The evidence for the lock is where the processes stood, and the control with loops that only calculate, below.

`bwrap` processes that could not be interrupted stood in `m_start`, which reads the list of mounts,
and in `do_lock_mount`, which adds one.
Both take the lock that all mounts share.
How many looks found them there, and whose processes they were, was not kept.
[The trial of scale](scale-trial.md#why-the-git-door-gets-slow) counted with 40 tents:
of the `bwrap` processes that could not be interrupted, two of three stood in `m_start` and one of ten in `do_lock_mount`.

**The suspected cause was then added.** First beside the bare `bwrap`, in turns of 2.5 s:

| Beside it | Median | Runs |
| --- | --- | --- |
| Nothing of the trial | 35 ms | 101 |
| Four loops that only calculate | 33 ms | 96 |
| Four loops that make and end a `bwrap` with 72 mounts | 88 ms | 64 |

Then beside the git door, with 10 tents in the ordinary repository:

| | `git add` | Processor time | `git commit` | Load |
| --- | --- | --- | --- | --- |
| Borrowing | 410 ms | 57 ms | 504 ms | 57 to 76 |
| Ordinary | 425 ms | 60 ms | 534 ms | 59 to 76 |
| **Ordinary, with the four mounting loops** | 868 ms | 59 ms | 990 ms | 59 to 74 |

The four loops that only calculate were not run beside the door,
so the extra time there can hold some waiting for a processor.

The mean load was the same, about 80, in all three rows with the bare `bwrap`.
**So the load does not tell how slow the door will be.** The time of a bare `bwrap` with many mounts tells more.

In the last table, the two ordinary rows used the same worktrees.
The second `commit` of each round therefore found nothing to commit, in turn for the one and the other. The `add` is the cleaner figure.

## What was ruled out

- **A large gap that stays when the kinds take turns**: none was found.
- **Waiting for a turn**: 0 ms where no worktree was shared, and the line goes by worktree in both kinds.
- **More rooms or more git processes**: the same number.
- **A step that grows with tents in a borrowing repository**: one place more with 1 tent and with 20.
  Every borrowing repository had 30 worktrees, so growth with the worktrees was not looked at there.
  In an ordinary repository the mounts do grow with them, as [the smallest mending](#the-smallest-mending) shows.
- **How the worktrees were made**: in the same way in both kinds.

**Tents that are still being started are not settled.**
One run timed an ordinary repository while its 40 tents started, at a load of 46 to 55.
Its first `git add` took 2576 ms against 2324 for the whole run, 11 % more,
and its first `git commit` 2361 against 2546.
Its second round was the fastest, and no borrowing repository was timed that way.

**Packed against loose objects is not settled.**
A run with four kinds, two of them packed, was cut off in a slow moment after one round, so its figures say nothing.
[The trial of steady use](trial-steady-use.md#case-1-twenty-minutes) found no effect of loose objects in an ordinary repository.

## The smallest mending

**For borrowed objects: none.** Without the one place, a room would have 1.4 % fewer `mount` calls.
That cannot be seen in any figure here, and git needs the folder.

**What would help every repository is fewer mounts in a room.**
Each other worktree in an open folder gets a closed folder of its own, which is one mount.
With 5 tents of each kind, in turn for 13 rounds, in ordinary repositories:

| Worktrees | Mounts in the room for questions and in that of a `git add` | `git add` | `git commit` | Load |
| --- | --- | --- | --- | --- |
| 30 | 71 and 75 | 554 ms | 525 ms | 64 to 86 |
| 10 | 51 and 55 | 415 ms | 505 ms | 64 to 82 |

- With 20 mounts fewer, `git add` was a fourth faster and `git commit` 4 % faster, in 17 of 26 pairs.
  The gain is therefore no sure figure.
- One closed folder over a folder that holds nothing but other worktrees would give about that.
  The worktree of the command would then need a place inside it. Whether all promises of the room still hold was not looked into.
- Fewer worktrees that the policy opens should give fewer mounts in the same way:
  keep the worktrees in a folder that the policy does not open, and open only those that an agent needs.
  That was not timed.

## How it was run

- One camp for each kind, and one camp with both for the 40 tents that served both.
  Each tent ran a small `bash` script that waited for a line, changed a file of its own, and timed the command in the tent.
- The commands of all tents were sent at once, or spread over the time that the table gives.
- The processor time is that of the camp daemon with its ended children, from `/proc`, in steps of 10 ms for each round.
- **The timers were a throwaway change in a copy**, and the runs without them used tenter as it is.
- Each row of the first table is one run.
  A run was meant to have at most five rounds, so the rows with 6 to 20 rounds had more than planned.
- Three runs had one tent for each kind: two are in the first table, and one gave the record of system calls.
- Eight runs had 40 tents in all:
  - the row of the first table where 40 tents served both kinds, and the row with 20 tents for each kind;
  - the three runs one kind after the other;
  - the run that was timed while its tents started;
  - one that was cut off by a time limit of the trial in its first round, and one that hardly began.
- The one that hardly began lasted the longest, about three and a half minutes,
  where a run with 40 tents was meant to stay under two.
- With 40 tents over 30 worktrees, two tents shared ten of them. The second `commit` there often found nothing to commit,
  since the first had taken both files. Such commands count in the times. No command failed in another way.
- The machine was never quiet, and its load changed within minutes, also through other programs that make tents.
- All camps and tents of the trial were ended, and its folder was removed.

## What was not tried

- A quiet machine, and another file system or kernel.
- 40 tents at a load below 45: the earlier figures had 21 to 47, and the runs with 40 tents here 45 to 115.
- A lender of a lender, and a lender that the tent does not open.
- Other commands than `git add` of one file and `git commit -m`.
- A large repository, or one with a long history, that borrows its objects.

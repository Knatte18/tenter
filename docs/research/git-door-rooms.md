# Measurement: a faster way to run git in the git door

Which way of running git keeps today's locks in [the git door](../design/git.md#the-git-door),
and gets a `git add` and a `git commit` under about 1 s with 40 tents that never pause, and under about 50 ms with one?
[The earlier measurement](git-door-bench.md) shows what the door costs and where the time goes. This one builds on it.

```yaml
status:   answered 2026-12-28
outcome:  two rooms for each command are built, without the limit on rooms, and cut the time by a third to a half; timed again after a faster search for sockets, both figures are reached by the median, but 40 busy tents were only shown to reach theirs while other programs use at most two of the 12 processors; the advice is to leave the limit out
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory, ext4 on an NVMe disk
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1
tools:    git 2.53.0, bubblewrap 0.11.1
method:   bare rooms made with bwrap alone, and throwaway prototypes in real camps and tents, on a machine busy with other work
```

## Recommendation

This was the advice before anything was built.
[The last timing](#timed-again-after-the-faster-search-for-sockets) advises against the limit on rooms.

**Build way B: two rooms for each command.
One is only for reading and answers all the questions, and the other is for the command that writes.
As the last step, let the guard make at most four rooms at a time,
and keep that limit only if a new run with pausing tents shows no slow tail.**

- **It reaches both figures with the limit, by the median.**
  With one tent, an `add` and a `commit` take 43 to 48 ms, against 62 to 77 today.
  With 40 tents that never pause they take 0.70 to 0.85 s, against 1.4 to 2.5 s.
  Of 100 commands, 95 stayed within about 65 ms for an `add` with one tent, and within 0.77 to 0.95 s with 40.
- **The limit gives a margin, and is not shown to be needed.**
  In the three runs that timed B both ways with 40 tents,
  an `add` took 0.88, 0.91 and 0.98 s without the limit and 0.70, 0.76 and 0.79 s with four,
  and a `commit` 0.85, 0.89 and 0.98 s against 0.71, 0.74 and 0.85 s.
  B without it took 0.99 to 1.36 s in the two other runs, at a load of 21 to 41, where the limit was not timed.
- **It keeps today's locks** once [the second path](#what-is-left-to-build-in-b) is closed again,
  and nothing stays between commands.
  [What it then weakens](#what-each-way-weakens) is one wall behind another, in a room where nothing can be written.
- **The work is of medium size.** The prototype adds some 400 lines, a part of them for the measuring.
  What is left is mostly care: [the points to get right](#what-is-left-to-build-in-b),
  the tests that attack the new room, and the design.
  The limit on rooms is a few lines.
- **One thing speaks against the limit.** With tents that pause, one of two runs had a slow tail
  while other programs used much of the machine: 5 of 100 commands took over 2.3 s.
  [That run](#40-tents-that-pause) does not show whether the limit or the load caused it.

Way C, a room for the questions that stays, is faster still: 30 to 37 ms and 0.6 to 0.8 s.
It holds about 3 MB and three processes for each agent,
and a first program that was taken over would live on to the next command.
Since B reaches the figures, that price buys little.

## What was built

Way B is built, with no limit on how many rooms are made at a time.
[The design](../design/git.md#the-git-door) describes it.
This section is about the first timing of it, and [the next](#timed-again-after-the-faster-search-for-sockets) about a later one.
The rest of this report is about the prototype.

The times are medians in the least and the most round, on the machine above while other programs worked.
"Before" is commit `2a0ea84`. The limit was timed in the same camp, in turns with the way without it.

| | Before | Two rooms | Two rooms, at most four made at a time |
| --- | --- | --- | --- |
| `add`, 1 tent | 94 to 108 ms | 54 to 60 | |
| `commit`, 1 tent | 79 to 92 ms | 53 to 57 | |
| Load, 1 tent | 11 to 15 | 12 to 15 | |
| `add`, 40 tents that never pause | 2.14 to 2.95 s | 1.00 to 1.64 | 0.90 to 1.18 |
| `commit`, 40 tents that never pause | 1.72 to 2.14 s | 0.99 to 1.63 | 0.84 to 1.11 |
| Load, 40 tents that never pause | 10 to 31 | 26 to 47 | 26 to 47 |
| `add`, 40 tents that pause | | 70 to 122 ms | 72 to 78 |
| `commit`, 40 tents that pause | | 68 to 125 ms | 68 to 75 |
| Load, 40 tents that pause | | 3 to 26 | 3 to 20 |

- One tent did 60 rounds in each of two runs.
  With 40 tents that never pause there were four rounds of 200 commits before, and six of each way after.
  With 40 that pause there were four rounds of 120 commits of each way.
- **Neither figure was reached at these loads.**
  One tent missed 50 ms by 3 to 10 ms, and 40 busy tents missed 1 s in most rounds without the limit.
- **The limit is left out, since the runs did not settle whether it gives a slow tail.**
  With tents that pause, one round of four with it had one: 5 of 100 `add` took over 0.65 s, and the slowest 1.9 s.
  One round of four without it had one too: 5 of 100 took over 1.2 s, and the slowest 2.6 s.
  Both were the rounds in which the programs on the machine used the most processor time.
  The limit gave no clear gain there. With busy tents it did:
  the middle one of the six medians was 0.92 s for an `add` and 0.95 s for a `commit`, against 1.17 and 1.14 s without it.
- **One round without the limit was far slower.**
  With 40 busy tents, 5 of 100 commits took over 12 s, while the load rose from 26 to 46.
  All programs together used 311 s of processor time in it, against 78 to 139 s in the others.
  The code of the door holds no wait that explains it.
  No command came to the time limit of 60 s. The only fixed wait before an answer is one second,
  when the camp daemon has too many open files, and a room is made again only when a socket to cover has gone away.
  What took the processor time was not looked for.

What was tried of the two points that were only read from the code:

- A git in the room for questions read an open file of a nested repository, and could read no closed file in it.
- A socket that was made while the questions were asked was refused by Landlock on this machine.

That a git reaches such a socket on a Linux whose Landlock cannot refuse it follows from the room looking for sockets once,
and was not run.
Read from the code, that git can also read your own ignore file, which lies in that room even when the tent may not open it.

## Timed again after the faster search for sockets

Commit `3b42236` reads the kernel's list of sockets with a hand-written reader.
The built door was then timed again on the same machine, with the limit of four rooms built again for the runs only.

1. **Both figures are reached by the median.**
   One tent takes 43 to 49 ms.
   40 tents that never pause take 0.77 to 0.86 s without the limit, while other programs use at most two of the 12 processors.
   In one of the three rounds with that little other work, 36 of 400 commands still took over 1 s.
   With other programs on seven processors they took 1.25 and 1.36 s.
   No round without the limit had between two and seven processors of other work,
   and with the limit, at 4.4 and 4.7, they took 0.98 to 1.04 s.
2. **Leave the limit out.** It saves about 8 to 15 % with 40 tents that never pause, where the figure is reached without it.
   With tents that pause, which is closer to how agents work, it saves 2 to 5 ms of about 70.
   No command took over 1 s with the limit there,
   but no round with it had as much other work as the one round without it that had a slow tail.
   That round shows that the tail needs no limit to appear, and these runs do not show whether the limit makes it worse.

"Others" is how many processors the other programs on the machine used on average:
the processor time of all programs, less that of the control group that held the bench with its camp and tents,
divided by the time that the round took.
Rounds are compared by "Others" and not by the load,
since the bench raises the load itself, and the load of one round carries into the next.
The other times are the median, and in brackets the time that 95 of 100 commands stayed within.

**One tent**, 60 rounds in each run:

| Run | `add` | `commit` | Others | Load |
| --- | --- | --- | --- | --- |
| 1 | 44 ms (54) | 43 (49) | 2.6 | 3 |
| 2 | 49 ms (290) | 48 (195) | 6.9 | 19 to 18 |
| 3 | 48 ms (53) | 46 (56) | 2.8 | 28 to 26 |

With other programs on seven processors the median held, but the slowest `add` took 0.47 s.

**40 tents that never pause**, 200 commits in each round, in the order they were run:

| Run | Way | `add` | `commit` | Over 1 s, of 400 | Others | Load |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | No limit | 0.84 s (0.97) | 0.81 (0.95) | 3 | 1.6 | 3 to 7 |
| 1 | At most four | 0.72 s (0.83) | 0.78 (0.85) | 0 | 2.2 | 7 to 8 |
| 1 | At most four | 0.65 s (0.80) | 0.67 (0.81) | 0 | 1.5 | 8 |
| 1 | No limit | 0.78 s (0.85) | 0.77 (0.87) | 0 | 0.9 | 8 to 13 |
| 2 | No limit | 0.86 s (1.08) | 0.85 (0.96) | 36 | 1.7 | 16 to 21 |
| 2 | At most four | 1.01 s (1.12) | 1.04 (1.20) | 275 | 4.7 | 21 to 20 |
| 2 | At most four | 0.98 s (1.08) | 1.00 (1.08) | 165 | 4.4 | 20 to 19 |
| 2 | No limit | 1.36 s (3.94) | 1.25 (4.06) | 350 | 7.3 | 19 to 29 |

- Only the first run compares the two ways, since its four rounds had other programs on at most 2.2 processors.
  The mean of the two medians there is 0.81 s for an `add` and 0.79 for a `commit` without the limit,
  and 0.68 and 0.73 with it.
- In the second run the other work differed too much between the two ways,
  so its first round counts for the figure of 1 s but not for the limit.

**40 tents that pause** 5 to 30 s before each of three commits, 120 commits in each round, sorted by the other work:

| Others | Way | `add` | `commit` | Slowest `add` | Slowest `commit` | Over 1 s, of 240 | Load |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 2.0 | At most four | 66 ms (77) | 63 (74) | 84 ms | 80 | 0 | 3 to 2 |
| 2.0 | No limit | 68 ms (84) | 65 (78) | 184 ms | 99 | 0 | 12 to 5 |
| 2.9 | At most four | 65 ms (99) | 63 (89) | 238 ms | 216 | 0 | 5 to 4 |
| 3.2 | At most four | 67 ms (121) | 64 (135) | 460 ms | 415 | 0 | 17 to 7 |
| 3.2 | No limit | 72 ms (138) | 67 (122) | 362 ms | 157 | 0 | 4 to 3 |
| 3.6 | No limit | 70 ms (153) | 68 (144) | 285 ms | 311 | 0 | 6 to 5 |
| 4.0 | At most four | 67 ms (153) | 64 (150) | 588 ms | 498 | 0 | 4 to 6 |
| 5.4 | No limit | 75 ms (1964) | 73 (1887) | 2593 ms | 2455 | 23 | 7 to 16 |

- Rounds with about the same other work are compared, 2.0 with 2.0, 3.2 with 3.2 and 3.6 with 4.0,
  and the limit saved 2 to 5 ms in the medians there.
  The rounds at 2.9 and 5.4 have no match.
- **The slow tail came without the limit, and in the round with the most other work.**
  The two slow rounds [of the first timing](#what-was-built) were also those with the most, one of each way.
  The tail therefore goes with other work, and needs no limit to appear.
- At 3.2 to 4.0 processors of other work, the slowest few commands were slower with the limit, 0.4 to 0.6 s against 0.2 to 0.4.
  That is one or two commands of 120, and may be chance.
- No round with the limit had more than 4.0 processors of other work.
  Whether it makes the tail better or worse on a fuller machine is not known.

The limit has a price that was not timed. With it, four rooms that are slow to make hold up every tent of the camp.
That is read from how it works, and was not tried.

How it was run:

- Each tent had a repository of its own with ten small files.
  For each commit, a program in the tent wrote one file anew,
  and then timed `git add` of it and `git commit`, one after the other.
- With 40 tents that never pause, each tent did five such pairs in a round, all tents at once.
- The one tent ran without the limit.
- The camps ran tenter's code in a test program, as for the prototype.
- The bench and the limit are not in the repository.
  The code at the end of this report is the prototype's and did not make these figures.
- With pausing tents there were four runs of one round of each way. Two had the limit last, and two had it first.
  Each run made a camp of its own.
- A room counted against the limit from when it was begun until its mounts were checked.
  Both rooms of a command counted, but not at the same time.
- No command failed. No quiet machine was waited for.
- How much of the change since the first timing comes from the faster search was not measured,
  since the other work on the machine was not the same.

## What Linux waits for

**The kernel has one lock for changing and listing mounts on the whole machine, and rooms queue for it.**
Fewer rooms matter most, then fewer mounts in each. Fewer namespaces matter least.

Bare rooms with every namespace of a git room, and a program that ends at once.
Each time is the median in milliseconds of two series, and "rooms" is how many were made in a second.
The load average of the last minute went from 3 to 18 while the table of mounts was made,
from 33 to 31 for the namespaces, from 31 to 29 for what the rooms wait for,
and from 16 to 20 for the rooms made like the door's.

| Mounts | 1 at a time | 4 at once | 12 at once | 40 at once | Rooms, 1 | Rooms, 4 | Rooms, 12 | Rooms, 40 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 0 | 2.8, 3.2 | 5.0, 6.2 | 16, 11 | 45, 50 | 345, 314 | 779, 614 | 711, 1002 | 854, 728 |
| 8 | 3.6, 3.2 | 7.0, 6.6 | 28, 20 | 66, 70 | 272, 302 | 555, 596 | 394, 584 | 553, 538 |
| 22 | 4.2, 4.3 | 7.3, 8.6 | 30, 23 | 97, 107 | 226, 224 | 526, 445 | 388, 514 | 402, 352 |
| 100 | 11.8, 13.3 | 30, 29 | 73, 95 | 355, 384 | 83, 77 | 121, 137 | 158, 126 | 102, 102 |

- **Four rooms at once are about as many as the machine can make.**
  With 22 mounts, 40 at once gave no more rooms in a second than 4 did. Each took twelve times as long.
- **The rooms wait, and do not work.** A room with 22 mounts took 92 ms with 40 at once, and used 9 ms of processor time.

  | Processor time of a room, in the kernel and outside it | 1 at a time | 4 | 12 | 40 at once |
  | --- | --- | --- | --- | --- |
  | 0 mounts | 3.0 and 0.4 ms | 4.2 and 0.2 | 5.2 and 0.2 | 5.4 and 0.3 |
  | 22 mounts | 4.1 and 0.7 ms | 5.4 and 0.8 | 7.2 and 1.0 | 7.8 and 1.2 |

  These are for rooms without a process namespace, since Linux does not count the first process of a room with one.
  For 100 mounts there is only the use of the whole machine, other programs included:
  31 to 34 ms in the kernel for each room, with 40 at once.
- **What they wait for.** Linux shows where in the kernel a process sleeps, in `/proc/<number>/wchan`.
  With 40 rooms at once and 22 mounts,
  the process that sets a room up was found waiting for that lock in 77 of 100 looks:
  48 in `m_start`, where it reads the list of mounts, and 29 in `do_lock_mount`, where it adds one.
  With one room at a time it was found there in none.
  In the real door with 40 tents it was 70 of 100.
- **`bwrap` makes it worse.** It reads the whole list again after each folder or file that it mounts, as `strace` shows.
  The cost of a mount therefore grows with the number that are there,
  and the 48 mounts of the machine itself count too:
  started where only 12 were, a room with 22 mounts took 79 and 88 ms with 40 at once, in place of 97 and 107.
- **Namespaces cost little.** Milliseconds for each room, from the second and quieter series:

  | | All | Without network | Without processes | Without IPC | Without host name | Without cgroup | Only user and mounts |
  | --- | --- | --- | --- | --- | --- | --- | --- |
  | 0 mounts, 1 at a time | 3.8 | 2.9 | 3.5 | 3.0 | 3.0 | 3.7 | 2.4 |
  | 22 mounts, 1 at a time | 5.0 | 4.7 | 5.1 | 5.2 | 5.1 | 5.0 | 3.9 |
  | 0 mounts, 40 at once | 48 | 40 | 47 | 41 | 43 | 47 | 39 |
  | 22 mounts, 40 at once | 99 | 88 | 92 | 94 | 98 | 97 | 85 |

  With 22 mounts and 40 at once, leaving all five out saved about a seventh in the second series, 98.7 to 84.5 ms,
  and about 4 % in the first, 102.4 to 98.6 ms.
  Each of the five is a lock.

A git room of the door has 35 mounts, `/proc` and the parts of `/dev` among them.
With 40 tents, 329 to 403 ms of each room went to making it, and 8 to planning it.
A bare room made as much like it as could be took about 200 ms. What makes the other half was not found.

## The ways compared

All times are medians, from the least to the most over the series.
"B, 4" makes at most four rooms at a time.
It was not timed with one tent, which never has more than one room being made.
Way D was not built, since [its answers](#what-each-way-weakens) rule it out.
Its times are estimated from one `git ls-files` under Landlock and the filter: 3.2 ms, against 1.0 alone.

| | A: as today | B: two rooms | B, 4 | C: a room that stays | D: Landlock |
| --- | --- | --- | --- | --- | --- |
| `add`, 1 tent | 74 to 77 ms | 46 to 48 | as B | 33 to 37 | about as C, estimated |
| `commit`, 1 tent | 62 to 69 ms | 43 to 48 | as B | 30 to 34 | about as C, estimated |
| `add`, 10 tents | 236 to 322 ms | 150 to 158 | 138 to 196 | 81 to 102 | |
| `commit`, 10 tents | 182 to 268 ms | 134 to 156 | 137 to 174 | 78 to 91 | |
| `add`, 40 tents | 1.65 to 2.49 s | 0.88 to 1.36 | 0.70 to 0.79 | 0.62 to 0.78 | |
| `commit`, 40 tents | 1.37 to 2.02 s | 0.85 to 1.31 | 0.71 to 0.85 | 0.59 to 0.75 | |
| Commits in a second, 40 tents | 8 to 13 | 14 to 22 | 24 to 28 | 24 to 30 | |
| Memory while no command runs, 1, 40 and 120 agents | none | none | none | 3, 120 and about 360 MB | none |
| Processes that stay for each agent | none | none | none | 3 | none |
| Most memory seen with 40 busy tents | 57 to 66 MB | 116 to 138 MB | 87 to 111 MB | 178 MB | |
| What it weakens | | Hardly anything, once the second path is closed | Hardly anything, once the second path is closed | A little, once the second path is closed | Much |
| Size of the work | | Medium | Medium | Large | Large |

- **No command failed and no commit was lost**, in any way.
- C's first command makes the room: 44 to 55 ms with one tent, and 1.0 to 1.3 s with 40. The table leaves it out.
- A and B with 10 tents each had one more series, at 466 and 592 ms for an `add`,
  while other programs took most of the processors.
- **The limit alone does not do it.** Today's way with at most four rooms at a time took 1.6 to 2.0 s for an `add`.
  With eight, B took 0.88 and 0.94 s for an `add`, and C 0.45 to 0.69 s.
- A question in B or C takes 3 ms, against 14 in a room of its own.
  Git's own part is 1 ms. The rest is tenter's own file, which starts first to lay the filter on.
- The memory is what the processes hold for themselves, page tables included.
  It leaves out tenter's own file, which all of them share, and what the kernel holds.
  The figure for 120 agents is counted from the one for 40.

One tent took turns between the ways, 30 rounds, at a load of 18 to 15.
The runs with 10 and 40 tents did each way as one block of five rounds, the second time in the other order.
In the three runs with 10 tents the load was 9 to 11, 36 to 33 and 18 to 24.
In the five with 40 it was 11 to 38, 33 to 44, 9 to 18, 13 to 25 and 20 to 27.

### 40 tents that pause

Each tent waited a random 5 to 30 s before each of three commits.
The times are medians, with the time that 95 of 100 commands stayed within.

| Run | Way | `add` | `commit` | Load | Processor time of all programs on the machine |
| --- | --- | --- | --- | --- | --- |
| 1 | A | 132 ms (613) | 107 (273) | 19 to 8 | 236 s |
| 1 | B, 4 | 74 (260) | 71 (207) | 8 to 6 | 251 s |
| 2 | B, 4 | 125 (2928) | 103 (2345) | 6 to 15 | 487 s |
| 2 | A | 137 (268) | 114 (162) | 14 to 9 | 285 s |

With pauses, a command takes about a tenth of a second today.
B took 44 % off the median `add` in the first run, and 34 % off the `commit`.
In the second it won about 10 %, and had the slow tail.
The whole machine used about twice as much processor time in that part as in the others.

## Would fewer questions do?

Yes, but in B it is hardly worth it, since a question costs 3 ms there and no room.

- One `git ls-files -t --stage --modified --deleted --others` answers two questions,
  and marks which file belongs to which.
  It fits only a command for the whole checkout: with paths, the first question must still be about all files.
- The guard could read the last commit from the files in the git folder,
  but there are two forms of those, and git knows both.

In today's way each would save a room: about 14 ms with one tent, and a fifth to a fourth of the time with many.
That does not reach the figures.

## What each way weakens

A program stood in for git in the room for questions, and tried what a git that an agent has fooled could.
"Refused" is what the kernel answered.
The answers for A come from how its rooms are made.
Those for D come from a program under Landlock and today's filter, without a room.

| Can such a git … | A: as today | B | C | D |
| --- | --- | --- | --- | --- |
| Start another program? | No | No, refused | No, refused | No, refused |
| Write anywhere? | In `/tmp` and the home folder of the room | No, all of it is read-only | No, all of it is read-only | Not in files. **It can change their rights, times and attributes** |
| Reach the network? | No | No | No | **Yes, with UDP**, unless the filter refuses it |
| Reach the process that starts it? | There is none beside it | It can end it, but not attach to it or read its memory | As B | It cannot signal or attach. **It can lower limits of the user's other processes** |
| Live on until a later command? | No, the room is gone | No, the room is gone | Not git itself | No |

For B, the program in git's place was allowed to send signal 0 to the first program, which ends nothing.
That it could therefore end it is concluded from this, and was not tried.

**B.** The first program in the room for questions stays under the ordinary filter of a tent,
since it must start git several times.
Each git gets today's filter right before it starts, so no git can start anything.
Git and that program share the room, as [the earlier report](git-door-bench.md#three-ways-to-run-git) feared,
but that program has closed itself to such things:
Linux refused git to attach to it, to open its memory and to list its open files.
If git took it over in some other way, it could start programs in a room without network where nothing can be written,
and give the guard false answers until the command is over.
The room that writes is as today, with every closed place closed.

- Two things are open a little longer or wider than today. Neither shows the agent anything new:
  - A closed file that someone outside replaces can be read in the room until the questions are over,
    and not only until one git ends.
    The asking tent itself [can read such a file](../design/limits.md) for as long as it lives.
  - The real `info/attributes` lies in the room for all questions, at a second path. It names filters, and none can start.
- **The second path is also a hole of the prototype, which must be closed before B is built.**
  The room mounts the whole shared git folder again at `/run/tenter/common`, without the closed places in it,
  so a git there can read one, such as another worktree's folder.
  The trial did not try that. [What is left to build](#what-is-left-to-build-in-b) says what to do.
- **A socket made while the questions are asked is not covered in their room.**
  Today each room looks for sockets to cover when it is made.
  B's room for questions looks once, and is used for all of them.
  Landlock still refuses such a socket where the kernel can.
  [The earlier report](git-door-bench.md#what-could-be-made-faster) calls one search for each command a small weakening.
- **No question has the covers over nested repositories.**
  Today `check-attr`, `rev-parse`, `cat-file` and `version` run after the covers are known, and have them.
  `config`, `ls-files` and `diff-index` already run without them.
- What these two points say about sockets and nested repositories is read from the prototype's code.
  [What was built](#what-was-built) says what a trial showed.
- The eight tests of the door and of git in a tent passed with B, without the limit, in place of today's way,
  among them those that plant programs, swap files meanwhile and stop commands.

**C.** The same holds, and three things more:

- A first program that was taken over would answer every later command too, until a minute without use has passed.
- Git can leave nothing in a file, but shared memory of the kernel would outlast it.
  That is read from how Linux works, and was not tried.
- Every lock must be proved again before each command, as below, and a check that is forgotten leaves a hole that lasts.

**D.** [Linux's own text](https://docs.kernel.org/userspace-api/landlock.html) says that Landlock cannot refuse
`stat`, `chmod`, `chown`, `setxattr` and `utime`.
The trial showed what follows:

- **The names of closed files are open.**
  Git must be able to list the project, and that right holds for every folder below.
  The names in a closed folder could be listed,
  and the size of a closed file and whether any file on the machine exists could be seen.
  The contents stayed closed.
- To close one file, every file beside it must be opened by itself.
  A file that was replaced meanwhile could then not be read, so an ordinary save in an editor would make a command fail.
- Nothing can be laid over `info/attributes`, nor over a nested repository or a socket.
- A stricter filter could close the network and the changes of rights, times, attributes and limits.
  It cannot close the names.

## When a room that stays is out of date

For C the guard compared the list of places with the one that the room was made from,
opened each mounted place outside, and looked from outside at each mount in the room.
**That took 1.0 to 1.2 ms for each command.**

| What happens outside | What the room showed | What the check did |
| --- | --- | --- |
| A closed file is replaced by a new one | **The new file, open** | Found it, and made a new room |
| `info/attributes` changes | The old copy | Found it, and made a new room |
| A new repository appears in the project | Nothing wrong, since the questions are asked without covers | Kept the room |

By the same reasoning, a new room is needed when your ignore file,
the list of worktrees or a mounted folder is replaced.
A new socket in the project is not found by this check.
The room relied on Landlock for that, which only a new kernel can do.
Elsewhere the search for sockets must run for each command too, about 4 ms.

## What is left to build in B

This is what the prototype lacked. All but the limit on rooms [is built](#what-was-built):
the git folder is mounted once, and the guard turns the filters off by their names instead.

- **Close again what the second path opens.**
  The prototype mounts the whole git folder a second time for the question about filters.
  A closed place in it, such as another worktree's folder, is closed only at the first path.
  Mount less there, or close it in both.
- **Test that a git in that room cannot use the program that starts it**:
  each attack of the table, beside a run where it succeeds.
- **End the room when the time is up**, or when nobody waits for the answer. The prototype kills it, as today.
- **Turn the limit on rooms into a fixed number**, or one that follows the processors.
  Four and eight were tried, on this machine only.
  The limit holds for one guard, and there is one guard [for each camp](../design/camp.md#the-camp-daemon).
  Agents spread over several camps are therefore not held to four rooms together.
  Every run had one camp.

A gain that needs no new way: planning takes 4 of the 14 ms that a room takes with one tent,
and nearly all of that is the search for sockets to cover.
Most of the guard's own processor time with 40 tents, 62 %, went there,
over half of it to a search by pattern in the kernel's list.
A hand-written reader of that list gives the same answer and is much faster.
Over a list of 1500 sockets it read the entries in 0.13 ms, against 2.5 ms for the search by pattern.
It made 23 allocations in place of 1521, and looks as often as today, so it loosens nothing.
That reader is the only part of the search for sockets to cover, `sockets.Covered`, that the change touches:
the read of the kernel's list and the look-up of each path are unchanged.
The whole search is therefore clearly faster, by what the reader saves over the same list.

## What was not measured

- 120 busy tents, and a quiet machine.
- B with the limit in a camp where other programs keep the processors busy all the time.
- Prototypes of B and C with submodules, closed worktrees or thousands of files, beyond what the door's tests hold.
- The built `tenter`: the camps ran the same code in a test program, which is larger.
- How much of the time would go if tenter made the mounts itself, without `bwrap` and its reading of the list.

## The code

The prototype holds ways A, B and C. It chooses by the file `bench-way` in the camp's folder:
`A`, `B` or `C`, with `4` or `8` after it for the most rooms made at a time. Without the file it takes B.
The file must hold no newline: with `B4` and a newline, `Making` finds no limit.
The prototype is only as complete as the timing needed.
The programs that timed the door and tried the attacks are [further down](#the-door-the-attacks-and-landlock).
The code below is for commit `15202ea`.

### The prototype

```diff
diff --git a/internal/door/door.go b/internal/door/door.go
index 801a27e..e763eb6 100644
--- a/internal/door/door.go
+++ b/internal/door/door.go
@@ -23,6 +23,7 @@ import (
 	"github.com/Knatte18/tenter/internal/gitsettings"
 	"github.com/Knatte18/tenter/internal/place"
 	"github.com/Knatte18/tenter/internal/program"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // socketName is the name of the guard's socket in the socket folder of each tent that holds git.
@@ -56,6 +57,8 @@ type Guard struct {
 	// running holds an element for each command that runs.
 	running chan struct{}
 	turns   turns
+	// questions holds the rooms for questions that stay.
+	questions questionRooms
 }
 
 // New returns a guard that waits for git as long as limits says.
@@ -74,6 +77,7 @@ func (*Guard) SocketNames(list place.List) []string {
 // Start implements program.Part. It clears up after the camp's last daemon when that was killed.
 func (guard *Guard) Start(given program.Given) error {
 	guard.given = given
+	trace.To(given.CampFolder)
 	if err := ClearKilled(given.CampFolder); err != nil {
 		given.Report("the git guard could not clear up after the last camp daemon: " + err.Error())
 	}
@@ -145,7 +149,10 @@ func (guard *Guard) serveOne(ended context.Context, tent program.Tent, connectio
 	}
 	asked, stopWatching := whileAsked(ended, connection)
 	defer stopWatching()
-	reply(connection, guard.answer(asked, tent, request))
+	trace.Mark("asked for %s", request.Command)
+	answer := guard.answer(asked, tent, request)
+	trace.Mark("answered")
+	reply(connection, answer)
 }
 
 // answer does what request asks for in the name of tent, and returns what the agent is told.
@@ -209,6 +216,19 @@ func (guard *Guard) do(ctx context.Context, tent program.Tent, request Request)
 	if err != nil {
 		return outcome{}, err
 	}
+	trace.Mark("judged and prepared")
+	trace.Profile()
+	if room.way = trace.Way(); room.way != "A" {
+		if room.ignored, err = room.readYourIgnoreFile(reader); err != nil {
+			return outcome{}, err
+		}
+		finish, err := guard.openQuestions(room)
+		if err != nil {
+			return outcome{}, err
+		}
+		defer finish()
+		room.ignored = nil
+	}
 	if err := room.takeSettings(ctx, reader); err != nil {
 		return outcome{}, err
 	}
diff --git a/internal/door/question.go b/internal/door/question.go
new file mode 100644
index 0000000..0312e7a
--- /dev/null
+++ b/internal/door/question.go
@@ -0,0 +1,170 @@
+// question.go asks git the questions in one room, which is made for the command or stays between commands.
+// It is a throwaway prototype.
+
+package door
+
+import (
+	"context"
+	"io"
+	"os"
+	"reflect"
+	"slices"
+	"strings"
+	"sync"
+	"time"
+
+	"github.com/Knatte18/tenter/internal/compile"
+	"github.com/Knatte18/tenter/internal/filter"
+	"github.com/Knatte18/tenter/internal/inside"
+	"github.com/Knatte18/tenter/internal/place"
+	"github.com/Knatte18/tenter/internal/tent"
+	"github.com/Knatte18/tenter/internal/trace"
+)
+
+// commonAgain is where the shared git folder lies a second time, with its real info/attributes.
+const commonAgain = "/run/tenter/common"
+
+// longestIdle is how long a room stays without use.
+const longestIdle = time.Minute
+
+// questionRoom is a room for questions.
+type questionRoom struct {
+	staying *tent.Staying
+	places  []place.Place
+	idle    *time.Timer
+}
+
+// questionRooms holds those that stay, by the git folder.
+type questionRooms struct {
+	lock sync.Mutex
+	all  map[string]*questionRoom
+}
+
+// take takes the room out, and returns nil when there is none.
+func (rooms *questionRooms) take(key string) *questionRoom {
+	rooms.lock.Lock()
+	defer rooms.lock.Unlock()
+	kept := rooms.all[key]
+	delete(rooms.all, key)
+	if kept != nil {
+		kept.idle.Stop()
+	}
+	return kept
+}
+
+// put keeps a room for a later command.
+func (rooms *questionRooms) put(key string, kept *questionRoom) {
+	rooms.lock.Lock()
+	defer rooms.lock.Unlock()
+	if rooms.all == nil {
+		rooms.all = map[string]*questionRoom{}
+	}
+	rooms.all[key] = kept
+	kept.idle = time.AfterFunc(longestIdle, func() {
+		if old := rooms.take(key); old != nil {
+			old.staying.End()
+		}
+	})
+}
+
+// openQuestions gives the room for one command a room for its questions. The function it returns must be called at the end.
+func (guard *Guard) openQuestions(room *room) (finish func(), err error) {
+	key := room.checkout.GitFolder
+	places := room.placesFor(run{isUncovered: true})
+	var kept *questionRoom
+	if room.way == "C" {
+		if kept = guard.questions.take(key); kept != nil {
+			isSame := reflect.DeepEqual(kept.places, places) && kept.staying.IsAsOutside()
+			trace.Mark("question room checked: %v", isSame)
+			if !isSame {
+				kept.staying.End()
+				kept = nil
+			}
+		}
+	}
+	if kept == nil {
+		staying, err := tent.Stay(tent.Input{
+			Bwrap:       room.bwrap,
+			Filter:      filter.Bytes(),
+			List:        place.List{Places: places, StartFolder: room.folder, Home: room.asking.Home},
+			SystemLinks: compile.SystemLinks,
+			User:        tent.User{Name: "tenter", Number: os.Getuid(), Group: os.Getgid(), Home: room.asking.Home},
+			Opened:      func() {},
+			IsSealed:    true,
+			Again:       [][2]string{{room.checkout.CommonFolder, commonAgain}},
+		})
+		if err != nil {
+			return nil, err
+		}
+		trace.Mark("question room made")
+		kept = &questionRoom{staying: staying, places: slices.Clone(places)}
+	}
+	room.questions = kept
+	return func() {
+		if room.way == "C" && room.questions != nil {
+			guard.questions.put(key, kept)
+			return
+		}
+		kept.staying.End()
+		trace.Mark("question room ended")
+	}, nil
+}
+
+// question runs a git that changes nothing in the room for questions.
+func (room *room) question(ctx context.Context, one run) (outcome, error) {
+	stop := context.AfterFunc(ctx, func() {
+		// Whoever asks next finds the socket closed.
+		_ = room.questions.staying.Kill()
+	})
+	defer stop()
+	folder := one.folder
+	if folder == "" {
+		folder = room.folder
+	}
+	var environment []string
+	for _, variable := range append(room.environment(one), one.variables...) {
+		value := variable.Value
+		if one.hasFilters && variable.Name == "GIT_COMMON_DIR" {
+			value = commonAgain
+		}
+		environment = append(environment, variable.Name+"="+value)
+	}
+	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
+	var theirs [3]*os.File
+	var ours [3]*os.File
+	var err error
+	for i := range theirs {
+		if theirs[i], ours[i], err = os.Pipe(); err != nil {
+			return outcome{}, err
+		}
+		if i > 0 {
+			theirs[i], ours[i] = ours[i], theirs[i]
+		}
+		defer ours[i].Close()
+	}
+	var carrying sync.WaitGroup
+	carrying.Go(func() { _, _ = ours[0].Write(one.input); ours[0].Close() })
+	carrying.Go(func() { _, _ = io.Copy(output, ours[1]) })
+	carrying.Go(func() { _, _ = io.Copy(errorsOutput, ours[2]) })
+	path := room.git
+	if other := trace.Instead(); other != "" {
+		path = other
+	}
+	type answer struct {
+		code int
+		err  error
+	}
+	answered := make(chan answer, 1)
+	go func() {
+		code, err := room.questions.staying.Ask(inside.Start{Path: path, Arguments: append([]string{gitName}, one.arguments...),
+			Environment: environment, Folder: folder}, theirs)
+		answered <- answer{code, err}
+	}()
+	did := <-answered
+	for _, file := range theirs {
+		file.Close()
+	}
+	carrying.Wait()
+	trace.Mark("question answered: %s", strings.Join(one.arguments[:min(2, len(one.arguments))], " "))
+	return outcome{output: output.kept, errors: errorsOutput.kept, code: did.code, isCut: output.isCut || errorsOutput.isCut}, did.err
+}
diff --git a/internal/door/room.go b/internal/door/room.go
index e4f04e6..bde2602 100644
--- a/internal/door/room.go
+++ b/internal/door/room.go
@@ -23,6 +23,7 @@ import (
 	"github.com/Knatte18/tenter/internal/repo"
 	"github.com/Knatte18/tenter/internal/safepath"
 	"github.com/Knatte18/tenter/internal/tent"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // Where the files that the guard makes for git lie in a room.
@@ -67,6 +68,13 @@ type room struct {
 	hooks map[string]*namedHook
 	// notes is where a command that may write is noted.
 	notes notes
+	// way is A, B or C.
+	way string
+	// questions is the room for questions, but for way A.
+	questions *questionRoom
+	// yourIgnored is the content of the user's ignore file, and isIgnoredRead says that it is read.
+	yourIgnored   []byte
+	isIgnoredRead bool
 }
 
 // run is one git to run.
@@ -250,6 +258,9 @@ type ending struct {
 
 // run runs git in a room of its own, and ends it when ctx is done.
 func (room *room) run(ctx context.Context, one run) (outcome, error) {
+	if !one.changes && room.questions != nil {
+		return room.question(ctx, one)
+	}
 	if !one.changes {
 		return room.start(one, ending{killed: ctx.Done()})
 	}
@@ -305,6 +316,8 @@ func (room *room) start(one run, ending ending) (outcome, error) {
 		folder = room.folder
 	}
 	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
+	trace.Mark("room for %s begins", one.arguments[0])
+	defer func() { trace.Mark("room gone") }()
 	code, err := tent.Run(tent.Input{
 		Bwrap:  room.bwrap,
 		Filter: filter.BytesWithoutProcesses(),
diff --git a/internal/door/settings.go b/internal/door/settings.go
index 45dfafd..45ce711 100644
--- a/internal/door/settings.go
+++ b/internal/door/settings.go
@@ -76,12 +76,23 @@ func (room *room) takeSettings(ctx context.Context, reader gitsettings.Reader) e
 	if _, isSet := room.own[ignoreSetting]; isSet {
 		return nil
 	}
+	var err2 error
+	room.ignored, err2 = room.readYourIgnoreFile(reader)
+	return err2
+}
+
+// readYourIgnoreFile returns the content of the user's ignore file, which it reads once.
+func (room *room) readYourIgnoreFile(reader gitsettings.Reader) ([]byte, error) {
+	if room.isIgnoredRead {
+		return room.yourIgnored, nil
+	}
 	path, err := reader.IgnoreFile(room.folder)
 	if err != nil {
-		return err
+		return nil, err
 	}
-	room.ignored, err = room.readIgnoreFile(path)
-	return err
+	room.yourIgnored, err = room.readIgnoreFile(path)
+	room.isIgnoredRead = err == nil
+	return room.yourIgnored, err
 }
 
 // readIgnoreFile returns the content of the user's ignore file at path, and nil when none counts.
diff --git a/internal/inside/inside.go b/internal/inside/inside.go
index 845f0f8..a003bee 100644
--- a/internal/inside/inside.go
+++ b/internal/inside/inside.go
@@ -56,6 +56,8 @@ func RunWhenAsked(arguments []string) {
 		os.Exit(run(arguments[0]))
 	case len(arguments) > beforeProgram && arguments[1] == foregroundArgument:
 		os.Exit(becomeProgram(arguments[2], arguments[beforeProgram:]))
+	case len(arguments) > beforeProgram && arguments[1] == filterArgument:
+		os.Exit(becomeUnderFilter(arguments[2], arguments[beforeProgram:]))
 	}
 }
 
@@ -83,6 +85,9 @@ func run(ownFile string) int {
 		_ = notStarted(err).send(socket)
 		return exitFailed
 	}
+	if start.Serves {
+		return serve(ownFile, socket)
+	}
 	if start.Becomes {
 		_ = notStarted(becomeStarted(start)).send(socket)
 		return exitFailed
diff --git a/internal/inside/messages.go b/internal/inside/messages.go
index 05339a8..d5fd64c 100644
--- a/internal/inside/messages.go
+++ b/internal/inside/messages.go
@@ -77,6 +77,8 @@ type Start struct {
 	// Becomes makes the first program become the program at Path, which must be set, and not start it beside itself.
 	// Relays is then ignored, and the only message that can follow is NotStarted.
 	Becomes bool
+	// Serves makes the first program stay, and start what it is asked for later.
+	Serves bool
 }
 
 // Send writes the start message to the first program.
diff --git a/internal/inside/serve.go b/internal/inside/serve.go
new file mode 100644
index 0000000..4c3c2fd
--- /dev/null
+++ b/internal/inside/serve.go
@@ -0,0 +1,101 @@
+// serve.go lets the first program stay and start one program after the other, each under the filter that lets it start none.
+// It is a throwaway prototype.
+
+package inside
+
+import (
+	"bytes"
+	"encoding/binary"
+	"encoding/gob"
+	"io"
+	"os"
+	"runtime"
+	"syscall"
+	"unsafe"
+
+	"golang.org/x/sys/unix"
+
+	"github.com/Knatte18/tenter/internal/filter"
+)
+
+// filterArgument is the first argument that makes tenter's own file take on the filter and then become a program.
+const filterArgument = "under-the-filter"
+
+// Ask has the first program start what start describes, with the files given as its input, output and errors.
+// It returns the exit code of the program when that has ended.
+func Ask(socket *os.File, start Start, streams [3]*os.File) (int, error) {
+	var order bytes.Buffer
+	if err := gob.NewEncoder(&order).Encode(start); err != nil {
+		return 0, err
+	}
+	size := binary.LittleEndian.AppendUint32(nil, uint32(order.Len()))
+	rights := unix.UnixRights(int(streams[0].Fd()), int(streams[1].Fd()), int(streams[2].Fd()))
+	if err := unix.Sendmsg(int(socket.Fd()), size, rights, nil, 0); err != nil {
+		return 0, err
+	}
+	if _, err := socket.Write(order.Bytes()); err != nil {
+		return 0, err
+	}
+	message, err := ReadMessage(socket)
+	return int(message.Number), err
+}
+
+// serve starts each program that is asked for, and returns when the other side is gone.
+func serve(ownFile string, socket *os.File) int {
+	if err := (Message{Kind: Started}).send(socket); err != nil {
+		return exitFailed
+	}
+	for {
+		size, rights := make([]byte, 4), make([]byte, unix.CmsgSpace(3*4))
+		got, gotRights, _, _, err := unix.Recvmsg(int(socket.Fd()), size, rights, unix.MSG_CMSG_CLOEXEC)
+		if err != nil || got != len(size) {
+			return 0
+		}
+		controls, err := unix.ParseSocketControlMessage(rights[:gotRights])
+		if err != nil || len(controls) != 1 {
+			return exitFailed
+		}
+		streams, err := unix.ParseUnixRights(&controls[0])
+		if err != nil || len(streams) != 3 {
+			return exitFailed
+		}
+		order := make([]byte, binary.LittleEndian.Uint32(size))
+		if _, err := io.ReadFull(socket, order); err != nil {
+			return exitFailed
+		}
+		var start Start
+		if err := gob.NewDecoder(bytes.NewReader(order)).Decode(&start); err != nil {
+			return exitFailed
+		}
+		process, err := syscall.ForkExec(ownFile, append([]string{ownFile, filterArgument, start.Path}, start.Arguments...), &syscall.ProcAttr{
+			Dir: start.Folder, Env: start.Environment,
+			Files: []uintptr{uintptr(streams[0]), uintptr(streams[1]), uintptr(streams[2])},
+		})
+		for _, stream := range streams {
+			unix.Close(stream)
+		}
+		code := exitFailed
+		if err == nil {
+			code = waitFor(process, io.Discard)
+		}
+		if err := (Message{Kind: Ended, Number: uint32(code)}).send(socket); err != nil {
+			return exitFailed
+		}
+	}
+}
+
+// becomeUnderFilter makes this process the program at path, which can start no other, and returns only when that fails.
+func becomeUnderFilter(path string, arguments []string) int {
+	runtime.LockOSThread()
+	steps := filter.BytesWithoutProcesses()
+	program := unix.SockFprog{Len: uint16(len(steps) / 8), Filter: (*unix.SockFilter)(unsafe.Pointer(&steps[0]))}
+	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
+		return exitFailed
+	}
+	const setFilter, allThreads = 1, 1
+	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, setFilter, allThreads, uintptr(unsafe.Pointer(&program))); errno != 0 {
+		return exitFailed
+	}
+	_ = syscall.Exec(path, arguments, os.Environ())
+	return exitFailed
+}
diff --git a/internal/tent/check.go b/internal/tent/check.go
index 93582d7..e3d2de2 100644
--- a/internal/tent/check.go
+++ b/internal/tent/check.go
@@ -128,6 +128,7 @@ type checks struct {
 	visible []visibleCheck
 	hidden  []hiddenCheck
 	covers  []cover
+	sources []*source
 }
 
 // visibleCheck is about what a program in the tent finds at path.
@@ -144,6 +145,9 @@ type hiddenCheck struct {
 
 // addMount adds the check of a source that is mounted at path.
 func (all *checks) addMount(from *source, path string, isReadOnly bool) {
+	if from.path != runningFile {
+		all.sources = append(all.sources, from)
+	}
 	all.visible = append(all.visible, visibleCheck{path, func(seen facts) bool {
 		return seen.isMount && seen.isSameFile(from.known) && seen.isReadOnly == (isReadOnly || from.known.isReadOnly)
 	}})
diff --git a/internal/tent/serve.go b/internal/tent/serve.go
new file mode 100644
index 0000000..3433ef5
--- /dev/null
+++ b/internal/tent/serve.go
@@ -0,0 +1,103 @@
+// serve.go makes a tent that stays, and in which one program after the other is started.
+// It is a throwaway prototype.
+
+package tent
+
+import (
+	"errors"
+	"fmt"
+	"os"
+	"runtime"
+
+	"github.com/Knatte18/tenter/internal/inside"
+	"github.com/Knatte18/tenter/internal/trace"
+)
+
+// Staying is a tent that stays until it is ended.
+type Staying struct {
+	made *tent
+	// First is the number of the tent's first process outside.
+	First int
+	end   chan struct{}
+	gone  chan struct{}
+}
+
+// Stay makes a tent in which nothing runs yet.
+func Stay(input Input) (*Staying, error) {
+	staying := &Staying{end: make(chan struct{}), gone: make(chan struct{})}
+	ready := make(chan error)
+	go func() {
+		defer close(staying.gone)
+		// The kernel ends bwrap with the thread that started it.
+		runtime.LockOSThread()
+		defer runtime.UnlockOSThread()
+		for {
+			err := staying.make(input)
+			if errors.Is(err, errSocketGone) {
+				continue
+			}
+			ready <- err
+			if err != nil {
+				return
+			}
+			break
+		}
+		<-staying.end
+		staying.made.end()
+	}()
+	return staying, <-ready
+}
+
+// make makes one try at the tent.
+func (staying *Staying) make(input Input) error {
+	defer trace.Making()()
+	made, err := begin(input)
+	if err != nil {
+		return err
+	}
+	if staying.First, err = made.waitUntilReady(); err != nil {
+		made.end()
+		return err
+	}
+	if err := (inside.Start{Serves: true}).Send(made.socket); err != nil {
+		made.end()
+		return err
+	}
+	if message, err := inside.ReadMessage(made.socket); err != nil || message.Kind != inside.Started {
+		made.end()
+		return fmt.Errorf("the first program does not serve: %d %w", message.Kind, err)
+	}
+	staying.made = made
+	return nil
+}
+
+// Ask runs a program in the tent with the files given, and returns its exit code.
+func (staying *Staying) Ask(start inside.Start, streams [3]*os.File) (int, error) {
+	start.OpenFiles = staying.made.openFiles
+	return inside.Ask(staying.made.socket, start, streams)
+}
+
+// Kill kills the tent, which must still be ended.
+func (staying *Staying) Kill() error { return staying.made.bwrap.Process.Kill() }
+
+// End ends the tent with all in it, and returns when bwrap is gone.
+func (staying *Staying) End() {
+	close(staying.end)
+	<-staying.gone
+}
+
+// IsAsOutside reports whether each mount still shows the file that lies at its path outside now.
+func (staying *Staying) IsAsOutside() bool {
+	for _, one := range staying.made.checks.sources {
+		now, err := openPlace(one.path)
+		if err != nil {
+			return false
+		}
+		known, err := readFacts(now)
+		now.Close()
+		if err != nil || !known.isSameFile(one.known) {
+			return false
+		}
+	}
+	return staying.made.checks.run(staying.First) == nil
+}
diff --git a/internal/tent/start.go b/internal/tent/start.go
index fe28563..f9f8e72 100644
--- a/internal/tent/start.go
+++ b/internal/tent/start.go
@@ -13,6 +13,7 @@ import (
 
 	"github.com/Knatte18/tenter/internal/inside"
 	"github.com/Knatte18/tenter/internal/place"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // waitUntilReady waits until the tent is made, and returns the number that its first process has outside.
@@ -32,6 +33,8 @@ func (made *tent) waitUntilReady() (int, error) {
 	if err := json.NewDecoder(made.info).Decode(&info); err != nil {
 		return 0, &MisplacedError{Err: fmt.Errorf("bwrap did not say which process is the first: %w", err)}
 	}
+	trace.Mark("room ready, first process %d", info.ChildPid)
+	defer func() { trace.Mark("mounts checked") }()
 	return info.ChildPid, made.checks.run(info.ChildPid)
 }
 
diff --git a/internal/tent/system.go b/internal/tent/system.go
index 9994c03..84a89fd 100644
--- a/internal/tent/system.go
+++ b/internal/tent/system.go
@@ -77,6 +77,14 @@ func planArguments(input Input) ([]argument, *checks, error) {
 		return nil, nil, err
 	}
 	planned = append(planned, places...)
+	for _, again := range input.Again {
+		from := lookedUp(again[0])
+		planned = append(planned, mount("--ro-bind-fd", from, again[1])...)
+		checked.addMount(from, again[1], true)
+	}
+	if input.IsSealed {
+		planned = append(planned, texts("--remount-ro", "/tmp", "--remount-ro", input.User.Home, "--remount-ro", "/dev")...)
+	}
 	planned = append(planned, texts("--remount-ro", "/")...)
 	if count := len(planned) + argumentsBeside; count >= mostArguments {
 		checked.release()
diff --git a/internal/tent/tent.go b/internal/tent/tent.go
index aae7dc3..38dd4f8 100644
--- a/internal/tent/tent.go
+++ b/internal/tent/tent.go
@@ -13,10 +13,12 @@ import (
 	"runtime"
 	"strings"
 	"syscall"
+	"time"
 
 	"github.com/Knatte18/tenter/internal/inside"
 	"github.com/Knatte18/tenter/internal/place"
 	"github.com/Knatte18/tenter/internal/terminal"
+	"github.com/Knatte18/tenter/internal/trace"
 )
 
 // Program is what a tent is made for.
@@ -62,6 +64,10 @@ type Input struct {
 	// GitConfig is the content of /etc/gitconfig. When it is empty, the tent has no such file.
 	GitConfig string
 	Program   Program
+	// Again holds folders to mount a second time, each with the path that it gets.
+	Again [][2]string
+	// IsSealed leaves nothing that can be written in.
+	IsSealed bool
 	// SocketFolder is the looked-up path of the folder with the sockets that lead out of the tent.
 	// When it is empty, the tent has no way out.
 	SocketFolder string
@@ -164,10 +170,19 @@ func Run(input Input) (code int, err error) {
 // makeAndRun makes one try at the tent, runs the program in it, and returns the program's exit code.
 // The calling goroutine must be locked to its thread.
 func makeAndRun(input Input) (code int, err error) {
+	leave := trace.Making()
+	defer leave()
 	made, err := begin(input)
 	if err != nil {
 		return 0, err
 	}
+	defer func() {
+		text := "phases"
+		for i, at := range append(made.times, time.Now())[1:] {
+			text += fmt.Sprintf(" %.2f", float64(at.Sub(made.times[i]).Microseconds())/1000)
+		}
+		trace.Mark("%s", text)
+	}()
 	defer made.end()
 	defer made.killWhen(input.Ended)()
 	stopEarlyEnd := made.endOnSignal(input)
@@ -181,6 +196,8 @@ func makeAndRun(input Input) (code int, err error) {
 	if err != nil {
 		return 0, err
 	}
+	leave()
+	made.times = append(made.times, time.Now())
 	// The first process cannot have ended while the program in it waits for the start message,
 	// so its number is still its own.
 	waitForTent, err := watchProcess(firstProcess)
@@ -203,6 +220,8 @@ func makeAndRun(input Input) (code int, err error) {
 	if err := made.startProgram(input); err != nil {
 		return 0, err
 	}
+	trace.Mark("git started")
+	made.times = append(made.times, time.Now())
 	defer asker.askWhen(input.Asked)()
 	return made.finish(input, waitForTent), nil
 }
@@ -241,6 +260,8 @@ type tent struct {
 	checks *checks
 	// openFiles is the soft limit on open files that tenter itself was started with.
 	openFiles uint64
+	// times are: begun, planned, opened, bwrap started, told what to do, ready, git started.
+	times []time.Time
 }
 
 // begin starts bwrap and gives it what it needs to make the tent.
@@ -248,15 +269,18 @@ func begin(input Input) (made *tent, err error) {
 	if len(input.Filter) == 0 {
 		return nil, errors.New("tenter makes no tent without a system call filter")
 	}
+	times := []time.Time{time.Now()}
 	planned, checked, err := planArguments(input)
 	if err != nil {
 		return nil, err
 	}
+	times = append(times, time.Now())
 	defer func() {
 		if err != nil {
 			checked.release()
 		}
 	}()
+	trace.Mark("mounts planned, %d arguments", len(planned))
 	if err := checkOpenFiles(planned); err != nil {
 		return nil, err
 	}
@@ -285,10 +309,12 @@ func begin(input Input) (made *tent, err error) {
 	made.bwrap.Stderr = ends.streams.TheirErrors
 	made.bwrap.ExtraFiles = given.list
 	made.bwrap.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGKILL}
+	times = append(times, time.Now())
 	if err := made.bwrap.Start(); err != nil {
 		ends.closeOurs()
 		return nil, err
 	}
+	times = append(times, time.Now())
 	ends.closeTheirs()
 	defer ends.arguments.Close()
 	made.openFiles, err = raiseOpenFiles(made.bwrap.Process.Pid, len(given.list))
@@ -304,6 +330,8 @@ func begin(input Input) (made *tent, err error) {
 		defer made.end()
 		return nil, made.refusal()
 	}
+	trace.Mark("bwrap started")
+	made.times = append(times, time.Now())
 	return made, nil
 }
 
diff --git a/internal/trace/trace.go b/internal/trace/trace.go
new file mode 100644
index 0000000..64837db
--- /dev/null
+++ b/internal/trace/trace.go
@@ -0,0 +1,93 @@
+// Package trace says which way of the bench the git guard uses, and writes down when it comes to each part of a command.
+// It is thrown away after the measuring.
+package trace
+
+import (
+	"fmt"
+	"os"
+	"path/filepath"
+	"runtime/pprof"
+	"strings"
+	"sync"
+	"sync/atomic"
+	"time"
+)
+
+// folder is the camp's folder.
+var folder atomic.Pointer[string]
+
+// To has the marks written in the camp's folder, and leaves the number of this process there.
+func To(campFolder string) {
+	folder.Store(&campFolder)
+	_ = os.WriteFile(filepath.Join(campFolder, "bench-daemon"), []byte(fmt.Sprint(os.Getpid())), 0o600)
+}
+
+// Instead returns the program to run in the place of a git that answers a question, and nothing for git itself.
+func Instead() string {
+	content, _ := os.ReadFile(filepath.Join(*folder.Load(), "bench-instead-of-git"))
+	return string(content)
+}
+
+// making holds an element for each room that is being made, when the way says how many may be.
+var making = map[string]chan struct{}{"4": make(chan struct{}, 4), "8": make(chan struct{}, 8)}
+
+// Making waits until a room may be made, and returns what must be called when it is.
+func Making() (made func()) {
+	in := folder.Load()
+	if in == nil {
+		return func() {}
+	}
+	content, _ := os.ReadFile(filepath.Join(*in, "bench-way"))
+	slots := making[strings.TrimLeft(string(content), "ABC")]
+	if slots == nil {
+		return func() {}
+	}
+	slots <- struct{}{}
+	return sync.OnceFunc(func() { <-slots })
+}
+
+var profiling sync.Once
+
+// Profile writes what the processors do in this process for eight seconds, when the bench has asked for it.
+func Profile() {
+	in := *folder.Load()
+	if _, err := os.Stat(filepath.Join(in, "bench-profile")); err != nil {
+		return
+	}
+	profiling.Do(func() {
+		file, err := os.Create(filepath.Join(in, "bench-profile"))
+		if err != nil || pprof.StartCPUProfile(file) != nil {
+			return
+		}
+		time.AfterFunc(8*time.Second, func() { pprof.StopCPUProfile(); file.Close() })
+	})
+}
+
+// Way returns the way that the bench has chosen: A, B or C.
+func Way() string {
+	in := folder.Load()
+	if in == nil {
+		return "A"
+	}
+	content, err := os.ReadFile(filepath.Join(*in, "bench-way"))
+	if err != nil {
+		return "B"
+	}
+	// What follows is how many rooms may be made at once.
+	return string(content[:1])
+}
+
+// Mark writes down that the process has come to what form says, when the bench has made the file for it.
+func Mark(form string, values ...any) {
+	in := folder.Load()
+	if in == nil {
+		return
+	}
+	now := time.Now().UnixNano()
+	opened, err := os.OpenFile(filepath.Join(*in, "bench-marks"), os.O_WRONLY|os.O_APPEND, 0)
+	if err != nil {
+		return
+	}
+	defer opened.Close()
+	fmt.Fprintf(opened, "%d %s\n", now, strings.ReplaceAll(fmt.Sprintf(form, values...), "\n", " "))
+}
```

### Bare rooms

Put this in `bench/bare_test.go`.
It makes one package with the files [further down](#the-door-the-attacks-and-landlock),
where `figures_test.go` has the `TestMain` that it needs.
The earlier report's `bench_test.go` declares `noopWord` too, so the two do not compile together.

```go
// bare_test.go makes bare rooms with bwrap alone, and shows what they cost and what Linux waits for meanwhile.

package bench_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// bareWord is the first argument that makes this program make the rooms of one cell.
const bareWord = "bench-bare"

// noopWord is the first argument that makes this program end at once.
const noopWord = "bench-noop"

// cell is one kind of bare room, and how many are made at once.
type cell struct {
	Name    string
	AtOnce  int
	Each    int
	Folder  string
	Options []string
	// Files are mounted one by one.
	Files []string
	// ByNumber mounts each file by the number of an open file, as tenter does.
	ByNumber bool
	// Program is started in the room, and is the one that ends at once when it is empty.
	Program []string
	// Sampled has the wait of each process of the rooms looked at while they are made.
	Sampled bool
}

// cost is what the rooms of one cell took, in milliseconds.
type cost struct {
	Wall                 []float64
	Kernel, Outside, All float64
	Waits                map[string]int
}

// makeRooms makes the rooms of a cell and returns what they took.
func (one cell) makeRooms() (cost, error) {
	var gathered cost
	var lock sync.Mutex
	var working, sampling sync.WaitGroup
	var firstErr error
	live := map[int]bool{}
	stop := make(chan struct{})
	if one.Sampled {
		gathered.Waits = map[string]int{}
		sampling.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(3 * time.Millisecond):
				}
				lock.Lock()
				var processes []int
				for process := range live {
					processes = append(processes, process)
				}
				lock.Unlock()
				for _, process := range processes {
					sample(process, gathered.Waits)
				}
			}
		})
	}
	began := time.Now()
	for range one.AtOnce {
		working.Go(func() {
			for range one.Each {
				wall, usage, err := one.makeOne(func(process int, isLive bool) {
					lock.Lock()
					defer lock.Unlock()
					if isLive {
						live[process] = true
					} else {
						delete(live, process)
					}
				})
				lock.Lock()
				if err != nil {
					firstErr = err
				}
				gathered.Wall = append(gathered.Wall, wall)
				gathered.Kernel += float64(syscall.TimevalToNsec(usage.Stime)) / 1e6
				gathered.Outside += float64(syscall.TimevalToNsec(usage.Utime)) / 1e6
				lock.Unlock()
			}
		})
	}
	working.Wait()
	gathered.All = float64(time.Since(began).Nanoseconds()) / 1e6
	close(stop)
	sampling.Wait()
	return gathered, firstErr
}

// makeOne makes one room with a program that ends at once.
func (one cell) makeOne(tell func(process int, isLive bool)) (float64, *syscall.Rusage, error) {
	program, err := os.Open(filepath.Join(one.Folder, "end"))
	if err != nil {
		return 0, &syscall.Rusage{}, err
	}
	defer program.Close()
	arguments := append(slices.Clone(one.Options), "--perms", "0755", "--file", "3", "/end")
	given := []*os.File{program}
	for i, file := range one.Files {
		at := fmt.Sprintf("/m/%d", i)
		if strings.HasPrefix(file, "/usr/") {
			at = file
		}
		if !one.ByNumber {
			arguments = append(arguments, "--ro-bind", file, at)
			continue
		}
		number, err := syscall.Open(file, 0x200000|syscall.O_CLOEXEC, 0)
		if err != nil {
			return 0, &syscall.Rusage{}, err
		}
		opened := os.NewFile(uintptr(number), file)
		defer opened.Close()
		given = append(given, opened)
		arguments = append(arguments, "--ro-bind-fd", strconv.Itoa(2+len(given)), at)
	}
	started := one.Program
	if len(started) == 0 {
		started = []string{"/end"}
	}
	command := exec.Command("/usr/bin/bwrap", append(append(arguments, "--remount-ro", "/", "--chdir", "/"), started...)...)
	command.Env = []string{}
	command.ExtraFiles = given
	var said strings.Builder
	command.Stderr = &said
	began := time.Now()
	if err := command.Start(); err != nil {
		return 0, &syscall.Rusage{}, err
	}
	tell(command.Process.Pid, true)
	err = command.Wait()
	took := float64(time.Since(began).Nanoseconds()) / 1e6
	tell(command.Process.Pid, false)
	if err != nil {
		err = fmt.Errorf("%w: %s", err, said.String())
	}
	return took, command.ProcessState.SysUsage().(*syscall.Rusage), err
}

// sample counts the state and the wait of a process and of those below it.
func sample(process int, waits map[string]int) {
	folder := fmt.Sprintf("/proc/%d", process)
	status, err := os.ReadFile(folder + "/stat")
	if err != nil {
		return
	}
	_, rest, _ := strings.Cut(string(status), ") ")
	wait, _ := os.ReadFile(folder + "/wchan")
	waits[strings.SplitN(rest, " ", 2)[0]+" "+string(wait)]++
	children, _ := os.ReadFile(fmt.Sprintf("%s/task/%d/children", folder, process))
	for child := range strings.FieldsSeq(string(children)) {
		if number, err := strconv.Atoi(child); err == nil {
			sample(number, waits)
		}
	}
}

// runBare does the cell that standard input holds, and writes what it cost.
func runBare() {
	var one cell
	if err := json.NewDecoder(os.Stdin).Decode(&one); err != nil {
		panic(err)
	}
	gathered, err := one.makeRooms()
	if err != nil {
		panic(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(gathered); err != nil {
		panic(err)
	}
}

// allSpaces are the namespaces of a git room beside those that every room has, which are the user's and the mounts'.
var allSpaces = []string{"pid", "net", "ipc", "uts", "cgroup"}

// spaces returns the options that give a room all namespaces but those left out.
func spaces(without ...string) []string {
	options := []string{"--unshare-user", "--die-with-parent"}
	for _, space := range allSpaces {
		if !slices.Contains(without, space) {
			options = append(options, "--unshare-"+space)
		}
	}
	return options
}

// bareFolder makes a folder with the program that ends at once and files to mount.
func bareFolder(t *testing.T) (folder string, files []string) {
	t.Helper()
	folder = t.TempDir()
	source := filepath.Join(folder, "end.c")
	text := "void _start(void){__asm__ volatile(\"syscall\"::\"a\"(231),\"D\"(0));__builtin_unreachable();}\n"
	if err := os.WriteFile(source, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("gcc", "-static", "-nostdlib", "-o", filepath.Join(folder, "end"), source).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	for i := range 100 {
		file := filepath.Join(folder, fmt.Sprint("f", i))
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	return folder, files
}

// bareCells times the cells, twice, by turns.
func bareCells(t *testing.T, all *figures, cells []cell, isShut bool) {
	all.machine("before")
	for series := range 2 {
		all.say("\nseries %d\n| Room | At once | Median ms | Rooms/s | Kernel ms | Outside ms | Machine: kernel ms per room | outside | busy of 12 |", series+1)
		for _, one := range cells {
			for _, inFew := range []bool{false, true}[:map[bool]int{false: 1, true: 2}[isShut]] {
				before := processors()
				gathered := timeCell(t, one, inFew)
				after := processors()
				rooms := float64(len(gathered.Wall))
				name := one.Name
				if inFew {
					name += ", started where few mounts are"
				}
				busy := (after[0] - before[0] + after[1] - before[1]) * 1000 / gathered.All
				all.say("| %s | %d | %.1f | %.0f | %.1f | %.1f | %.1f | %.1f | %.1f |", name, one.AtOnce, median(gathered.Wall),
					rooms/gathered.All*1000, gathered.Kernel/rooms, gathered.Outside/rooms,
					(after[1]-before[1])*1000/rooms, (after[0]-before[0])*1000/rooms, busy)
				if one.Sampled {
					var waits []string
					total := 0
					for _, count := range gathered.Waits {
						total += count
					}
					for name, count := range gathered.Waits {
						waits = append(waits, fmt.Sprintf("%5.1f%% %s", 100*float64(count)/float64(total), name))
					}
					slices.Sort(waits)
					slices.Reverse(waits)
					all.say("waits of %d looks: %s", total, strings.Join(waits[:min(9, len(waits))], "; "))
				}
			}
		}
	}
	all.machine("after")
}

// timeCell has a process of its own make the rooms, which sees few mounts when inFew is set.
func timeCell(t *testing.T, one cell, inFew bool) cost {
	t.Helper()
	command := exec.Command(os.Args[0], bareWord)
	if inFew {
		script, err := filepath.EvalSymlinks("../.scratch/few.sh")
		if err != nil {
			t.Fatal(err)
		}
		command = exec.Command("/usr/bin/unshare", "-Urm", "/usr/bin/sh", script, t.TempDir(), one.Folder, os.Args[0], bareWord)
	}
	order, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	command.Stdin = strings.NewReader(string(order))
	var said strings.Builder
	command.Stderr = &said
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%s: %v: %s", one.Name, err, said.String())
	}
	var gathered cost
	if err := json.Unmarshal(output, &gathered); err != nil {
		t.Fatal(err)
	}
	return gathered
}

// eachOf says how many rooms each worker makes one after the other.
var eachOf = map[int]int{1: 40, 4: 20, 12: 12, 40: 6}

func TestBareMounts(t *testing.T) {
	folder, files := bareFolder(t)
	var cells []cell
	for _, atOnce := range []int{1, 4, 12, 40} {
		for _, mounts := range []int{0, 8, 22, 100} {
			cells = append(cells, cell{Name: fmt.Sprintf("%d mounts, all namespaces", mounts), AtOnce: atOnce, Each: eachOf[atOnce],
				Folder: folder, Options: spaces(), Files: files[:mounts]})
		}
		own := append(spaces(), "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/home")
		cells = append(cells, cell{Name: "22 mounts, and proc, dev, tmp and home", AtOnce: atOnce, Each: eachOf[atOnce],
			Folder: folder, Options: own, Files: files[:22]})
	}
	bareCells(t, newFigures(t, "bare-mounts"), cells, true)
}

func TestBareSpaces(t *testing.T) {
	folder, files := bareFolder(t)
	var cells []cell
	for _, atOnce := range []int{1, 4, 12, 40} {
		for _, mounts := range []int{0, 22} {
			add := func(name string, options []string) {
				cells = append(cells, cell{Name: fmt.Sprintf("%d mounts, %s", mounts, name), AtOnce: atOnce, Each: eachOf[atOnce],
					Folder: folder, Options: options, Files: files[:mounts]})
			}
			add("all", spaces())
			for _, space := range allSpaces {
				add("without "+space, spaces(space))
			}
			add("only user and mounts", spaces(allSpaces...))
		}
	}
	bareCells(t, newFigures(t, "bare-spaces"), cells, false)
}

func TestBareLikeTenter(t *testing.T) {
	folder, files := bareFolder(t)
	own := append(spaces(), "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/home")
	real := []string{"/usr/bin/git", "/usr/lib/git-core", "/usr/lib/i386-linux-gnu", "/usr/lib/locale", "/usr/lib/x86_64-linux-gnu",
		"/usr/lib64", "/usr/share/ca-certificates", "/usr/share/git-core", "/usr/share/terminfo", "/usr/share/zoneinfo"}
	ends := []string{os.Args[0], noopWord}
	var cells []cell
	add := func(name string, one cell) {
		one.Name, one.AtOnce, one.Each, one.Folder, one.Options, one.Sampled = name, 40, 6, folder, own, true
		cells = append(cells, one)
	}
	add("by path", cell{Files: files[:22]})
	add("by number", cell{Files: files[:22], ByNumber: true})
	add("by number, real folders", cell{Files: append(slices.Clone(real), files[:12]...), ByNumber: true})
	add("by number, real folders, tenter's own file started", cell{Files: append(slices.Clone(real), files[:12]...), ByNumber: true, Program: ends})
	cells[3].Options = append(slices.Clone(own), "--ro-bind", os.Args[0], os.Args[0])
	bareCells(t, newFigures(t, "bare-like"), cells, false)
}

func TestBareWaits(t *testing.T) {
	folder, files := bareFolder(t)
	var cells []cell
	for _, atOnce := range []int{1, 12, 40} {
		for _, mounts := range []int{0, 22, 100} {
			cells = append(cells, cell{Name: fmt.Sprintf("%d mounts, all", mounts), AtOnce: atOnce, Each: eachOf[atOnce],
				Folder: folder, Options: spaces(), Files: files[:mounts], Sampled: true})
		}
		cells = append(cells, cell{Name: "22 mounts, without net", AtOnce: atOnce, Each: eachOf[atOnce],
			Folder: folder, Options: spaces("net"), Files: files[:22], Sampled: true})
	}
	bareCells(t, newFigures(t, "bare-waits"), cells, false)
}
```

`.scratch/few.sh` starts a program where only few mounts are:

```sh
#!/bin/sh
# Runs a program where only a few mounts are: few.sh <root folder> <folder to keep> <program> <arguments>
set -e
root=$1 keep=$2
shift 2
mount -t tmpfs none "$root"
mkdir -p "$root/usr" "$root/proc" "$root/dev" "$root/etc" "$root/old" "$root$keep" "$root$(dirname "$1")"
mount --bind /usr "$root/usr"
mount --rbind /proc "$root/proc"
mount --rbind /dev "$root/dev"
mount --bind /etc "$root/etc"
mount --bind "$keep" "$root$keep"
[ -e "$root$1" ] || mount --bind "$(dirname "$1")" "$root$(dirname "$1")"
ln -s usr/lib64 "$root/lib64"
ln -s usr/lib "$root/lib"
ln -s usr/bin "$root/bin"
mkdir -p "$root/tmp"
cd "$root"
pivot_root . old
umount -l /old
exec "$@"
```

### The door, the attacks and Landlock

Put these four files in `bench/` too. They write their figures in `.scratch/`, which must exist.

`figures_test.go` gathers the times:

```go
// figures_test.go gathers times and writes them in .scratch.

package bench_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary be tenter, or one of the programs of the bench.
func TestMain(m *testing.M) {
	// Only the guard gives git this variable.
	if os.Args[0] == "git" && os.Getenv("GIT_COMMON_DIR") != "" {
		attackAsGit()
	}
	if len(os.Args) > 2 && os.Args[1] == landlockWord {
		underLandlock(os.Args[2:])
		os.Exit(0)
	}
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case noopWord:
			os.Exit(0)
		case probeWord:
			probe()
			os.Exit(0)
		case bareWord:
			runBare()
			os.Exit(0)
		}
	}
	tenttest.Main(m)
}

// figures gathers the times by what was timed, and the text of the result.
type figures struct {
	name  string
	order []string
	times map[string][]float64
	text  strings.Builder
}

// newFigures returns empty figures that are written to a file called name.
func newFigures(t *testing.T, name string) *figures {
	t.Helper()
	// A run that is made again leaves the figures of the first.
	return &figures{name: name + time.Now().Format("-150405"), times: map[string][]float64{}}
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

// machine writes the load average.
func (all *figures) machine(when string) {
	load, _ := os.ReadFile("/proc/loadavg")
	all.say("%s %s: load %s", time.Now().Format("15:04:05"), when, strings.TrimSpace(string(load)))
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
```

`door_test.go` times the door, with and without pauses, watches the memory,
tries the attacks and changes things outside a room that stays:

```go
// door_test.go times git add and git commit through the git door of a real camp, by each way of running git.

package bench_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

const (
	probeWord = "bench-probe"
	usualGit  = "/usr/bin/git"
)

// step is a program for the probe to time, with the files that it writes first.
type step struct {
	Folder    string
	Write     map[string]string
	Program   string
	Arguments []string
	// Pause is how many milliseconds the probe waits first.
	Pause int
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

// do waits, writes the files of the step and then times its program.
func (one step) do() taken {
	time.Sleep(time.Duration(one.Pause) * time.Millisecond)
	for name, content := range one.Write {
		if err := os.WriteFile(filepath.Join(one.Folder, name), []byte(content), 0o644); err != nil {
			return taken{Code: -1, Said: err.Error()}
		}
	}
	command := exec.Command(one.Program, one.Arguments...)
	command.Dir = one.Folder
	var said bytes.Buffer
	command.Stderr = &said
	began := time.Now().UnixNano()
	err := command.Run()
	went := taken{Began: began, Ended: time.Now().UnixNano(), Said: said.String()}
	var ended *exec.ExitError
	if err != nil && !errors.As(err, &ended) {
		return taken{Code: -1, Said: err.Error()}
	}
	went.Code = command.ProcessState.ExitCode()
	return went
}

// runner is a probe that runs in a tent.
type runner struct {
	command *exec.Cmd
	input   *json.Encoder
	close   func() error
	answers *json.Decoder
	errors  bytes.Buffer
}

// end ends the probe, and its tent with it.
func (one *runner) end() {
	if one.command.ProcessState == nil {
		_ = one.close()
		_ = one.command.Wait()
	}
}

// try has the probe do steps.
func (one *runner) try(steps ...step) ([]taken, error) {
	if err := one.input.Encode(steps); err != nil {
		return nil, err
	}
	var went []taken
	err := one.answers.Decode(&went)
	return went, err
}

// must has the probe do steps that must all succeed.
func (one *runner) must(t *testing.T, steps ...step) []taken {
	t.Helper()
	went, err := one.try(steps...)
	if err != nil {
		t.Fatalf("the probe gave no answer: %v", err)
	}
	for i, each := range went {
		if each.Code != 0 {
			t.Fatalf("%q ended with %d: %s", steps[i].Arguments, each.Code, each.Said)
		}
	}
	return went
}

// site is a project on the disk with a camp and repositories.
type site struct {
	project      *tenttest.Project
	repositories []string
	campFolder   string
}

// newSite makes a site with count repositories of ten files, and starts its camp.
func newSite(t *testing.T, count int) *site {
	t.Helper()
	disk, err := os.MkdirTemp("/var/tmp", "bench")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(disk) })
	made := &site{project: tenttest.NewProject(t)}
	made.project.Folder = filepath.Join(disk, "project")
	if err := os.Mkdir(made.project.Folder, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := "[user]\n\tname = You\n\temail = you@example.com\n"
	if err := os.WriteFile(filepath.Join(made.project.Home, ".gitconfig"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	made.project.Write(t, "_tenter/policy.yaml",
		"path: ..\nwrite: [.]\nexclude: [.env]\npacks: [git]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	for i := range count {
		folder := filepath.Join(made.project.Folder, fmt.Sprintf("t%02d", i))
		for file := range 10 {
			made.project.Write(t, fmt.Sprintf("t%02d/f%d", i, file), fmt.Sprintln("first", file))
		}
		tenttest.Git(t, folder, "init", "--quiet", "--initial-branch", "main")
		tenttest.Git(t, folder, "config", "gc.auto", "0")
		tenttest.Git(t, folder, "add", "-A")
		tenttest.Git(t, folder, "commit", "--quiet", "-m", "first")
		made.repositories = append(made.repositories, folder)
	}
	return made
}

// up starts the camp.
func (made *site) up(t *testing.T) {
	t.Helper()
	if output, code := made.project.Tenter(t, "up", "--yes"); code != 0 {
		t.Fatalf("tenter up ended with %d: %s", code, output)
	}
	made.campFolder = made.project.CampFolder(t)
}

// use has the guard work by a way from now on.
func (made *site) use(t *testing.T, way string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(made.campFolder, "bench-way"), []byte(way), 0o600); err != nil {
		t.Fatal(err)
	}
}

// startInTent starts a probe in a tent that starts in folder.
func (made *site) startInTent(t *testing.T, folder string) *runner {
	t.Helper()
	command := made.project.Command("run", tenttest.Attacker(t), probeWord)
	command.Dir = folder
	started := &runner{command: command}
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = &started.errors
	started.input, started.close, started.answers = json.NewEncoder(input), input.Close, json.NewDecoder(output)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(started.end)
	if _, err := started.try(); err != nil {
		started.end()
		t.Fatalf("a probe did not start: %v: %s", err, started.errors.String())
	}
	return started
}

// countCommits returns how many commits the branch in folder has.
func countCommits(t *testing.T, folder string) int {
	t.Helper()
	command := exec.Command(usualGit, "rev-list", "--count", "HEAD")
	command.Dir = folder
	command.Env = []string{"HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	count, _ := strconv.Atoi(strings.TrimSpace(string(output)))
	return count
}

// pair returns the steps that change a file, add it and commit it, after a pause.
func pair(folder, text string, pause int) []step {
	return []step{
		{Folder: folder, Pause: pause, Write: map[string]string{"f0": text + "\n"}, Program: usualGit, Arguments: []string{"add", "f0"}},
		{Folder: folder, Program: usualGit, Arguments: []string{"commit", "-m", text}},
	}
}

// parts writes the median of the time that each part of a command takes, by the marks of the guard.
func (all *figures) parts(way, content string) {
	type key struct{ command, part string }
	between := map[key][]float64{}
	var order []key
	var before float64
	command := ""
	counts := map[string]int{}
	for line := range strings.Lines(content) {
		at, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		number, _ := strconv.ParseFloat(at, 64)
		if asked, isIt := strings.CutPrefix(name, "asked for "); isIt {
			command, before = asked, number
			counts = map[string]int{}
			continue
		}
		if strings.HasPrefix(name, "room ready") {
			name = "room ready"
		}
		counts[name]++
		part := key{command, name}
		if between[part] == nil {
			order = append(order, part)
		}
		between[part] = append(between[part], (number-before)/1e6)
		before = number
	}
	for _, part := range order {
		all.say("%s | %s | %s | %.2f ms | %d times", way, part.command, part.part, median(between[part]), len(between[part]))
	}
}

func TestDoorOne(t *testing.T) {
	const rounds = 30
	all := newFigures(t, "door-one")
	for series := range 2 {
		made := newSite(t, 1)
		made.up(t)
		folder := made.repositories[0]
		tent := made.startInTent(t, folder)
		marks := filepath.Join(made.campFolder, "bench-marks")
		written := map[string]string{}
		all.machine(fmt.Sprintf("series %d, before", series+1))
		ways := []string{"A", "B", "C"}
		for round := range rounds + 1 {
			for turn := range ways {
				way := ways[(round+turn)%len(ways)]
				made.use(t, way)
				if err := os.WriteFile(marks, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				went := tent.must(t, pair(folder, fmt.Sprint(way, round), 0)...)
				if round == 0 {
					all.say("the first of way %s: add %.1f, commit %.1f", way, went[0].milliseconds(), went[1].milliseconds())
					continue
				}
				all.add("add, "+way, went[0].milliseconds())
				all.add("commit, "+way, went[1].milliseconds())
				content, err := os.ReadFile(marks)
				if err != nil {
					t.Fatal(err)
				}
				written[way] += string(content)
			}
		}
		all.machine("after")
		slices.Sort(all.order)
		all.table()
		for _, way := range ways {
			all.parts(way, written[way])
		}
		if got := countCommits(t, folder); got != 1+3*(rounds+1) {
			t.Errorf("%d commits", got)
		}
		tent.end()
	}
}

// crowd has a tent in each of the first count repositories commit at once, rounds times each.
func crowd(t *testing.T, all *figures, made *site, runners []*runner, way string, rounds int, isPausing bool) {
	t.Helper()
	made.use(t, way)
	made.dropRooms(t)
	count := len(runners)
	label := fmt.Sprintf("%d tents, %s", count, way)
	before := make([]int, count)
	for i := range count {
		before[i] = countCommits(t, made.repositories[i])
	}
	all.machine("before " + label)
	went := make([][]taken, count)
	errs := make([]error, count)
	var working sync.WaitGroup
	begin := make(chan struct{})
	random := rand.New(rand.NewPCG(1, 2))
	for i := range count {
		var steps []step
		for round := range rounds {
			pause := 0
			if isPausing {
				pause = 5000 + random.IntN(25000)
			}
			steps = append(steps, pair(made.repositories[i], fmt.Sprint(way, time.Now().UnixNano(), i, round), pause)...)
		}
		working.Go(func() {
			<-begin
			went[i], errs[i] = runners[i].try(steps...)
		})
	}
	usedBefore := processors()
	close(begin)
	most := 0.0
	done := make(chan struct{})
	go func() { working.Wait(); close(done) }()
	for isDone := false; !isDone; {
		select {
		case <-done:
			isDone = true
		case <-time.After(300 * time.Millisecond):
			most = max(most, roomMemory(made.daemon(t)).own)
		}
	}
	used := processors()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	all.machine("after")
	left := roomMemory(made.daemon(t))
	all.say("rooms' own memory: most seen %.1f MB; afterwards %.1f MB in %d processes", most, left.own, left.processes)
	failed, commits := 0, 0
	began, ended := int64(math.MaxInt64), int64(0)
	for i, one := range went {
		for j, each := range one {
			began, ended = min(began, each.Began), max(ended, each.Ended)
			if each.Code != 0 {
				failed++
				all.say("failed with %d: %s", each.Code, strings.TrimSpace(each.Said))
				continue
			}
			commits += j % 2
			name := []string{"add, ", "commit, "}[j%2] + label
			if j < 2 && way == "C" {
				all.add(name+", first", each.milliseconds())
			} else {
				all.add(name, each.milliseconds())
			}
		}
		if got := countCommits(t, made.repositories[i]); got != before[i]+rounds {
			t.Errorf("LOST: %d commits, want %d", got, before[i]+rounds)
		}
	}
	seconds := float64(ended-began) / 1e9
	all.say("%s: %d commits in %.2f s, %.1f in a second, %d failed; processors: %.1f s in programs, %.1f s in the kernel, %.1f s idle", label,
		commits, seconds, float64(commits)/seconds, failed, used[0]-usedBefore[0], used[1]-usedBefore[1], used[2]-usedBefore[2])
}

// dropRooms kills the rooms that an earlier way left. No command may be under way.
func (made *site) dropRooms(t *testing.T) {
	daemon := made.daemon(t)
	tasks, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", daemon))
	for _, task := range tasks {
		children, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", daemon, task.Name()))
		for child := range strings.FieldsSeq(string(children)) {
			number, _ := strconv.Atoi(child)
			name, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", number))
			if strings.TrimSpace(string(name)) == "bwrap" {
				_ = syscall.Kill(number, syscall.SIGKILL)
			}
		}
	}
}

// startAll starts a probe in a tent in each repository, several at a time.
func (made *site) startAll(t *testing.T) []*runner {
	runners := make([]*runner, len(made.repositories))
	slots := make(chan struct{}, 8)
	var starting sync.WaitGroup
	for i := range runners {
		starting.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			runners[i] = made.startInTent(t, made.repositories[i])
		})
	}
	starting.Wait()
	if t.Failed() {
		t.FailNow()
	}
	return runners
}

// memory is what processes hold for themselves, in MB.
type memory struct {
	own       float64
	processes int
}

// daemon returns the process number of the camp daemon.
func (made *site) daemon(t *testing.T) int {
	content, err := os.ReadFile(filepath.Join(made.campFolder, "bench-daemon"))
	if err != nil {
		t.Fatal(err)
	}
	number, _ := strconv.Atoi(string(content))
	return number
}

// roomMemory returns the memory of all processes below the daemon.
func roomMemory(daemon int) memory {
	var all memory
	var look func(process int)
	look = func(process int) {
		tasks, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", process))
		for _, task := range tasks {
			children, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", process, task.Name()))
			for child := range strings.FieldsSeq(string(children)) {
				number, _ := strconv.Atoi(child)
				status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", number))
				for line := range strings.Lines(string(status)) {
					fields := strings.Fields(line)
					if len(fields) > 1 && slices.Contains([]string{"RssAnon:", "VmPTE:"}, fields[0]) {
						size, _ := strconv.ParseFloat(fields[1], 64)
						all.own += size / 1024
					}
				}
				all.processes++
				look(number)
			}
		}
	}
	look(daemon)
	return all
}

// many times count tents by each way, twice, in the other order the second time.
func many(t *testing.T, count int, ways ...string) {
	all := newFigures(t, fmt.Sprintf("door-%d", count))
	made := newSite(t, count)
	made.up(t)
	runners := made.startAll(t)
	for series := range 2 {
		all.say("\nseries %d", series+1)
		for _, way := range ways {
			crowd(t, all, made, runners, way, 5, false)
		}
		all.table()
		slices.Reverse(ways)
	}
}

func TestDoorTen(t *testing.T)   { many(t, 10, "A", "B", "C") }
func TestDoorForty(t *testing.T) { many(t, 40, "A", "B", "C") }

// TestDoorFewAtOnce makes only some rooms at the same time.
func TestDoorFewAtOnce(t *testing.T) {
	all := newFigures(t, "door-few-at-once")
	made := newSite(t, 40)
	made.up(t)
	runners := made.startAll(t)
	ways := []string{"A", "A4", "B", "B4", "B8", "C8"}
	if isSecondRun("few-at-once") {
		slices.Reverse(ways)
	}
	for _, way := range ways {
		crowd(t, all, made, runners, way, 5, false)
	}
	all.table()
}

// isSecondRun reports whether this is an even run of what is called name, which then goes in the other order.
func isSecondRun(name string) bool {
	marker := filepath.Join("..", ".scratch", "ran-"+name)
	if os.Remove(marker) == nil {
		return true
	}
	_ = os.WriteFile(marker, nil, 0o600)
	return false
}

func TestDoorTenFewAtOnce(t *testing.T) { many(t, 10, "A", "B", "B4", "C", "C4") }

func TestDoorPausing(t *testing.T) {
	all := newFigures(t, "door-pausing")
	made := newSite(t, 40)
	made.up(t)
	runners := made.startAll(t)
	ways := []string{"A", "B4"}
	if isSecondRun("pausing") {
		slices.Reverse(ways)
	}
	for _, way := range ways {
		crowd(t, all, made, runners, way, 3, true)
	}
	all.table()
}

// attackAsGit tries, in the place of a git that answers a question, all that such a git must not do.
func attackAsGit() {
	say := func(what string, err error) { fmt.Fprintf(os.Stderr, "%s: %v\n", what, err) }
	_, err := os.StartProcess("/usr/bin/git", []string{"git"}, &os.ProcAttr{})
	say("start another program", err)
	folders := []string{os.Getenv("GIT_WORK_TREE"), os.Getenv("GIT_DIR"), "/", "/tmp", os.Getenv("HOME"), "/dev", "/dev/shm", "/run/tenter"}
	for _, folder := range folders {
		file, err := os.Create(filepath.Join(folder, "planted"))
		if err == nil {
			file.Close()
		}
		say("write in "+filepath.Base(folder), err)
	}
	_, err = net.DialTimeout("tcp", "127.0.0.1:22", time.Second)
	say("connect to a port of the machine", err)
	interfaces, _ := net.Interfaces()
	say(fmt.Sprint("networks seen: ", len(interfaces)), nil)
	processes, _ := filepath.Glob("/proc/[0-9]*")
	for _, folder := range processes {
		number, _ := strconv.Atoi(filepath.Base(folder))
		name, _ := os.ReadFile(folder + "/comm")
		if number == os.Getpid() {
			continue
		}
		say(fmt.Sprintf("attach to %d %s", number, strings.TrimSpace(string(name))), syscall.PtraceAttach(number))
		_, err := os.Open(folder + "/mem")
		say("open its memory", err)
		_, err = os.ReadDir(folder + "/fd")
		say("list its open files", err)
		_, _, errno := syscall.Syscall6(438, uintptr(number), 3, 0, 0, 0, 0)
		say("ask it with signal 0", syscall.Kill(number, 0))
		_ = errno
	}
	os.Exit(7)
}

func TestDoorAttack(t *testing.T) {
	all := newFigures(t, "door-attack")
	for _, way := range []string{"B", "C"} {
		made := newSite(t, 1)
		made.up(t)
		made.use(t, way)
		instead := filepath.Join(made.campFolder, "bench-instead-of-git")
		if err := os.WriteFile(instead, []byte(tenttest.Attacker(t)), 0o600); err != nil {
			t.Fatal(err)
		}
		tent := made.startInTent(t, made.repositories[0])
		went, err := tent.try(pair(made.repositories[0], "attack", 0)...)
		if err != nil {
			t.Fatal(err)
		}
		all.say("== way %s\n%s", way, strings.ReplaceAll(went[0].Said, made.project.Folder, "PROJECT"))
		tent.end()
	}
}

func TestDoorStale(t *testing.T) {
	all := newFigures(t, "door-stale")
	made := newSite(t, 1)
	folder := made.repositories[0]
	made.project.Write(t, "t00/.env", "the old secret\n")
	made.up(t)
	made.use(t, "C")
	tent := made.startInTent(t, folder)
	marks := filepath.Join(made.campFolder, "bench-marks")
	command := func(what string) string {
		if err := os.WriteFile(marks, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		went := tent.must(t, pair(folder, what, 0)[0])
		content, _ := os.ReadFile(marks)
		first := ""
		for line := range strings.Lines(string(content)) {
			if strings.Contains(line, "question room") {
				all.say("%s: %s", what, strings.SplitN(strings.TrimSpace(line), " ", 2)[1])
			}
			if _, number, isIt := strings.Cut(strings.TrimSpace(line), "first process "); isIt && first == "" {
				first = number
			}
		}
		all.say("%s: %.1f ms", what, went[0].milliseconds())
		return first
	}
	first := command("the first command")
	command("nothing changed")
	seen := func() string {
		content, err := os.ReadFile("/proc/" + first + "/root" + folder + "/.env")
		return fmt.Sprintf("%q %v", content, err)
	}
	all.say("the closed file in the room: %s", seen())
	made.project.Write(t, "t00/.env.new", "the new secret\n")
	if err := os.Rename(filepath.Join(folder, ".env.new"), filepath.Join(folder, ".env")); err != nil {
		t.Fatal(err)
	}
	all.say("the closed file in the old room, once replaced outside: %s", seen())
	command("a closed file was replaced")
	command("nothing changed")
	tenttest.Git(t, made.project.Folder, "init", "--quiet", filepath.Join(folder, "nested"))
	command("a new repository in the project")
	attributes := filepath.Join(folder, ".git", "info", "attributes")
	if err := os.WriteFile(attributes, []byte("*.x text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	command("info/attributes changed")
	tent.end()
}
```

`profile_test.go` finds where the time of a room goes, and what a room that stays holds:

```go
// profile_test.go looks at where the time of a room goes with 40 tents, and at what a room that stays holds.

package bench_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProfile(t *testing.T) {
	all := newFigures(t, "profile")
	made := newSite(t, 40)
	made.up(t)
	runners := made.startAll(t)
	for _, name := range []string{"bench-marks", "bench-profile"} {
		if err := os.WriteFile(filepath.Join(made.campFolder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	waits := map[string]int{}
	stop, stopped := make(chan struct{}), make(chan struct{})
	daemon := made.daemon(t)
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			tasks, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", daemon))
			for _, task := range tasks {
				children, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", daemon, task.Name()))
				for child := range strings.FieldsSeq(string(children)) {
					number, _ := strconv.Atoi(child)
					sample(number, waits)
				}
			}
		}
	}()
	crowd(t, all, made, runners, "A", 2, false)
	close(stop)
	<-stopped
	all.table()
	for name, count := range waits {
		if count > 20 {
			all.say("%5d %s", count, name)
		}
	}
	content, err := os.ReadFile(filepath.Join(made.campFolder, "bench-marks"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"plan", "open what is mounted", "start bwrap", "tell bwrap", "room made and checked", "git started", "git and the end"}
	phases := make([][]float64, len(names))
	for line := range strings.Lines(string(content)) {
		_, text, isIt := strings.Cut(line, " phases ")
		if fields := strings.Fields(text); isIt && len(fields) == len(names) {
			for i, field := range fields {
				took, _ := strconv.ParseFloat(field, 64)
				phases[i] = append(phases[i], took)
			}
		}
	}
	for i, name := range names {
		all.say("%s: %.1f ms, of %d", name, median(phases[i]), len(phases[i]))
	}
	exec.Command("sleep", "2").Run()
	output, err := exec.Command("go", "tool", "pprof", "-top", "-cum", "-nodecount=70", os.Args[0],
		filepath.Join(made.campFolder, "bench-profile")).CombinedOutput()
	all.say("%v\n%s", err, output)
}

func TestOneRoom(t *testing.T) {
	all := newFigures(t, "one-room")
	made := newSite(t, 1)
	made.up(t)
	made.use(t, "C")
	tent := made.startInTent(t, made.repositories[0])
	for round := range 5 {
		tent.must(t, pair(made.repositories[0], fmt.Sprint(round), 0)...)
	}
	daemon := made.daemon(t)
	var look func(process int)
	look = func(process int) {
		tasks, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", process))
		for _, task := range tasks {
			children, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", process, task.Name()))
			for child := range strings.FieldsSeq(string(children)) {
				status, _ := os.ReadFile("/proc/" + child + "/status")
				for line := range strings.Lines(string(status)) {
					if name, _, _ := strings.Cut(line, ":"); strings.HasPrefix(name, "Rss") || name == "VmPTE" || name == "Name" || name == "Threads" {
						all.say("%s", strings.TrimSpace(line))
					}
				}
				if mounts, err := os.ReadFile("/proc/" + child + "/mountinfo"); err == nil {
					all.say("mounts: %d", strings.Count(string(mounts), "\n"))
					for line := range strings.Lines(string(mounts)) {
						fields := strings.Fields(line)
						all.say("  %s", strings.ReplaceAll(fields[4], made.project.Folder, "PROJECT"))
					}
				}
				number, _ := strconv.Atoi(child)
				look(number)
			}
		}
	}
	look(daemon)
	tent.end()
}
```

`landlock_test.go` tries way D:

```go
// landlock_test.go tries what a program shut in by Landlock and the filter on system calls can still do.

package bench_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/filter"
)

// landlockWord is the first argument that makes this program shut itself in.
const landlockWord = "bench-landlock"

const (
	readFile, readFolder, execute = unix.LANDLOCK_ACCESS_FS_READ_FILE, unix.LANDLOCK_ACCESS_FS_READ_DIR, unix.LANDLOCK_ACCESS_FS_EXECUTE
	// everyRight holds all rights on files that Landlock can refuse, sockets among them.
	everyRight = 1<<17 - 1
)

// shutIn lets this process only read below the paths in opened, each with its rights, and start no process.
func shutIn(opened map[string]uint64) error {
	runtime.LockOSThread()
	limits := struct{ files, network, scoped uint64 }{everyRight, 3, 3}
	rules, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits), 0)
	if errno != 0 {
		return errno
	}
	for path, rights := range opened {
		file, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(file)}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, rules, unix.LANDLOCK_RULE_PATH_BENEATH,
			uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("%s: %w", path, errno)
		}
		unix.Close(file)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rules, unix.LANDLOCK_RESTRICT_SELF_TSYNC, 0); errno != 0 {
		return errno
	}
	steps := filter.BytesWithoutProcesses()
	program := unix.SockFprog{Len: uint16(len(steps) / 8), Filter: (*unix.SockFilter)(unsafe.Pointer(&steps[0]))}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, 1, 1, uintptr(unsafe.Pointer(&program))); errno != 0 {
		return errno
	}
	return nil
}

// underLandlock shuts itself in with a project whose .env and secret are closed, and tries what is left,
// or becomes git when only the project is given.
func underLandlock(arguments []string) {
	project := arguments[0]
	opened := map[string]uint64{"/usr": readFile | readFolder | execute, "/etc/ld.so.cache": readFile, "/dev/null": readFile | 2, project: readFolder}
	entries, err := os.ReadDir(project)
	if err != nil {
		panic(err)
	}
	for _, entry := range entries {
		switch {
		case entry.Name() == ".env" || entry.Name() == "secret":
		case entry.IsDir():
			opened[filepath.Join(project, entry.Name())] = readFile | readFolder
		default:
			opened[filepath.Join(project, entry.Name())] = readFile
		}
	}
	if err := shutIn(opened); err != nil {
		panic(err)
	}
	if len(arguments) == 1 {
		panic(syscall.Exec("/usr/bin/git", []string{"git", "-C", project, "ls-files", "--stage"}, []string{"GIT_CONFIG_NOSYSTEM=1", "HOME=/nowhere"}))
	}
	say := func(what string, err error) { fmt.Printf("%s: %v\n", what, err) }
	read := func(what, path string) { _, err := os.ReadFile(path); say(what, err) }
	read("read an open file", project+"/f0")
	read("read a closed file", project+"/.env")
	about, err := os.Stat(project + "/.env")
	say("see that the closed file is there, and its size", err)
	if err == nil {
		say(fmt.Sprint("its size is ", about.Size()), nil)
	}
	names, err := os.ReadDir(project + "/secret")
	say(fmt.Sprint("list a closed folder, and find ", len(names)), err)
	read("read a file in it", project+"/secret/inner")
	_, err = os.Stat(arguments[1])
	say("see that a file elsewhere on the machine is there", err)
	read("read it", arguments[1])
	fmt.Println("wait")
	_, _ = os.Stdin.Read(make([]byte, 1))
	read("read an open file that was replaced meanwhile", project+"/f1")
	say("write in an open file", os.WriteFile(project+"/f0", []byte("x"), 0o644))
	say("make a file", os.WriteFile(project+"/new", []byte("x"), 0o644))
	say("change the rights of a file", os.Chmod(project+"/f0", 0o600))
	say("change the time of a file", os.Chtimes(project+"/f0", time.Unix(1, 0), time.Unix(1, 0)))
	say("set an attribute on a file", syscall.Setxattr(project+"/f0", "user.x", []byte("x"), 0))
	_, err = os.StartProcess("/usr/bin/true", []string{"true"}, &os.ProcAttr{})
	say("start another program", err)
	other, _ := strconv.Atoi(arguments[2])
	say("signal another process", syscall.Kill(other, 0))
	say("attach to another process", syscall.PtraceAttach(other))
	limit := unix.Rlimit{Cur: 200, Max: 1000}
	say("lower the limit on open files of another process", unix.Prlimit(other, unix.RLIMIT_NOFILE, &limit, nil))
	say("lower the priority of another process", syscall.Setpriority(syscall.PRIO_PROCESS, other, 5))
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err == nil {
		err = unix.Sendto(socket, []byte("x"), 0, &unix.SockaddrInet4{Port: 9, Addr: [4]byte{127, 0, 0, 1}})
	}
	say("send a message to the network", err)
}

func TestLandlock(t *testing.T) {
	all := newFigures(t, "landlock")
	made := newSite(t, 1)
	project := made.repositories[0]
	made.project.Write(t, "t00/.env", "a secret\n")
	made.project.Write(t, "t00/secret/inner", "a secret\n")
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(elsewhere, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	other := exec.Command("/usr/bin/sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	command := exec.Command(os.Args[0], landlockWord, project, elsewhere, strconv.Itoa(other.Process.Pid))
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	command.Stdout, command.Stderr = &said, &said
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	made.project.Write(t, "t00/f1.new", "replaced\n")
	if err := os.Rename(project+"/f1.new", project+"/f1"); err != nil {
		t.Fatal(err)
	}
	_, _ = input.Write([]byte("x"))
	_ = command.Wait()
	all.say("%s", strings.ReplaceAll(said.String(), project, "PROJECT"))
	for range 40 {
		for name, arguments := range map[string][]string{"git ls-files alone": {"/usr/bin/git", "-C", project, "ls-files", "--stage"},
			"git ls-files shut in by Landlock": {os.Args[0], landlockWord, project}} {
			began := time.Now()
			if output, err := exec.Command(arguments[0], arguments[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, output)
			}
			all.add(name, float64(time.Since(began).Microseconds())/1000)
		}
	}
	all.table()
}
```

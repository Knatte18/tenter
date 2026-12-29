# Measurement: the time of a tent start, and of a commit, once Rust makes the tents

[The first measurement](tent-start-time.md) timed `tenter run true` while Go made the tents.
What does a start take now that `tenter-tent` makes them, where does the time go, and is either of two cuts worth making?
How long do a small `git add` and `git commit` take through the git guard, against `v1.0.0`,
and did it change when the guard moved to Rust?

```yaml
status:   answered 2026-12-29
outcome:  the packs name their caches, and those are not searched. A start with full Go caches then takes 62 ms, as with empty ones, against 1.9 s with v1.1.0. The search on several processors was not made; the line in the pack default was. A git add and commit took 67 ms, against 92 with v1.0.0. With the git guard in Rust they take 77 to 78 ms, and 77 to 79 with the build before it in the same rounds
date:     2026-12-28; 2026-12-29 for the caches, the git guard in Rust, the shim alone and stopping a camp
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, ext4 on an NVMe disk
tools:    on 2026-12-28, tenter and tenter-tent at 6218e2d, for the starts with timing marks added, and v1.0.0 for the commits; on 2026-12-29, for the caches the builds that stand under With the caches left out, for the git guard and the shim both programs at 545b68b and at 450421c, and for stopping a camp at 0e0e684 without and with the wait in `stopProgram`, bubblewrap 0.11.1, git 2.53.0; Go 1.26.8, Rust 1.100.1
method:   throwaway projects, camps and Go caches; three rounds of each way, by turns except for stopping a camp, on a machine in ordinary use; the rounds for the caches stand under With the caches left out
```

## Answers

1. **On 2026-12-28 a start took 57 ms with the pack `default`, 71 with `go` and empty caches,
   and 1.75 s with `go` and full caches.**
   The first measurement had 78, 95 and 1746 ms. The wait of 21 ms for opening files is gone.
   The first measurement ran at a load of 3.1 to 3.7, with the machine's own Go caches as the full ones;
   this one ran these three starts at 1.9 to 4.4, with caches made for it.
2. **With `default`, `bwrap` and its mounts took 25 of the 57 ms, and the search for protected names 14.**
   With full caches, the two searches took 1.71 of the 1.75 s: one before the tent and one after it.
3. **The search on several processors is worth making, for the full caches.**
   It takes that start from 1.75 to 0.39 s, and just as much right after a Go build in a tent.
   With `default` it saves only 6 ms.
   It was not made: [leaving the caches out](#with-the-caches-left-out) takes that start to 62 ms, on one processor.
4. **The folder `/usr/lib/cargo/bin/coreutils` as one line in the pack `default` is worth making too.**
   It saves 17 to 19 ms with `default`, and 14 to 20 with `go` and empty caches, on a system that has the folder.
5. **A small `git add` and `git commit` took 67 ms together, against 92 with `v1.0.0`.**
6. **Moving the git guard to Rust left that time as it was.**
   The two commands take 77 to 78 ms with [the guard in Rust](#with-the-git-guard-in-rust),
   and 77 to 79 ms with the build before it, by turns in the same rounds.
7. **The git shim alone takes 0.7 to 0.8 ms**, as before the move.

## The whole start

Medians in milliseconds, one for each round. "Most" is the slowest timed start of all rounds.

| Way | `default` | Most | `default` and `go`, empty caches | Most |
| --- | --- | --- | --- | --- |
| As today | 56.5, 57.1, 58.5 | 67.6 | 72.8, 70.8, 67.7 | 97.0 |
| New search, 1 processor | 55.2, 54.6, 56.1 | 82.0 | 67.0, 67.8, 65.4 | 120.9 |
| New search, 12 processors | 51.6, 50.8, 50.8 | 61.5 | 55.2, 54.3, 54.1 | 104.6 |
| The folder opened as a whole | 39.9, 39.1, 39.9 | 51.2 | 53.1, 53.9, 54.2 | 80.7 |
| **The folder, and the new search on 12** | **34.0, 31.4, 32.2** | 45.7 | **39.1, 36.8, 37.9** | 67.4 |

| Way | `default` and `go`, full caches | Most |
| --- | --- | --- |
| As today | 1790, 1747, 1743 | 1914 |
| New search, 1 processor | 1293, 1257, 1240 | 1324 |
| New search, 12 processors | 407, 382, 391 | 450 |
| The folder opened as a whole | 1748, 1709, 1772 | 1844 |
| **The folder, and the new search on 12** | **390, 377, 379** | 461 |
| As today, right after a Go build in a tent | 1771, 1860, 1751 | 1909 |
| New search on 12, right after a Go build in a tent | 404, 435, 407 | 486 |

A round has 24 timed starts of each way, and 4 with full caches.
The load average over one minute, at the start and end of each round:

| Round | `default` | Empty caches | Full caches | After a build |
| --- | --- | --- | --- | --- |
| 1 | 1.9 to 1.9 | 1.9 to 2.0 | 1.9 to 2.6 | 4.2 to 6.3 |
| 2 | 2.7 to 2.5 | 2.5 to 2.6 | 2.5 to 2.6 | 5.9 to 5.0 |
| 3 | 2.6 to 2.8 | 2.8 to 3.1 | 2.7 to 4.4 | 5.0 to 4.7 |

### When the names are not in memory

One start searched 195 000 names in 11 500 folders that this study had not read before.
It used the pack `default` with the folders that held them added under `read` in the policy, and today's search.
It took 2.20 s and read 108 MB from the disk, at a load average of 4.2. The next start took 0.23 s and read nothing.

These were other caches of the machine, opened for reading only, so only the search before the tent met them.
Full Go caches hold six times as many names, so their first start can take far longer. That was not measured.

## Where the time goes

Each figure is the middle one of the three rounds' medians, in milliseconds.
A row that joins several marks is the sum of theirs.

| Part | `default` | `default`, with the folder | `go`, empty caches | `go`, full caches | `go`, full caches, new search on 12 |
| --- | --- | --- | --- | --- | --- |
| The process starts, and Go with its packages | 1.4 | 1.5 | 1.4 | 1.5 | 1.6 |
| The camp is found, and the policy and packs are read | 0.7 | 0.7 | 0.7 | 0.7 | 0.7 |
| List: the programs are found in `PATH` | 4.0 | 4.1 | 3.8 | 4.1 | 4.1 |
| **List: the open folders are searched** | **13.7** | **13.9** | **25.8** | **897** | **202** |
| List: all else | 1.8 | 1.4 | 2.0 | 2.1 | 1.9 |
| The tent is recorded, the daemon serves it, and changes are noted | 1.0 | 1.0 | 1.0 | 1.0 | 1.1 |
| The list is handed over, and `tenter-tent` starts and reads it | 1.6 | 1.3 | 2.0 | 2.0 | 2.3 |
| Tent: sockets to cover are searched | 1.9 | 1.9 | 2.0 | 1.8 | 1.8 |
| Tent: what is mounted is opened | 0.3 | 0.2 | 0.3 | 0.3 | 0.4 |
| Tent: `bwrap` is started and gets its arguments | 0.5 | 0.5 | 0.5 | 0.5 | 0.5 |
| **Tent: `bwrap` makes namespaces and mounts, and the first program starts** | **24.7** | **9.0** | **24.2** | **24.7** | **24.6** |
| Tent: the mounts are checked from outside | 0.4 | 0.2 | 0.4 | 0.4 | 0.4 |
| Inside: `true` is started, runs and ends | 0.9 | 0.9 | 0.9 | 0.9 | 0.8 |
| End: `bwrap` is gone, and how it went is written | 0.8 | 0.7 | 0.8 | 0.8 | 0.7 |
| End: `tenter` starts again and reads the list | 2.2 | 2.1 | 2.0 | 2.0 | 1.9 |
| **End: new protected names are searched for** | 0.1 | 0.1 | 0.1 | **811** | **142** |
| End: the rest, until the process is gone | 0.3 | 0.3 | 0.3 | 1.1 | 1.2 |
| Sum of the parts | 56.3 | 39.8 | 68.2 | 1752 | 388 |
| The whole start, the middle one of the three medians | 57.1 | 39.9 | 70.8 | 1747 | 391 |

- **Opening what is mounted** went from 21.0 to 0.3 ms, as the first measurement expected of a program in Rust.
- **The search for sockets** went from 4.5 to 1.9 ms.
- **Finding the programs in `PATH`** went from 2.4 to 4.0 ms with `default`, and rose with `go` too.
  The cause was not looked for.
- **The two searches with full caches** went from 837 to 897 ms and from 771 to 811, on other caches and at another load.
- **The two programs that take over from each other** cost about 4 ms: `tenter-tent` starts, and `tenter` starts again at the end.

## The cuts

### Search for protected names on several processors

- **Saves** 1.36 s with full caches, 17 ms with empty ones and 6 ms with `default`.
- **It has two gains, and one needs no more processors.**
  The trial also did less for each name: it put a path together only for a folder or a name that matters.
  On one processor that alone takes the start with full caches from 1.75 to 1.26 s. The other processors do the rest.
- **It uses more processor time:** 2.44 s in place of 1.97 with full caches, and 45 ms in place of 35 with `default`.
  Many starts at once would therefore gain less. That was not measured.
- **It keeps nothing between starts**, so a Go build in between costs it nothing.
  Cut A of the first measurement, which keeps what the search found, got to 0.13 s, but only when no build had run,
  and it must guard a file of kept facts.
- **Code:** about 150 lines in the trial, in `internal/compile`.
  Folders that only a pack opens are gone through at once, and what matters in them is then handled one by one, in the old order.
  The search after the tent goes through every folder that is open for writing in the same way.
- **Safety:** it touches a lock, so it needs attacks of its own in the tests, for both searches.
  In the trial, `tenter show` printed the same as with today's search for each policy,
  also with a `.git` and a `.tenter` deep in the full caches.
  The search after the tent was timed, but not tried with a new name.

### Open the folder of the 100 programs as a whole

- **Saves** 17 to 19 ms with `default` and 14 to 20 with `go` and empty caches. With full caches it is lost in the noise.
- **Code:** one line under `read` in the pack `default`: `/usr/lib/cargo/bin/coreutils`.
- **Safety:** as [the first measurement says](tent-start-time.md#b-mount-one-folder-in-place-of-100-names-of-the-same-file).
  It opens 15 more names of the same file, and whatever the system later puts in that folder.
- **It helps only a system with that folder.**

**Recommendation of 2026-12-28:** make both.
The second was made. In place of the first, [the caches are left out](#with-the-caches-left-out).
Take the search first, since it is the only one that helps where a start takes seconds,
and begin with the smaller work for each name, which is simple and helps on any machine.
The line in the pack is a small decision about what `default` opens.

## With the caches left out

A pack can now name [its caches](../design/packs.md#caches), and neither search goes into them.
`v1.1.0` and the new build were timed on 2026-12-29, on the same machine, with other work running beside them.
Every time is for a whole command, seen from the shell that started it, in milliseconds.

**With full caches a start takes as long as with empty ones: 61.8 ms against 62.9, each the median of 40 starts.**
These are the two rounds where empty and full caches ran by turns:

| Round | Load, start to end | `v1.1.0`, empty | New, empty | `v1.1.0`, full | New, full |
| --- | --- | --- | --- | --- | --- |
| 7 | 5.7 to 4.8 | 61.5 | 62.5 | 1861 | 61.3 |
| 8 | 4.8 to 5.9 | 65.3 | 65.5 | 1907 | 65.7 |
| **Both** | | **62.2** | **62.9** | **1882** | **61.8** |
| Most | | 159 | 906 | 4523 | 723 |

A round has 20 starts of each kind, and 5 of `v1.1.0` with full caches.

### The rounds before

Rounds 1 to 6 ran `default` first, then `go` with empty caches and then `go` with full ones.
Only the two builds ran by turns, so a change in the load falls on one kind of start and not on the next.

| Round | Load, start to end | `default`: `v1.1.0`, new | Empty: `v1.1.0`, new | Full: `v1.1.0`, new |
| --- | --- | --- | --- | --- |
| 1 | 5.4 to 6.7 | 56.0, 61.7 | 86.2, 84.6 | 2286, 75.6 |
| 2 | 6.6 to 5.7 | 54.1, 61.2 | 73.3, 77.3 | 2142, 70.1 |
| 3 | 5.7 to 5.2 | 49.7, 55.9 | 66.4, 65.8 | 2065, 69.5 |
| 4 | 16.8 to 14.2 | 77.9, 82.9 | 63.9, 63.3 | 2152, 72.0 |
| 5 | 14.2 to 15.4 | 121.1, 132.4 | 155.0, 200.6 | 1972, 61.4 |
| 6 | 15.4 to 13.7 | 44.1, 48.9 | 66.0, 65.3 | 3518, 156.7 |

A round has 20 starts of each kind with each build, and 5 with full caches.

- **Three rounds were planned, and eight were run.**
  Rounds 4 to 6 came after a change to the camp daemon's memory, described below.
  In round 6 full caches took 91 ms more than empty ones, at a load of about 14, and `v1.1.0` slowed down too.
  Such a round cannot tell the caches from the load, so rounds 7 and 8 were run by turns.
- **With `default`, a start takes 5 to 11 ms more than with `v1.1.0`, in each of the six rounds.**
  The cause was not split up.
  The new build starts `tenter-tent` twice more for each tent: for the finished list, and after the tent.

### The other commands

Medians of three rounds, with `v1.1.0` first. A round has 20 of `tenter show` and 10 of `tenter up`, and 5 with full caches.

| Command | `default` | Empty caches | Full caches |
| --- | --- | --- | --- |
| `tenter show` | 33.6, 34.7, 30.2 → 34.5, 33.9, 30.3 | 55.5, 48.1, 43.9 → 50.5, 44.2, 39.2 | 1023, 1267, 955 → 41.4, 53.8, 39.0 |
| `tenter up` | 40.9, 46.4, 38.6 → 39.9, 47.4, 42.4 | 54.2, 64.5, 57.7 → 48.9, 62.2, 52.7 | 1048, 1182, 1036 → 50.9, 58.8, 47.5 |

The load was 5.2 to 6.1 in the first round, 5.6 to 5.2 in the second and 5.2 to 4.9 in the third.

### Memory

The most that a command held at once, in MB of 1000 kB, over 5 calls of each at a load of 4.9 to 6.1:

| Command | `v1.1.0`, `default` or empty caches | `v1.1.0`, full caches | New, all three |
| --- | --- | --- | --- |
| `tenter run true` | 14.3 to 15.0 | 18.9 to 19.9 | 11.9 to 12.7 |
| `tenter show` | 13.9 to 14.7 | 18.6 to 20.0 | 11.9 to 13.0 |
| `tenter up` | 13.6 to 14.7 | 16.8 to 19.2 | 11.8 to 12.4 |

What stays for as long as a tent or a camp lives:

| Process | `v1.1.0` | New |
| --- | --- | --- |
| The one that waits for a tent | 2.3 to 2.4 MB, of which 0.42 its own | 3.3 MB, of which 0.42 to 0.43 its own |
| The camp daemon, with the proxy in it, after 5 minutes with three idle tents | 11.4 MB, of which 3.1 its own | 11.5 MB, of which 4.2 its own |

- **The waiting process** holds 0.9 MB more, all of it pages of its program file, which is larger now.
  Several tents share those pages: counted by share, three tents hold 0.73 to 0.81 MB each, and now 0.94 to 0.95.
  Two rounds were weighed with each of two setups, at loads of 5.5 to 8.8.
- **The camp daemon** at first held 11.9 MB against 11.3 after the same five minutes, at loads of 3.7 to 14.6.
  It now gives back what reading a list left behind once a new tent is served.
  The figures in the table are from after that, at loads of 5.6 to 16.8.

### How the caches were timed

- **The builds** were `v1.1.0` at 8339625, and the new one at 6f12f8a, or at 23609b6 from round 4 on.
- **The full caches** were made as [below](#how-it-was-measured), in a home folder made for this.
  All names were in memory, since they had been written right before.
- **One untimed start** of each build went before each kind of start.
- **The order:** rounds 1 to 3, the three rounds of `tenter show` and `tenter up`, the most memory, the memory at rest,
  the change to the daemon, its memory again, rounds 4 to 6, and rounds 7 and 8.

## A commit through the git guard

Each round changed one small file 24 times with each build, and timed `git add` of it and `git commit -m` in a live tent.
Medians in milliseconds, one for each round:

| | `v1.0.0`, where Go makes the tent and the rooms | Now, where Rust makes both |
| --- | --- | --- |
| `git add` | 46.8, 46.1, 46.5 | 34.2, 32.8, 32.9 |
| `git commit` | 46.0, 44.2, 44.6 | 35.0, 33.7, 33.5 |
| **Both** | **92.7, 89.9, 91.8** | **70.0, 66.4, 66.6** |
| Both, the slowest | 134 | 91 |

- **The two commands take 23 to 25 ms less, which is 24 to 27 %.**
- Of what each command saves, [the git shim](rust-git-shim-time.md) accounts for 1.0 to 1.4 ms, as measured before.
  By subtraction, the other 9 to 13 ms are saved in the guard and its rooms. That was not split further.
- The load average was between 4.2 and 4.4 in every round.

### With the git guard in Rust

The same case on 2026-12-29: one small file changed 24 times in a repository of 300 files, in three rounds.
The build before the move, 545b68b, has the guard in Go, and 450421c has it in Rust.
Both make the tent and the rooms with `tenter-tent`.
Medians in milliseconds, one for each round:

| | Guard in Go, 545b68b | Guard in Rust, 450421c |
| --- | --- | --- |
| `git add` | 38.6, 38.1, 39.4 | 38.1, 38.2, 38.7 |
| `git commit` | 39.6, 38.6, 40.5 | 39.3, 39.6, 39.7 |
| **Both** | **78.2, 77.4, 79.4** | **77.3, 78.0, 78.0** |
| Both, the slowest | 88 | 86 |

- The load average over one minute went from 1.18 to 1.25 in round 1, from 1.25 to 1.31 in round 2
  and from 1.31 to 1.42 in round 3.
- Both builds took longer than the 67 ms of the day before. The cause was not looked for,
  so compare only figures from the same rounds.

**The Rust guard did it.**

- The process of the guard, `tenter-tent guard-git`, ran from the `tenter-tent` of 450421c that lay beside `tenter`.
  That was read from `/proc/<number>/exe` right after the camp started.
  Once the guard has turned off its core dumps, the kernel refuses to read the link.
- It started two rooms for `git add` and two for `git commit`.
  They were counted with `strace -f` on `tenter up`, which follows the camp daemon and all it starts,
  as the starts of `bwrap` during one command of each kind. The daemon had no child but the guard.

### The shim alone

Case 1 of [the measurement of the git shim](rust-git-shim-time.md), a command that only asks, with `true` as git,
with the same method: 200 runs in each of three rounds. "Directly" is `true` without a shim. Times are in milliseconds.

| Round | Directly | Shim of 545b68b | Shim of 450421c | 95th percentile, directly | 545b68b | 450421c |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 0.37 | 0.68 | 0.68 | 0.67 | 1.25 | 1.15 |
| 2 | 0.35 | 0.68 | 0.68 | 0.60 | 1.09 | 0.99 |
| 3 | 0.40 | 0.74 | 0.76 | 0.55 | 1.00 | 0.99 |

- The shim of 450421c adds 0.31 to 0.36 ms to the program without it.
- The load average was 2.28 in every round.
- The command was `git status`.

## Stopping a camp

`tenter down` of a camp with its guard and no live tent, on 2026-12-29.
Each of three rounds stopped one camp 41 times, and started it anew after each stop.
Medians in milliseconds, one for each round:

| | `stopProgram` sleeps 10 ms between looks | `stopProgram` waits on the daemon's process |
| --- | --- | --- |
| `tenter down` | 13.4, 12.9, 13.1 | 3.3, 3.3, 3.4 |
| The slowest | 14.8 | 4.6 |

- **The sleep made up about 10 ms of each stop.**
  The daemon ends soon after it is asked, and `tenter down` now goes on when it has.
- **The command was a Go test binary that stands in for `tenter`**, and the guard was `tenter-tent-tester`,
  the build for tests from `rust/tester`, made with `--release`.
  Compare these figures with each other, not with times of the `tenter` program.
- All rounds of the first column ran before all rounds of the second, and the builds differ only in `stopProgram`.
- The load average over one minute was 1.3 after the rounds of each column.

## How it was measured

- **Marks** in `tenter` and `tenter-tent` wrote the time at the end of each part to a file.
  The timing program noted the time right before it started `tenter` and right after it had ended.
  What the marks cost was not timed. The commits ran without marks.
- **Every way of a start or a commit ran by turns with the others** in the same round. One untimed start of each way, or one untimed commit with each build, went before each round.
  Before all rounds, each way with `default` was started twice more, and two commits were made with each build.
- **The full caches were made for this:** the 141 000 names of this machine's `~/go/pkg/mod`,
  and 1 037 000 made-up names in the 256 folders of `~/.cache/go-build`. The files were empty, since the search reads only names.
- **The machine's own Go build cache** was written to by the ordinary builds of `tenter` and the timing program,
  and by nothing in the timed tents.
- **The Go build** was a changed module of two packages that uses `net/http`. It took about 0.6 s with its tent.
- **The names not in memory** were counted as such because the kernel said how much the start read from the disk.
- **The repositories** had 300 text files in 20 folders and one commit at first, and each build had its own.
- **All camps** of 2026-12-28 lay in a runtime folder made for this.
  The only change to `v1.0.0` was the name of that folder.
- **For the commits and the shim of 2026-12-29** no build was changed, and each camp had a project and a home folder made for it.
  The timing program ran in a live tent of each build, and one untimed commit with each build went before each round.

## What was not measured

- Many starts at the same time.
- Full Go caches that are not in memory, and the new search on names that are not.
- A build that writes a large part of the cache anew.
- The packs `git` and `claude` in a start, and a project with many files of its own.
- Another system or kernel.

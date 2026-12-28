# Measurement: the time of a tent start, and of a commit, once Rust makes the tents

[The first measurement](tent-start-time.md) timed `tenter run true` while Go made the tents.
What does a start take now that `tenter-tent` makes them, where does the time go, and is either of two cuts worth making?
How long do a small `git add` and `git commit` take through the git guard, against `v1.0.0`?

```yaml
status:   open
outcome:  open; a start takes 57 ms with the pack default, and still 1.75 s with full Go caches. Searching on 12 processors takes the latter to 0.39 s, and one line in the pack default takes the former to 40 ms. A git add and commit take 67 ms, against 92 with v1.0.0
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, ext4 on an NVMe disk
tools:    tenter and tenter-tent at 6218e2d, for the starts with timing marks added; v1.0.0 for the commits; Go 1.26.8, Rust 1.100.1
method:   throwaway projects, camps and Go caches; three rounds of each way, by turns, on a machine in ordinary use
```

## Answers

1. **A start takes 57 ms with the pack `default`, 71 with `go` and empty caches, and 1.75 s with `go` and full caches.**
   The first measurement had 78, 95 and 1746 ms. The wait of 21 ms for opening files is gone.
   The first measurement ran at a load of 3.1 to 3.7, with the machine's own Go caches as the full ones;
   this one ran these three starts at 1.9 to 4.4, with caches made for it.
2. **With `default`, `bwrap` and its mounts take 25 of the 57 ms, and the search for protected names 14.**
   With full caches, the two searches take 1.71 of the 1.75 s: one before the tent and one after it.
3. **The search on several processors is worth making, for the full caches.**
   It takes that start from 1.75 to 0.39 s, and just as much right after a Go build in a tent.
   With `default` it saves only 6 ms.
4. **The folder `/usr/lib/cargo/bin/coreutils` as one line in the pack `default` is worth making too.**
   It saves 17 to 19 ms with `default`, and 14 to 20 with `go` and empty caches, on a system that has the folder.
5. **A small `git add` and `git commit` take 67 ms together, against 92 with `v1.0.0`.**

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

**Recommendation:** make both.
Take the search first, since it is the only one that helps where a start takes seconds,
and begin with the smaller work for each name, which is simple and helps on any machine.
The line in the pack is a small decision about what `default` opens.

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

## How it was measured

- **Marks** in `tenter` and `tenter-tent` wrote the time at the end of each part to a file.
  The timing program noted the time right before it started `tenter` and right after it had ended.
  What the marks cost was not timed. The commits ran without marks.
- **Every way ran by turns with the others** in the same round. One untimed start of each way, or one untimed commit with each build, went before each round.
  Before all rounds, each way with `default` was started twice more, and two commits were made with each build.
- **The full caches were made for this:** the 141 000 names of this machine's `~/go/pkg/mod`,
  and 1 037 000 made-up names in the 256 folders of `~/.cache/go-build`. The files were empty, since the search reads only names.
- **The machine's own Go build cache** was written to by the ordinary builds of `tenter` and the timing program,
  and by nothing in the timed tents.
- **The Go build** was a changed module of two packages that uses `net/http`. It took about 0.6 s with its tent.
- **The names not in memory** were counted as such because the kernel said how much the start read from the disk.
- **The repositories** had 300 text files in 20 folders and one commit at first, and each build had its own.
- **All camps** lay in a runtime folder made for this. The only change to `v1.0.0` was the name of that folder.

## What was not measured

- Many starts at the same time.
- Full Go caches that are not in memory, and the new search on names that are not.
- A build that writes a large part of the cache anew.
- The packs `git` and `claude` in a start, and a project with many files of its own.
- Another system or kernel.

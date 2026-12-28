# Measurement: where the time of a tent start goes

`tenter run true` takes about 80 ms, while `bwrap` alone takes 4.
Which parts take the rest, and what is worth cutting?

```yaml
status:   open
outcome:  open; three parts take four fifths of a start, and cheap trials of five cuts together took it from 78 to 25 ms. With full Go caches a start takes 1.7 s, and one cut takes that to 0.13 s when no Go build has run since the last start
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, ext4 on an NVMe disk, processor governor powersave
tools:    tenter at 2a22f1e with timing marks added, built with CGO_ENABLED=0; bubblewrap 0.11.1, Go 1.26.8
method:   throwaway projects and camps; 25 starts of each way in each of three rounds, by turns, on a machine that was busy with other work
```

## Answers

1. **Three parts take 61 of the 78 ms with the pack `default`:**
   `bwrap` with its mounts (25 ms), opening what is to be mounted (21 ms), and the search of the open folders (15 ms).
   The search for sockets takes 4.5 ms and finding the programs 2.4. Every other part takes 2 ms or less.
2. **The 21 ms for opening files are a wait, not work.**
   In one start watched with `strace`, two single calls took 11.9 ms together:
   those that gave file number 64 and file number 128.
   There the kernel must enlarge the process's table of open files.
   That the wait is nearly all of the part is inferred from way C, where the part falls from 21 to 0.5 ms;
   the difference between 11.9 and about 20 ms was not explained.
   C is one extra call at the start of `tenter run`, beside the other work, and loosens no lock.
   It saves 23 ms of the whole start though the part falls by only 20.5, and the rest is unexplained or within the noise.
3. **With the pack `go` and full Go caches, a start takes 1.7 s.**
   Tenter goes through every name in `~/go/pkg/mod` and `~/.cache/go-build` before the tent, and again after it.
   Keeping what the search found in each folder, until that folder changes, takes the start to 0.13 s.
   That holds for starts with no Go build in between, since `true` wrote nothing.
4. **The number of mounts matters, as was guessed, and most of them are one and the same file.**
   On this system 100 of the listed programs are second names of one file, in one folder.
   Mounting that folder once saves 29 ms.
5. **Keeping the whole list is not worth it.** Once the search is kept, the rest of the list takes about 5 ms,
   and a check that nothing has changed must repeat much of that.

## The whole start

Medians in milliseconds, one for each round. "Most" is the slowest of all 75 starts.

| Way | `default` | Most | `default` and `go`, empty caches | Most |
| --- | --- | --- | --- | --- |
| As today | 75.6, 78.5, 80.4 | 98.5 | 95.3, 91.4, 96.4 | 121.1 |
| A: keep what the search found | 65.8, 67.1, 68.1 | 85.2 | 73.5, 74.3, 73.6 | 94.8 |
| B: mount the folder of the 100 programs | 49.1, 49.0, 50.4 | 61.2 | 64.0, 65.7, 67.1 | 80.2 |
| C: enlarge the table of open files early | 55.4, 57.5, 55.2 | 71.4 | 70.7, 73.1, 71.5 | 90.8 |
| E: find sockets without a regular expression | 72.4, 73.3, 76.8 | 96.5 | 93.2, 90.4, 93.7 | 107.5 |
| F: give memory back a moment later | 81.7, 77.6, 75.8 | 88.5 | 93.7, 91.0, 91.4 | 125.5 |
| A, C, E and F | 43.5, 43.7, 41.8 | 59.3 | 47.3, 48.3, 46.0 | 65.3 |
| **A, B, C, E and F** | **26.0, 25.3, 24.9** | 39.2 | **28.6, 29.2, 30.6** | 54.9 |
| All of `/usr/bin` open, only to compare | 35.9, 36.9, 36.8 | 46.1 | | |

With the real Go caches of this machine, about 140 000 names in the one and a million in the other, five starts in each round.
No Go build ran between these starts, since `true` wrote nothing, and the figures with A hold only for that:

| Way | `default` and `go`, full caches | Most |
| --- | --- | --- |
| As today | 1759, 1746, 1637 | 1805 |
| A | 133, 136, 128 | 163 |
| A, C, E and F | 104, 105, 108 | 118 |

The load average over one minute was 3.3, 3.5 and 3.2 at the start of the three rounds with `default`,
3.7, 3.5 and 3.1 with empty caches, and 3.7, 3.4 and 3.1 with full ones.

## Where the time goes

Each figure is the middle one of the three rounds' medians, in milliseconds.
"Cut" is with A, B, C, E and F.

| Part | `default` | `default`, cut | `go`, empty caches | `go`, full caches |
| --- | --- | --- | --- | --- |
| The process starts, and Go with its packages | 1.5 | 1.5 | 1.7 | 1.5 |
| The camp is found | 0.4 | 0.5 | 0.5 | 0.4 |
| The policy and the packs are read | 0.2 | 0.2 | 0.3 | 0.2 |
| List: the programs are found in `PATH` | 2.4 | 2.5 | 2.6 | 2.1 |
| **List: the open folders are searched** | **14.6** | 2.4 | **28.8** | **837** |
| List: all else | 2.0 | 1.2 | 2.1 | 1.9 |
| The tent is recorded, the daemon serves it, and changes are noted | 0.9 | 1.4 | 0.9 | 1.0 |
| Tent: sockets to cover are searched | 4.5 | 1.8 | 4.5 | 3.7 |
| Tent: the mounts are planned | 0.3 | 0.2 | 0.3 | 0.2 |
| **Tent: what is mounted is opened** | **21.0** | 0.2 | **22.5** | **22.6** |
| Tent: `bwrap` is started and gets its arguments | 0.5 | 0.4 | 0.6 | 0.5 |
| Tent: memory is given back | 0.7 | 0 | 0.7 | 0.7 |
| **Tent: `bwrap` makes namespaces and mounts** | **25.0** | 9.3 | **26.5** | **23.7** |
| Tent: tenter's first program starts | 0.7 | 0.7 | 0.7 | 0.7 |
| Tent: the mounts are checked from outside | 0.4 | 0.2 | 0.4 | 0.4 |
| Tent: the first process is recorded | 0.1 | 0.1 | 0.1 | 0.1 |
| Inside: the start message, the limit on sockets, the relays, and `true` is started | 0.7 | 0.6 | 0.6 | 0.6 |
| Inside: `true` runs and ends, and that is told | 0.4 | 0.4 | 0.5 | 0.4 |
| End: `bwrap` and the first process are gone | 0.8 | 0.6 | 0.8 | 0.7 |
| **End: new protected names are searched for** | 0.1 | 0.1 | 0.1 | **771** |
| End: the rest, until the process is gone | 0.7 | 0.7 | 0.7 | 1.2 |
| Sum of the parts | 78.0 | 24.9 | 95.8 | 1670 |
| The whole start, the middle one of the three medians | 78.5 | 25.3 | 95.3 | 1746 |

The parts explain more than 95 % of each whole.
The list as a whole, with the policy, takes about 19 ms with `default`.
With the start of the process, the camp and the sockets this is close to 26.5 ms for `tenter show`,
a figure from an earlier measurement that is not in this repository.

**Opening what is mounted.** One start was watched with `strace`.
Of all the calls that open a file, two took over 2 ms: 7.6 ms for the one that gave file number 64, and 4.3 for number 128.
The table of open files has room for 64 at first and is enlarged at these numbers.
The likely reason for the wait is that a Go program has several threads that share the table,
and the kernel then waits until no processor can still be using the old one. That reason was not measured.
The two calls took 11.9 ms together in that start, while the part's median over the rounds is 21 ms.
That the wait is nearly all of the part is inferred from way C:
with the table enlarged in advance, the part falls from 21 to 0.5 ms.
The difference between 11.9 and about 20 ms was not explained.
With way B alone the tent needs fewer files, so only one wait is left, and the part takes 9 ms.

**`bwrap` and its mounts.** After each mount of a file or folder, `bwrap` reads the whole list of mounts again to set the rights.
In the watched start it did so about 150 times, and the list grows with each mount.
A trial outside tenter mounted single files read-only, with `bwrap` and with a small Go program
that uses the kernel's newer calls `open_tree`, `mount_setattr` and `move_mount`, which need no such list:

| Mounts | `bwrap`, medians of three rounds | Direct calls |
| --- | --- | --- |
| 0 | 4.7, 4.1, 4.4 | 2.9, 2.7, 2.7 |
| 50 | 9.2, 7.9, 8.7 | 3.2, 2.9, 3.1 |
| 100 | 14.8, 14.2, 14.6 | 3.6, 3.3, 3.5 |

A hundred mounts cost `bwrap` about 10 ms, and direct calls about 0.8.
The load was 3.5, 3.2 and 3.0. Both programs made the same kinds of namespace, but `bwrap` also made `/proc` and `/dev`.

**The search of the open folders** looks for `.git`, `_tenter` and `.tenter` in all that is open, to lock or close them.
With `default` that is about 17 500 names in 1140 folders, most of them in the folders with shared libraries.
The pack `go` adds 16 700 names in `/usr/share/go-1.26`, and then the caches in the home folder.
Those are open for writing, so they are searched once more when the tent has ended.

## The cuts, in order of what they save

Moving the making of the tent to a small program in Rust is an idea under consideration,
while the policy and the list stay in Go.

### A. Keep what the search found in each folder

- **Saves** 1.6 s with full Go caches, 22 ms with empty ones and 11 ms with `default`.
  The 1.6 s holds for starts with no Go build in between, since `true` wrote nothing.
  About 0.8 s of it comes from the search before the tent and as much from the search after it.
  That split is inferred from the tables: without the first search's 837 ms, 1746 ms would leave about 900, not 133.
- **After a build** much of the saving is likely lost.
  About 955 000 of the names in `~/.cache/go-build` lie directly in 256 folders,
  so one new entry in a folder makes tenter list all of its several thousand names again.
  A build in a tent that writes in most of the 256 brings most of that search back at the end of that tent.
  The next start pays it too if the build ran outside a tent, if the search after a tent does not write the file,
  or for the folders that changed too lately to be kept.
  When this was checked, all 256 had changed within the last ten minutes on this machine.
  The saving after a build was not measured.
- **Lies in** the policy and the list.
- **What it does:** for a folder that only a pack opens, a file beside the camp's records keeps the folders and the guarded names in it,
  with the folder's device, number and times of change.
  The next start asks for those facts and lists the folder again only when any of them differs.
  The search for new protected names after the tent, `MadeNames` in `internal/compile/made.go`, uses the kept facts too.
- **Code:** small to medium, about 120 lines in the trial. One file, read and written by the search.
- **Safety:** it touches a lock, so it needs an attack of its own in the tests.
  The search after the tent is what tells the user of a new `.git` or `_tenter` made in the tent,
  so the attack must cover that search as well.
  - A name that is made, removed or renamed changes the time of its folder. No program in a tent can set that time (`ctime`) back.
    In the trial, a new `.git` and `.tenter` deep in a kept folder were locked and closed at the next start,
    and the list was the same as without the cut.
  - A folder that changed in the last two seconds must not be kept, since a second change in the same tick of the clock would not show.
  - The file must lie where no tent can write. The trial used `.tenter`, which is closed in every tent.
  - A disk that does not keep these times, such as some network disks, would hide a change. Keep nothing for those.
  - Folders that the policy itself opens are searched in full as today, since the policy's bare names can match any file in them.
  - The file holds only the names that this build of tenter guards in a folder that only a pack opens
    (`isGuarded` in `internal/compile/made.go`, and `.tenter` in `search.go`).
    A build that guards another name must not use an older file, so the file must hold a version of that set.
  - `readFolder` in `internal/compile/lines.go` gives nothing for another user's folder that is closed to this user.
    The user's groups can change without changing the folder's times, so such a folder must not be kept as empty.
  - Several tents of a camp can start at once, so the file must be replaced whole,
    and a file that cannot be read must lead to a full search.
  - The trial's test with a new `.git` and `.tenter` covers none of the last three points.
- **A change of the policy** cannot go unseen: only facts about folders are kept, and the list is made anew each time.

### B. Mount one folder in place of 100 names of the same file

- **Saves** 29 ms alone, and 18 beside the other cuts.
- **Lies in** the policy and the list: a line `read: [/usr/lib/cargo/bin/coreutils]` in the pack `default`.
- **Code:** one line in the pack, and the line is skipped on a system without the folder.
- **Safety:** it opens 15 more names, such as `b3sum` and `relpath`.
  Today all 115 names in the folder are the same file, so nothing new can be run.
  If the system later puts another program in that folder, it is open too, and only root can put one there.
- **It holds for this kind of system only.** Where each program is a file of its own in `/usr/bin`, this saves nothing.
- Opening all of `/usr/bin` saves 42 ms, and would open every program on the machine. **That gives up what the packs are for.**

### C. Enlarge the table of open files at the start

- **Saves** 23 ms with either policy.
- **Lies in** making the tent, but the call belongs at the very start of `tenter run`, so that the wait runs beside the making of the list.
- **Code:** about five lines: a goroutine copies an open file to a high number, such as 1000, and closes the copy.
- **Safety:** none lost. No file stays open, and nothing in the tent changes.
- A program in Rust with one thread would most likely not have the wait at all.
  Without such a program, this is the cheapest gain in Go.

### D. Make the mounts without `bwrap`

- **Saves** about 19 ms with today's mounts, and about 4.5 after B. **This is an estimate** from the trial of direct calls:
  no real tent was made this way.
  It assumes about 150 mounts today, as in the watched start, and 50 after B.
  From the time of `bwrap` in the table of parts it takes off the time of direct calls at that number,
  and the 1.7 ms gap between the two programs with no mounts,
  taken to be mostly `/proc` and `/dev`, which the direct calls did not make.
  Today that is 25.0 − 4 − 1.7 ms, and after B 9.3 − 3.1 − 1.7 ms.
  The 4 ms for 150 mounts is extended from the trial, which stopped at 100.
- **Lies in** making the tent, and only fits such a program in Rust.
- **Code:** large. The part would have to make the namespaces, `/proc`, `/dev` and the links, and drop its rights, as `bwrap` does now.
- **Safety:** the largest cost of all. `bwrap` is small, widely used and looked at by many. A mistake here is a hole in every tent.
- **Not advised for the time alone** once B is in.

### E. Find the sockets without a regular expression

- **Saves** 2.4 ms of the 4.5 that the search takes. In the whole start that is hard to tell from the noise.
- **Lies in** making the tent, and also serves the git door.
- **Code:** about 50 lines. The rest of the search looks up each socket's path, which must stay.
- **Safety:** the matcher must give the same answer as today also for paths that hold line breaks or look like an entry.
  The trial gave the same list on this machine, with 1500 sockets, and was not tried on such paths.

### F. Give memory back after `bwrap` has its arguments

- **Saves** 0.7 ms, which the whole start does not show.
- **Lies in** making the tent.
- **Code:** three lines change place, so that the work runs while `bwrap` makes the mounts.
- **Safety:** none lost. That the waiting process ends up as small as today was not measured.

### Not worth it

- **Keep the whole list.** Not timed as a trial, since the figures above bound it.
  With A, the list takes 7.3 ms with `default`, of which 2.5 find the programs and 2.3 are the search.
  To be sure that nothing has changed, a start would have to look up every program in every folder of `PATH` again,
  and ask about every folder again. At most about 2.5 ms are left to win.
  In return, anything that is forgotten in the check lets a changed policy go unseen.
- **Leave out the checks from outside.** They take 0.4 ms.
- **A faster camp daemon, first program or clean-up.** Each of these takes less than 1 ms.

**Recommendation:** take C first, since it costs nothing.
Take A next, but first time it after a real Go build:
its large saving for the pack `go` is shown only for starts with no build in between.
B is a small decision about the pack `default`. Leave D until there are other reasons for it.

## How it was measured

- Marks in tenter noted the time at the end of each part, in the first program in the tent too, and were written to a file at the end.
  The timing program noted the time right before it started `tenter` and right after it had ended.
- The marks and the trials were thrown away afterward. That they cost little is judged from their number, about 45 for each start, and was not timed.
- Each way ran by turns with the others in the same round, so that a change in the load met them all. A variable chose the cuts.
- Every camp lay in a runtime folder made for this, and no other camp was touched. The projects held only their own `_tenter`.
- Both policies opened the project for writing. `PATH` had nine folders.
- The rounds with full caches used the machine's own home folder. `true` wrote nothing there.
- Before the rounds, each way was tried a few times. Those figures are not used.

## What was not measured

- A quiet machine, and many starts at the same time.
- The saving of A after a Go build.
- A start with the disk's cache empty. The first look at a million names would then take far longer.
- A project with many files of its own. Those are searched in full, with A too.
- The packs `git` and `claude`, and any login.
- A system whose programs are files of their own, and another kernel.
- Memory with F.

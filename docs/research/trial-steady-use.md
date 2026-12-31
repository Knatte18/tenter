# Trial: steady use, large repositories and many camps

Does anything grow, slow down or get stuck when a camp is used steadily, and how is it with a large repository?

```yaml
status:   open
outcome:  open; nothing grew without end, slowed down with time or got stuck, and no commit that was looked up was lost; one small fault, a line about a left bwrap that nobody can act on; the git door took 8 to 12 s with 40 busy tents over 20 worktrees of 50 000 files
date:     2026-12-31
machine:  Ubuntu 26.04 LTS, kernel 7.3.0-1007-oem, 12 processors, 30 GB of memory and 33 GB of swap
tools:    tenter and tenter-proxy built once from commit 03e5544; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1
method:   a small program that started stand-ins for agents in real tents, in throwaway camps, on a machine that was very busy with other work
```

## The answer

**Nothing grew without end, and nothing got stuck.**
One camp ran 20 tents for 20 minutes without a pause, with 1999 starts and some 14 000 requests.
No start was refused, no command, request, build or commit failed, and no tent had to be ended because it hung.
The camp daemon, the door process and the proxy were about as large in minutes 4 to 6 as at the end.

**Nothing slowed down with time.**
A start took 2.5 s in the median in the first two minutes and 3.0 s in the last two.
An `add` took 1.5 and 1.3 s, a request 8 and 5 ms, and a command outside 8 and 6 ms.
In between, the times went up and down with the load of the machine.

**A large repository and a long history work.**
Alone in a repository of 50 000 files and 20 worktrees, a tent started in about a second,
and each git command through the door took 0.2 to 0.35 s.
Alone in a history of 100 000 commits and a `.git` of 2 GB, a tent took 0.2 to 0.24 s for each git command through the door,
much as alone in the large repository.
With 20 tents it took 3.1 to 3.5 s in the median, against 1.2 s for an `add` in case 1,
with 20 tents over 10 worktrees and other work and load,
so an effect of the history with many tents is not ruled out.
**With 40 tents that hardly paused, the git door was slow**: 8 to 12 s in the median for each command, and 26 s at most.
No command failed, and none came near [the limit of 60 s](../design/git.md#the-git-door).

**30 camps at once work**, with some 6 MB of own memory for each camp and its tent.
Ending one, or killing its daemon, made nothing fail in the others.
After one daemon was started again, git commands were slow in all camps for some three seconds;
a second run with four restarts did not show it, so the cause was most likely the machine.

**`git fsck` ended with 0 in all 34 repositories**, and all 5184 commits that were looked up were there,
with the right message and content.
Those of the second run of case 6 and of the comparison of loose and packed objects were not looked up.

### The fault

1. **A line in `faults` says to find and kill a `bwrap`, but not which one** (`B1`, `left-bwrap-line-names-nothing`).
   When 40 tents of the large repository were ended at once, the file got this line three times:

   ```text
   the program that made a git room was killed before it was made: look for a bwrap that was left, and kill it
   ```

   About three minutes later no `bwrap` of the camp was there, and nobody had killed one.
   [The limits](../design/limits.md#commits) say that one can be left and that such a line is written.
   A user with other tents cannot tell which `bwrap` is meant, and could kill a live one.

## The cases

| Case | What was done | What was expected, and from where | What happened |
| --- | --- | --- | --- |
| 1. One camp for 20 minutes | 20 tents over 10 worktrees, without a pause. Each committed, sent three requests, ran a command outside, and at times ran `git status` and `go build`, for 4 to 12 s. Then a new one took its place | Memory is given back, by [the camp daemon](../design/camp.md#the-camp-daemon). All listening for a tent stops when it ends, by the same section | Held. 1999 starts, and [almost no growth after the first minutes](#case-1-twenty-minutes) |
| 2. What is left on the disk | Files counted before, after the last tent, and after `tenter down` | [Where things lie](../design/camp.md#where-things-lie) | Held. [Only the network log grew](#case-2-the-disk) |
| 3. A large repository | 50 000 files, 20 worktrees, and one tent, then 40 | No time is promised but [the 60 s for a git command](../design/git.md#the-git-door) | No command failed, but eight checks of `git restore` did, [by a mistake of the trial](#how-it-was-run). [Slow with 40 busy tents](#case-3-a-large-repository) |
| 4. A long history | 100 000 commits and 2 GB, 20 worktrees, and one tent, then 20 | The same | No failure. [Alone about as fast as in case 3](#case-4-a-long-history) |
| 5. At rest | One minute each with 0, 10 and 40 idle tents | The door process [only waits](../design/doors.md#the-door-process) while nobody calls. Nothing is said of the others | Held, in that it does no work for a call; it woke once a second. [About 10 ms of processor time in a minute](#case-5-at-rest) for the camp, however many tents |
| 6. Many camps | 30 camps with one tent each. One was taken down, and the daemon of another was killed | [Only that camp](../design/camp.md#the-camp-daemon) is touched, and [`tenter camps`](../design/camp.md#every-camp-at-once) says `crashed` | Held. [The others went on](#case-6-many-camps) |
| 7. The commits | `git fsck --full` in each repository, and each commit that was told of looked up, but for those of the second run of case 6 and of the comparison of loose and packed objects | No commit is lost | Held. [All 5184 that were looked up were there](#case-7-the-commits) |

### Case 1: twenty minutes

One in six tents was ended with `TERM` in the midst of its work, 337 in all,
and some 68 had their `tenter run` killed with `KILL`.
The three programs of the camp were looked at every ten seconds. These are the means of twelve looks:

| | First two minutes | Minutes 4 to 6 | Minutes 10 to 12 | Last two minutes | 30 s after the last tent |
| --- | --- | --- | --- | --- | --- |
| **Camp daemon**: own memory | 13.8 MB | 16.5 MB | 18.6 MB | 16.5 MB | 0.9 MB |
| Open files, threads, child processes | 254, 72, 13 | 274, 78, 14 | 276, 78, 15 | 276, 78, 15 | 14, 4, 1 |
| **Door process**: own memory | 6.3 MB | 7.7 MB | 8.0 MB | 8.0 MB | 6.3 MB |
| Open files, threads, child processes | 46, 21, 0 | 50, 23, 0 | 51, 23, 0 | 50, 23, 0 | 10, 3, 0 |
| **Proxy**: own memory | 6.8 MB | 8.2 MB | 8.3 MB | 8.3 MB | 8.3 MB |
| Open files, threads, child processes | 44, 9, 0 | 48, 13, 0 | 48, 14, 0 | 48, 14, 0 | 8, 14, 0 |

- **The first two minutes are lower because the camp was new.**
  From minutes 4 to 6 to the end, the door process grew by 0.3 MB, and the proxy by 0.1 MB and one thread,
  and the daemon's figures went up and down.
- **The door process and the proxy keep the memory that they once needed**, and only the daemon gives it back.
  That is what [the design](../design/camp.md#the-camp-daemon) says of the daemon, and it says nothing of the other two.
- **The child processes** of the daemon are the proxy and what makes the git rooms.
  The door process had none at any look, since the command outside took a few milliseconds.

Times in milliseconds, as median, 95 % and slowest:

| | First two minutes | Last two minutes | All 20 minutes |
| --- | --- | --- | --- |
| Start of a tent | 2542, 8086, 13 079 | 2959, 7981, 10 815 | 2191, 6567, 14 415 |
| `git add`, through the door | 1463, 5118, 12 570 | 1322, 5493, 9307 | 1173, 3943, 19 679 |
| `git commit`, through the door | 1791, 5418, 9465 | 1505, 6822, 11 208 | 1360, 4446, 20 112 |
| A request over `https`, on a new connection | 7.7, 23, 131 | 5.2, 14, 32 | 6.2, 21, 193 |
| `tenter outside` | 8.4, 21, 33 | 5.8, 13, 26 | 7.1, 20, 142 |
| `git status`, in the tent | 15, 29, 219 | 11, 20, 41 | 13, 32, 219 |
| `go build` of a small program | 589, 1427, 2346 | 463, 1404, 2126 | 449, 1189, 6601 |
| A bare `bwrap` outside, as a control | 68, 479, 479 | 85, 233, 233 | 68, 479, 2422 |

- **The slowest part was in the middle.** From minute 8 to 10 a start took 5.5 s in the median and an `add` 2.7 s.
  The bare `bwrap`, which has nothing to do with tenter, took 264 ms then, four times as long as in the whole run.
- **The times are long because the machine was busy and the tents never paused.**
  In [the trial of scale](scale-trial.md#removed-worktrees), 40 tents that hardly paused also had 1.2 s for an `add`.
- **Loose objects do not slow the door down.**
  The run left 21 902 of them, since [git's own clean-up is off](../design/git.md#the-git-door).
  Right after the run, `git gc` seemed to make an `add` three times faster.
  So the same objects were made loose and packed again by turns, four times.
  The medians of an `add` were 188, 220, 175 and 1828 ms with loose objects, and 177, 216, 146 and 1166 with packed ones.
  The machine changed more between the rounds than the objects did.

### Case 2: the disk

| | After `tenter up` | After the last tent | After `tenter down` |
| --- | --- | --- | --- |
| `.tenter` | 2 files, 342 bytes | 7 files, 1.2 MB | 6 files, 1.2 MB |
| `~/.tenter` | 2 files, 66 bytes | 2 files, 66 bytes | 1 file, 2 bytes |
| The folder of the camp in `/run/user` | 12 files, 2.4 kB | 12 files, 2.4 kB | Gone |

- **Nearly all of the 1.2 MB is the network log**, with 9750 lines for 14 313 requests.
  Its counts add up to exactly the requests that the agents sent.
- **Nothing was left by 1999 tents**: no record of a tent, no lock of git, and none of
  [the empty folders that hold missing names](../design/paths.md#protected-folders-that-are-missing).
- For `/tmp`, only the names at its top were compared, before and after; its size and number of files were not counted.
  It got two new folders there meanwhile, both of systemd and neither of tenter.

### Case 3: a large repository

2500 folders with 20 small files each, and 20 worktrees, so about a million files under the camp's folder.
Times in milliseconds, as medians.
The other branch of `git switch` differs in 500 files.

| | Outside | One tent | One tent, `--write .` | 40 tents | 40 tents, `--write .` |
| --- | --- | --- | --- | --- | --- |
| `git status` | 102 | 102 | 85 | 162 | 134 |
| `git add` of one file | 36 | 227 | 209 | 7994 | 8555 |
| `git commit` | 114 | 331 | 349 | 9363 | 9254 |
| `git restore` of one file | 36 | 209 | 180 | 10 205 | 9696 |
| `git switch`, and back | 113, 111 | 325, 329 | 273, 352 | 9474, 11 894 | 9242, 8652 |
| Start of a tent | | 1091 | 782 | 7247 | 4349 |
| End of a tent | | 621 | 50 | | |

- **The starts and ends of one tent** are medians of five tents that did nothing. With 40, ten were started at a time.
- **The end takes 0.6 s when all worktrees are open**,
  since tenter then [looks for new protected names](../design/camp.md#a-tent) in all of them.
  With `--write .` it looks in one.
- **At 40 tents, each paused for one second between its rounds**, and two shared each worktree.
  The columns rest on 13 to 50 commands each, in 40 s. The slowest command took 26.4 s.
- **`--write .` did not make the door faster**, as in [the trial of scale](scale-trial.md#the-time-of-git),
  but 40 tents were ready after 23 s and not 40.
- **How much of the time is the size of the repository cannot be told from this.**
  The load was up to 89, and no small repository ran with 40 tents beside it.
- The camp daemon had 91 MB of own memory at most, and 0.7 MB five seconds after the last tent.
- `tenter up` took 7.7 s here, once, against 0.1 to 0.5 s in the other camps. Why was not looked into.

### Case 4: a long history

100 000 commits of one file of 21 kB each, made with `git fast-import`:
500 000 objects in one pack of 2.2 GB, and 200 files in a checkout.
The other branch is 50 000 commits back, and differs in every file. Times in milliseconds, as medians.

| | Outside | One tent | 20 tents |
| --- | --- | --- | --- |
| `git status` | 19 | 17 | 23 |
| `git log -20` | 4 | 5 | 6 |
| `git add` | 19 | 204 | 3148 |
| `git commit` | 23 | 238 | 3481 |
| `git restore` of one file | 18 | 236 | 3246 |
| `git switch`, and back | 34, 32 | 228, 209 | 3206, 3096 |

- **Alone, a tent was about as fast as in the large repository of case 3**:
  0.2 to 0.24 s for each git command through the door, against 0.2 to 0.35 s there.
- **20 tents took 3.1 to 3.5 s in the median**, against 1.2 s for an `add` in case 1 with 20 tents over 10 worktrees.
  The work and the load differed, so an effect of the history with many tents is not ruled out.
- **One tent started in 3.8 s, once**, and ten at a time took 6.6 s in the median. The load was 65 to 82.
- The camp daemon had 25 MB of own memory with 20 tents.

### Case 5: at rest

One camp with a command outside and one address, and tents that only slept. One minute each:

| | 0 tents | 10 | 40 |
| --- | --- | --- | --- |
| Camp daemon: processor time, wake-ups, own memory | 2.0 ms, 60, 0.2 MB | 2.0 ms, 60, 2.2 MB | 1.8 ms, 60, 8.1 MB |
| Door process | 1.9 ms, 60, 0.2 MB | 1.9 ms, 60, 1.8 MB | 1.9 ms, 60, 6.1 MB |
| Proxy | 6.1 ms, 280, 1.2 MB | 5.6 ms, 313, 2.1 MB | 6.2 ms, 308, 3.1 MB |
| All tents with their `tenter run` | | 0, 0, 23 MB | 0, 0, 93 MB |

- **An idle tent costs no processor time**, and the camp wakes up about seven times a second, however many tents it has.
- **The door process woke once a second while nobody called**, and used 1.9 ms of processor time in a minute.
  That it only waits holds in the sense that it does no work for a call.
- Wake-ups are the times that a thread gave up the processor to wait, from the kernel's own count.
  A tent that woke up ten times a second was measured in the same way, to see that such a tent does not show 0.
- A tent with its `tenter run` is five processes, and has 2.3 MB of own memory together.

### Case 6: many camps

| What was looked at | What happened |
| --- | --- |
| `tenter up` of 30 camps, one after another | 0.2 s in the median, 0.5 s at most |
| Own memory of all 30 camps with their tents, at work | 176 MB, and 193 MB in the second run |
| `tenter camps`, ten times | 3.3 ms in the median with 2 camps, and 3.5 ms with 32 |
| `tenter down` of one camp | All programs of the other 29 lived, and all 29 tents committed in the next four seconds |
| `KILL` to the daemon of another | Its tent was told to have someone run `tenter up`. The other 28 committed on |
| `tenter up` for that camp | Its tent committed again, without being started anew |

**After that `tenter up`, git commands were slow in all camps for some three seconds**,
up to 3.7 s against 1.1 s in the median.
Only 19 of the 29 tents finished one in the four seconds that were watched.
The case was therefore run once more, with four such restarts, and commits went on in every second after each.
They were sometimes slower and sometimes faster than before the restart, so the cause was most likely the machine.

### Case 7: the commits

| Repository | Commits that agents were told of | Missing or wrong |
| --- | --- | --- |
| Steady use | 4831 | 0 |
| Large repository | 143 | 0 |
| Long history | 78 | 0 |
| 30 camps | 132 in the first run | 0 |

- **The 34 repositories** are these 33 and that of case 5, in which no commit was made by an agent.
  The second run of case 6 used the repositories of the 30 camps again,
  and the comparison of loose and packed objects that of the steady use, so `git fsck` checked theirs too.
- **`git fsck --full` ended with 0 in each**, and named only objects that nothing refers to, as cut-off commands leave.
- In the steady use, the history also had five commits that no agent was told of, and none twice.
  Agents that are ended in the midst of a commit leave such ones.
- One commit first looked wrong.
  The seven signs of its hash that `git commit` prints had also become those of another object since.
  By its full hash it was right.
- The commits of the second run of case 6 were not looked up,
  and neither were those of the comparison of loose and packed objects.

## How it was run

| Part | Took | Load average over one minute | Least memory available |
| --- | --- | --- | --- |
| Case 1 and 2, with short comparisons before and after | 21 min 29 s | 40 to 85 | 12.5 GB |
| Loose and packed objects | 1 min 44 s | 31 to 51 | 13.7 GB |
| Case 3 | 3 min 26 s | 36 to 89 | 13.7 GB |
| Case 4 | 1 min 15 s | 65 to 82 | 14.8 GB |
| Case 5 | 3 min 33 s | 25 to 51 | 13.9 GB |
| Case 6, twice | 28 and 56 s | 41 to 48 | 14.2 GB |

- **A try of case 1 for 30 seconds went before**, in the same camp folder, which was then made anew. It is in no figure.
  It filled the build cache of Go.
- **The proxy** of case 1 was the ordinary one with another first function,
  as in [the trial of scale](scale-trial.md#how-it-was-run), which leads three made-up names to a server of the trial.
  The other cases had the ordinary `tenter-proxy`.
- **The requests** were one over `https`, one over plain `http` and one to an address with `via`, each on a new connection.
- **The policy** opened the camp's folder for writing, closed `.env`,
  and listed `add`, `commit`, `restore` and `switch` under `git`.
- **What else ran:** a desktop, a browser, coding agents, other trials of tenter,
  and builds and tests of other work.
  Their share of the load was not measured. The times are therefore much longer than on a quiet machine.
- **Eight checks of `git restore` in case 3 failed by a mistake of the trial.**
  A tent that was ended between its change of a file and the `git restore` left the change for the next tent,
  which took it for the original. That is worked out from when they came, each in the first round of a tent.

**Nothing of the trial is left.** After the last part, no process had the trial's folder in its command line,
no process had a mount from it, no socket had it in its path, and no camp in the runtime folder covered it.
The whole folder of the trial, with its home folder, was then removed.

## What was not tried

- **Hours or days of use.** All runs together had at most 45 minutes, and the camp daemon of case 1 lived for 21.
- **Long answers and kept connections**, a login that is renewed, and a real server on the internet:
  the question did not name them.
- **40 tents in a small repository under the same load**, which would show what the size of the large one costs,
  and **40 tents in the long history**, where 20 were run:
  the cases did not ask for them, and all runs together had at most 45 minutes.
- **A short history with 20 tents under the same load**, which would show what the long one costs:
  the cases did not ask for it.
- **The size and number of files under `/tmp`**: the trial's program compared only the names at its top.
- **Looking up the commits of the second run of case 6 and of the comparison of loose and packed objects**:
  the check at the end did not read what these two runs had noted.
- **A single large file, and a repository with many branches or submodules:** the question did not name them.
- **A quiet machine**: the machine was shared, and the trial was not to wait for a quiet one.
- **A disk whose files are not in memory, and another kernel:**
  the trial changed no setting of the machine, and had only this one.
- **A real agent and a call to a model**, which the trial was not to use.
- **Whether a `bwrap` was there right after the line in `faults` was written**: the line was read only later.

## An idea

The door process and the proxy could give freed memory back as the camp daemon does.
Here that is 6 and 8 MB for a camp that had 20 tents.

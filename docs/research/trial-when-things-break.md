# What is lost when something breaks at a bad moment

```yaml
status:   open
outcome:  open; no work was lost, and eleven faults wait to be mended
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB of memory
tools:    tenter and tenter-proxy built once from commit 220f607 (tenter v1.7.0-13-g220f607),
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0
method:   nine cases by scripts, each in a camp of its own with four live tents that commit, ask for an address
          and run a command outside in a loop
```

**Nothing that an agent was told had succeeded was lost, in any case.
After every crash by a signal of the camp daemon, the door process or the proxy,
one `tenter up` brought all four tents back, without a question and in 0.06 to 0.4 seconds.**

- **What breaks says so, with a few exceptions.** Agents and users are told what failed, and mostly what to do.
- **One thing is left open.** A tent whose `bwrap` is killed in its first milliseconds goes on,
  and when its `tenter run` is killed too, the agent works on in a tent that no command knows ([fault 1](#the-faults)).
- **One `tenter up` is not always enough.**
  A tent whose record is gone must be started again, which is [known](../design/limits.md#other),
  and so must a live tent whose worktree was removed and made again.
  The live tents of a renamed project folder work again only when the folder has its old name back.
  A `last-proposal` that is empty, cut or a folder must be removed by hand
  ([faults 3 and 8](#the-faults)).
  `.tenter`, its `packs` folder and a record in it without read rights must get them back.
- **Ten commands at a time do no harm**, in any mix of `tenter up`, `tenter down` and `tenter run`.

## The faults

The handle is that of the entry with the shortest way to show the fault and what the mending must do.
One entry can hold several faults.

| | Entry | Fault | What it costs |
| --- | --- | --- | --- |
| 1 | T27 | A tent goes on after its `bwrap` is killed right at the start. After `KILL` to its `tenter run` it works on, and neither `tenter list` nor `tenter down` finds it | An agent that nobody sees can write in the open folders. It has no network, commits or commands outside |
| 2 | T27 | The end of a tent whose record is gone does not name new protected names and links, and does not say that it could not look | A new `.vscode` goes unnoticed |
| 3 | T28 | An empty or cut `last-proposal` makes every `tenter ask` fail, and nobody outside is told | No agent can ask until the file is removed by hand |
| 4 | T25 | The first line after a cut line in the network log is joined to it | One request is missing from the log |
| 5 | T26 | A git room that was killed gives `the room ended before git was started: Broken pipe (os error 32)` | The agent is not told that git did nothing and that it can try again |
| 6 | T29 | A failed proxy gives 1252 bytes of Go's trace on one line, or a text that ends with a colon | The message is hard to act on |
| 7 | T29 | `INT` to the camp daemon can leave a `bwrap`, and `limits.md` names only `KILL` | A process that does nothing stays until it is killed |
| 8 | T28 | A folder in place of a record gives `invalid input parameter` | Except from `tenter approve`, the user is not told to remove it |
| 9 | T27 | `tenter run` says to run the command again when `bwrap` can never work, as with `HOME=/dev/null` | The user gets the same answer again |
| 10 | T29 | `tenter run` waits without a word while the camp daemon or the door process is stopped, and `tenter camps` says `running` | The user does not learn that `tenter up` helps |
| 11 | T29 | A camp daemon limited to 64 MB of address space ended without a line in `faults`, though `camp.md` says that it writes why it ended | The user sees only that the camp crashed |

## Case 1: `KILL`

Each program was hit at 20 moments: five each in the start of a tent, a commit, a command outside and the end of a tent.

| Hit | Expected | What happened |
| --- | --- | --- |
| `tenter run` | The tent ends, the others go on, and [empty folders](../design/limits.md#other) or a [`bwrap`](../design/limits.md#commits) can be left | 17 hits; at three moments the tent had already ended. The others went on. One `bwrap` was left, by a hit at 70 ms. The next tent removed the held folders and the record |
| All four `tenter run` at once | The same | 36 empty folders and four records were left. The next tent removed them all |
| Camp daemon | [The camp has crashed](../design/camp.md#the-camp-daemon), and `tenter up` starts it again | 20 hits. The tents lost git and network, and kept their commands outside. `tenter up` took 90 to 393 ms. A `bwrap` was left twice, which is known |
| Door process | [Only commands outside are refused](../design/doors.md) | 20 hits, as expected. A command under way was cut off with a clear message. `tenter up` took 62 to 234 ms and left the daemon alone. Nothing was left |
| Proxy | [The daemon ends too, and writes why](../design/camp.md#the-camp-daemon) | 20 hits, each with a line in `faults` (fault 6). `tenter up` took 66 to 240 ms. Nothing was left |
| `bwrap` | The tent, or the git room, ends | 18 hits. A room was mostly made again unnoticed (fault 5). A tent hit in a command outside or at its end ended. One hit at the start mostly went on (fault 1) |

But for the three `bwrap` in the table, no process, lock, mount or record was left after `tenter up` and one more tent.
The script ended those three with `KILL` once it had counted them.
After `tenter down`, nothing was left in these rounds.
In another round of `KILL` to `bwrap` at the start, three tents of [fault 1](#the-faults) were still at work
after `tenter down` had said that the camp was stopped.
The agents were told of 2475 commits, and all of them are in the repositories. `git fsck` found no fault.
What a commit or a request answered while the daemon was gone, or after the proxy was hit, is not reported here.

## Case 2: `TERM`, `HUP`, `INT`, and `STOP` with `CONT`

One moment in each of the four phases.

| Hit | Expected | What happened |
| --- | --- | --- |
| `tenter run` | It passes the signal on, and [the run ends with 128 and its number](../design/camp.md#a-tent) | At the start 125, with `the program was not started, since a signal came first`. Later 143, 129 and 130. New protected names were still named. After `STOP` and `CONT` it went on |
| Camp daemon | `TERM` ends it in good order. The others are not described | All three ended it, and one `tenter up` brought everything back. `INT` left a `bwrap` at two of four moments (fault 7). While it was stopped, all tents hung (fault 10), and `CONT` mended that |
| Door process | As for the daemon | All three ended it, and one `tenter up` brought it back. While it was stopped, calls hung, and `CONT` mended that |
| Proxy | [When it ends, the daemon ends too](../design/camp.md#the-camp-daemon). `TERM` to it is not described | `TERM` did nothing. `HUP` and `INT` ended it and the daemon, with a line in `faults`, and one `tenter up` helped. What `STOP` with `CONT` did [is not reported](#not-tried) |
| `bwrap` | The tent ends | At the start the tent went on, as in fault 1. In a commit no harm was done. In a command outside the run ended with 143, 129 and 130. What `STOP` with `CONT` did [is not reported](#not-tried) |
| `tenter up` while the daemon, the proxy or the door process is stopped | [It is killed after ten seconds](../design/camp.md#the-camp-daemon) | It took 0.4, 8.3 and 0.3 s, and all four tents worked |
| `tenter down --yes` while the daemon and a `tenter run` are stopped | The tents and the camp end | It took 0.4 s, and nothing was left |

## Case 3: the disk is full

The project, `HOME` and `.tenter` lay on a `tmpfs` of 24 MB. It was filled until the number of KB in the table was left.

| What was done | Expected | What happened |
| --- | --- | --- |
| `git add` and `git commit`, 0 to 128 KB left | [Git can stop halfway](../design/limits.md#commits) | 128 with git's own `No space left on device`. The index was as before and no lock was left. The same command worked once there was space, without a `tenter up` |
| `tenter run` with a changed policy, 0 to 8 KB left | Not described | 125 with the file that could not be written. The copy of the last policy was unharmed, and the changed lines were shown again the next time |
| `tenter run` with the same policy, also in a new checkout, 0 KB left | Not described | It worked |
| Log lines, 0 KB left | [The counts can be lost](../design/limits.md#other) | All 60 lines were written whole. A line that the disk refuses [was not brought about](#not-tried) |
| The runtime folder is full | Not described | `tenter run` ended with 125 and named the folder, and commits failed with the reason. All worked once there was space. Empty files named `.new` stayed in `commands` until the next `tenter up` |
| `tenter up` after a crash, 0 to 48 KB left | One `tenter up` helps | It worked |
| `tenter up` with a missing pack, or for a new camp | Not described | 125 with the file that could not be written, or a warning that a yes may be asked for again. The next `tenter up` with space mended it |

## Case 4: damaged files

Each file under `.tenter` and `~/.tenter` was made empty, cut in half, given no rights, opened to all, removed,
and replaced by a folder.
Another version was tried for `agreed-logins` and proposals, the only ones that hold a version.
First the camp was live. Then all its processes were killed and the runtime folder was removed, as after a reboot.

| File | Expected | What happened |
| --- | --- | --- |
| `agreed-logins`, and its checksum in `~/.tenter` | After a reboot [`tenter up` asks again](../design/network.md#settling-a-login) and never counts a damaged file as a yes | As expected for every kind of damage but a folder, with the reason except when a file was gone. A live camp did not notice. With other rights that still let it be read, the yes counted. `tenter down` took back the yes also when the file was damaged. With a folder in its place, `tenter up` asked again and said `invalid input parameter`, and each later `tenter up` warned again (fault 8) |
| `last` | [The changed lines are shown](../design/camp.md) | Empty, cut or gone: all lines of the file counted as new. Without read rights: every `tenter run` ended with 125 and the path, until the rights were given back |
| `proposals` | `tenter approve` names a bad one | It did, and said to remove the file, also for a folder, where the fault that it named was `invalid input parameter` (fault 8) |
| `last-proposal` | Not described | Gone: it went on from the highest waiting number. Empty or cut: fault 3. With a folder in its place, every `tenter ask` failed until it was removed (fault 8) |
| Network log | [`tenter log` leaves out what it cannot read](../design/network.md#the-log) | It named the file and the reason. After a cut line: fault 4 |
| `packs`, `faults`, `.gitignore` | Not described | No harm. A `packs` folder without rights stopped `tenter up`, which said how to give them back |
| The whole `.tenter` or `~/.tenter` | It is made anew, and the yes is asked for again | Gone: as expected. Without rights on `.tenter`: 125 with the path, until they were given back |

The four live tents worked through all of it.

## Case 5: something is missing or wrong

| What was wrong | Expected | What happened |
| --- | --- | --- |
| `bwrap` gone | A clear refusal | `install the package bubblewrap`. Live tents lost only git, and worked again by themselves once it was back |
| `bwrap` broken | A clear refusal | 125 (fault 9), and the same for live tents |
| `git` gone or broken | A clear refusal | Commits failed with `git cannot be started in the tent`, and worked again by themselves. `tenter run` and `tenter up` did not mention it |
| `HOME` unset, empty or not a full path | A clear refusal | `HOME must hold a full path` |
| `HOME` that does not exist or cannot be written | Not described | It worked, and `tenter up` warned that a yes may be asked for again. Commands outside failed in the trial until a `tenter up` with the right `HOME`, since the trial's own program writes there |
| `HOME` that is no folder, such as `/dev/null` | Not described | `tenter run` ended with 125 and `Can't mkdir /dev/null: Not a directory`, with the advice to run the command again (fault 9) |
| `XDG_RUNTIME_DIR` unset, empty or wrong | Tenter does not read it | No difference |
| Runtime folder emptied while tents live | [The tents are known to no command](../design/limits.md#other), and the camp daemon ends | As described, and `faults` said why. `tenter up` started a new camp without a question, but did not reach the four tents, and `tenter down` did not end them. They ended with their own `tenter run` (fault 2) |
| Project on a read-only mount | A clear refusal | `Read-only file system` with the path. A camp started before could be started, but gave no new tent |
| Project without write rights | [A start is refused](../design/limits.md#other) | The message named the folder and the `chmod` that helps |
| Project on `tmpfs` | It works | It did, in case 3 |

## Case 6: low limits

Each limit was set with `prlimit` for one command of the trial and what it starts.

| Limit | Expected | What happened |
| --- | --- | --- |
| 16 to 64 open files | A refusal that names the limit | `the tent needs more open files than it can have, and the hard limit is 64`. The old daemon went on |
| 256 open files | Not described | `tenter up` warned how many eight busy tents can need. 16 commits, 16 requests and 16 commands outside at once all went through |
| 3, 12 and 40 processes more than there were | [The daemon is under the limits of `tenter up`](../design/limits.md#other) | With 3, `tenter run` and `tenter up` were refused. With 12 and 40, `tenter up` went through, and later commits and some commands outside failed with `Resource temporarily unavailable`. One `tenter up` without the limit mended it |
| 64 MB of address space, and of data, for `tenter up` | A refusal | The proxy did not start (fault 6). The old daemon and the four tents went on |
| 64 MB of address space for a daemon that runs, with 48 calls at once | The daemon crashes and says why | It ended without a word (fault 11). This was run once, and the cause of the end was not looked into. Of the 16 commits, 2 went through, one was told `Resource temporarily unavailable`, and the rest got no answer. One `tenter up` brought all four tents back |

## Case 7: changes outside while tents live

| Change | Expected | What happened |
| --- | --- | --- |
| Policy replaced | [New tents get the new one](../design/camp.md) | As expected, with the changed lines |
| Policy emptied, policy deleted, `_tenter` removed | A clear refusal | `tenter run` and `tenter up` said what is missing. Live tents, `tenter list` and `tenter down` worked |
| `.git` of a worktree and a closed `.env` replaced | [The lock or the closing is gone](../design/limits.md#other) for the new file | The tents worked. Whether the agent could change the new files was not tried, since that is known |
| `git gc --prune=now` | No harm | No harm |
| `git clean -fd` in a worktree | [The empty folders lose their lock](../design/limits.md#what-runs-outside-later) | They were removed, and the next tent that started made them again |
| A switch of branch and back | The agent commits on the branch that is checked out | As expected |
| Project folder renamed | Not described | Git and commands outside failed in the live tents, with the path. The new path needed a `tenter up` and a new yes. When the folder got its old name back, all four tents worked again by themselves |
| A worktree with a live tent removed and made again | Not described | Git removed it without a warning. The tent kept the removed folder, and its commits failed with `Unable to read current working directory`, also when the worktree was there again. A new tent worked. `tenter list` showed the old one as before |

## Case 8: ten commands at a time

Five of each kind, or ten of one, were started at once beside the four tents.

| Mix | What happened |
| --- | --- |
| Ten `tenter up` | All ended with 0. One daemon was left, and the four tents worked |
| Ten `tenter run` | All ended with 0 |
| `tenter up` and `tenter run` | All ended with 0, and no run was refused while the daemon was replaced |
| Ten `tenter down` | All ended with 0. Nothing was left |
| `tenter up` and `tenter down` | The five `tenter down` ended with 0, and the five `tenter up` with 125 and `is stopping: run tenter down to finish that, and then tenter up`. Nothing was left |
| `tenter down` and `tenter run` | The same, with the five `tenter run` refused |

This is as [camp.md](../design/camp.md#the-camp) says: a camp that is stopping takes no new tent, and cannot be started.
After each mix, one `tenter up` and a new tent worked.

## Case 9: the clock of a login

The logins were made up, and their addresses end in `.invalid`, so that no key could be sent.
The code `502` below means that the key was taken as good and the address was not found.

| End of the key | Expected from [network.md](../design/network.md#renewing-a-login) | What happened |
| --- | --- | --- |
| Tomorrow, the year 2286, the year 9999 | Sent on | `502` |
| An hour ago, in seconds and in milliseconds, no `renew` | `401` | `401`, with `someone must log in outside the tent` |
| 0, -1, a number beyond 64 bits, a word, `null`, a date without a zone | It counts as passed | `401`, with `has no end of the key that can be read` |
| An hour ago, and `renew` writes tomorrow or the year 2286 | The request waits, and is sent on | `502` |
| An hour ago, and `renew` writes nothing, writes an end in the past, or takes 40 s | `503` after 30 s | `503` after 30 s. `faults` named the first two |
| An hour ago, and `renew` writes half a file | `503` | `503` after 1 s, and a line in `faults` |
| In two minutes | Sent on, and renewed meanwhile | `502`, and `renew` ran once |

Once the file was put right by hand, the next request was sent on.
The `renew` that took 40 s lived on after `tenter down`, as [camp.md](../design/camp.md) says.

## How it was run

- **Each part had namespaces of its own** for users, processes and mounts,
  with an empty `tmpfs` over the user's runtime folder.
  No camp, mark or process of anyone else could be seen or reached from there,
  and the kernel ended all that was left when the part was over.
- Everything lay under `target/trial`, with a `HOME` for each part. `TMUX` was not among the variables.
- The four tents each made a commit, asked for an address that the policy refuses, and ran a command outside,
  once or twice a second.
  Afterwards every commit and note that they were told of was looked for.
- The available memory was read every second. The least was 13.0 GB.
- **The parts took about 12 minutes together**, with up to four beside each other.
  At most 20 tents lived at a time, but for case 8:
  there the ten runs made it 24 for less than a second, since the parts of case 7 ran beside it.
- **The machine was not quiet.** Other trials, a desktop and several agents ran all the time.

| Case | Load average over one minute | Runs |
| --- | --- | --- |
| 1 | 15 to 39 | 1, and one more of `bwrap` at the start |
| 2 | 8 to 54 | 1, and one more with `INT`, which the first run's shell had told its programs to ignore |
| 3 | 13 to 35 | 2 for commits and starts, since a script failed in the first |
| 4 and 5 | 13 to 17 | 1 |
| 6 | 13 | 1 |
| 7 and 8 | 10 to 11 | 1 |
| 9 | 9 to 10 | 1 |
| Faults 1 to 4, 6 and 8 by themselves | 8 to 19 | 1 to 3 |

Under a load of 54, three parts of case 2 were ended after 100 s.
The moments they did not reach were run later, but for the one below.

**Nothing of the trial is left.**
After each `tenter down`, the processes, the runtime folder, the locks of git and the held folders
were listed from inside the namespaces.
Tenter's own empty `lock` was there, in case 9 the slow `renew` and the locks of the logins,
and these of fault 1: one `bwrap`, and the three tents of [case 1](#case-1-kill) that were still at work.
The one `bwrap` went with its namespace, which [ends all that is in it](#how-it-was-run).
At the end, no process outside had a path of the trial in its command line, no mount led there,
the user's runtime folder held nothing of it, and `target/trial` was removed.

## An idea

- `tenter camps` could look for tents whose record is gone, and name the `tenter run` that ends each of them.

## Not tried

- **`STOP` to `bwrap` at the end of a tent**, and five moments of `KILL` at the end, for `tenter run` and `bwrap`:
  the tent had ended before the signal came.
- **What `STOP` with `CONT` did to the proxy, and to `bwrap` at the start, in a commit and in a command outside.**
  No result of it is reported here.
- **A log line that the disk refuses.** The lines still fitted when no space was left for other files.
- **A limit on the memory in use.** It takes a control group, which the trial could not make,
  so limits on address space and data stood in for it.
- A real reboot, a logout, a power cut, and a kill by the kernel for lack of memory:
  the machine is shared, and each of these can end the work of others on it.
- A full disk with an ordinary file system, such as `ext4`:
  its mount takes `sudo`, which the trial did not use.
- Five minutes of a `renew` that does not help, after which the code should be `401`:
  the case on the clock of a login did not ask for it.
- Damage to the records in the runtime folder one by one:
  the case on damaged files names only `.tenter` and `~/.tenter`.
  Only a tent's record, its `list` and the whole folder were removed.
- `Ctrl-C` in a terminal, and a program in the tent that uses one:
  the case on signals sends them to tenter's own programs, not from a terminal.
- `KILL` to the small process that runs a `renew`, and to `tenter up` and `tenter down` themselves:
  the case on `KILL` does not name them.
- A real login, and an agent that reads the messages and acts on them:
  the trial was allowed no real login and no call to a model.

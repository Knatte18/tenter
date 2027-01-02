# The update from v1.7.0, and what was left to try by hand, before v1.8.0

```yaml
status:   open
outcome:  open; v1.8.0 can be tagged at the tried commit
date:     2027-01-02
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 30 GB of memory, busy with other work
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit b160e54 (new) and from the tag v1.7.0 (8383ae7),
          and for the times of the git door from 19cb99b and its parent b275dde;
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0, curl 8.18.0
method:   real tents in throwaway camps, driven by shell scripts, against a server of the trial on the same machine
```

**`v1.8.0` can be tagged at commit `b160e54`. Nothing that was tried stands in the way.**

- **Tents of `v1.7.0` live through `tenter up`**, and then write, reach their address and commit as before.
  The open address was tried only with a proxy [changed for the trial](#how-it-was-run).
- **All six things left to try by hand went as expected.**
- **The git door is faster with one closed folder**: about 10 ms less for each command on the quieter run, in 122 of 130 pairs.

[One small fault](#the-fault) was found, in the docs.

## Each item

| Item | How it went | Runs | Load average over one minute, before and after |
| --- | --- | --- | --- |
| 1. Tents of `v1.7.0` during an update | As expected. Git is refused from the install until `tenter up`: [the fault](#the-fault) | 3 whole, 1 cut short | 34.0 to 36.9, 36.9 to 38.5, 15.3 to 14.1; the cut one 23.4 to 23.6 |
| 1. A new tent beside them | As expected | the same | the same |
| 1. A tent of `v1.7.0` that is started again | As expected: it gets the held folders and the lock on the set-apart git folder | the same | the same |
| 2.1 The third column of `tenter log --refused` | As expected | 2 | 57.0 to 59.9, 23.4 to 23.4 |
| 2.2 The link in the first policy | As expected, by the repository's own files | 2 | the same |
| 2.3 `curl` without `--cacert` at an address with `trust` | As expected | 1 | 23.4 to 23.4 |
| 2.4 300 requests on one connection with `via` | As expected: no wait of 40 ms is left | 2 of each version | 56.4 to 59.9, 14.5 to 23.2 |
| 2.5 A crash in a tent | As expected: the core file is `none` | 2 | 57.0 to 59.9, 23.4 to 23.4 |
| 2.6 Two mistakes made on purpose | As expected: a test fails for each | 1 of each | not read |
| 3. The git door with one closed folder | Faster | 2 | 36.3 to 34.0, 19.0 to 14.1 |

## The fault

**The docs do not say that git stops in live tents between the install and `tenter up`.**
Once both files were replaced, `git add` and `git commit` in a tent of `v1.7.0` ended with 128 and this, until `tenter up` was run:

```text
tenter: error: the git doorman could not run git: tenter was replaced since the camp was started: someone outside the tent must run tenter up
```

- Nothing is lost, the text says what to do, and the same command works after `tenter up`. The network goes on meanwhile.
- It is not new: the daemon of `v1.7.0` refuses, and [the trial of the update from `v1.5.0`](trial-update-from-v1-5.md) met the same.
  The code of `b160e54` has the same text, so the next update will do it too.
- [camp.md](../design/camp.md#the-camp-daemon) says only that `tenter run` can be refused until then, and `README.md` says nothing of it.
- [The trial of the update from `v1.7.0`](trial-update-from-v1-7.md#the-cases) says that commits worked in that time.
  They did not in any run here, where each file was moved into the place of the old one.

To show it again: start a camp whose policy has the pack `git`, and a tent in it, with `v1.7.0`,
move the new `tenter` into the place of the old one, and run `git add` in the tent.

An idea: one sentence in `camp.md`, and one in the release notes: run `tenter up` right after the install.

## Part 1: the update

A camp of `v1.7.0` had four live tents, each in a repository of its own.
Its project also had a checkout made with `git init --separate-git-dir`, whose git folder lay in a folder open for writing.
Both files were then replaced, and `tenter up` was run with the new version.

"Works" means that the tent wrote a file, got `200` from the address that is open and `403` for one that is not listed,
and that `git add` and `git commit` ended with 0. The file, the new commit and a clean `git status` of that file were seen from outside.

| When | A tent of `v1.7.0` | A new tent |
| --- | --- | --- |
| Before the update | Works, all four | |
| Both new files, before `tenter up` | The file and the network work, and git is refused | Not tried |
| After `tenter up` | Works, all four | Works, also in the same repository as a live old one |
| After one more `tenter up` | Works | Works |

- **Commits during the update.** One tent made commits in a row from before the install until after `tenter up`.
  10 commits ended with 0, and `git log` had those 10. Three commands were refused with the text above.
  A last `git add` and `git commit` took the files of those three.
- **The locks.** `.git/hooks` was locked and `.env` closed in every tent, each time it was tried.

| Tried in the tent | An old tent, before and after `tenter up` | A new tent, and an old one started again |
| --- | --- | --- |
| Make `.idea`, which is missing, with a file in it | Succeeds | Refused: an empty, locked folder holds the place |
| Write a hook in the set-apart git folder | Succeeds | Refused |
| Change the settings of that git folder | Succeeds | Refused |

- The new tents say at their start that the set-apart git folder is locked and that the git door takes no command there.
  `tenter up` does not say that the old tents lack these locks.
- At the end, `git fsck` found no fault in the five repositories, no lock file was left,
  and `tenter down` left none of the empty folders that hold protected names.

## Part 2: what was left to try by hand

**2.1 The third column of `tenter log --refused`**

| Address | What was done | Expected | Seen under `OPENED BY` |
| --- | --- | --- | --- |
| `port.trial.example:8443` | Asked for without a line | The line, with the port | `network: ['port.trial.example:8443']` |
| `later.trial.example` | The same | The line | `network: [later.trial.example]` |
| `later.trial.example` | Asked for again once the policy had that line. The name leads to `127.0.0.1` | No line, since none opens it | `-`, and both reasons under `RESULT` |
| A name of 199 characters | Asked for without a line | The line | The line, with the whole name |
| Names of 200 and 237 characters | The same | No line, since the log cuts an address at 200 | `-` for both |

The lines for the port and for the name of 199 characters were put in the policy, without the quotes,
and the proxy then let a new tent through to both.

**2.2 The link in the policy that `tenter init` makes** is `https://github.com/Knatte18/tenter/blob/main/docs/design/packs.md`.
It was expected to lead to an existing place.
The address of the repository is the one that the clone was made from, and `docs/design/packs.md` is there on `main`, with every key explained.
The page was not asked for over the network, since the trial sent nothing outside.

**2.3 `curl` at an address with `trust`.** The entry named the variable `TRIAL_CERTS`.

| Command | Expected | Seen | What `tenter log` says |
| --- | --- | --- | --- |
| `curl` without `--cacert` | It refuses the camp's certificate, and the log has a line | Exit code 60, `unable to get local issuer certificate` | `refused, the connection ended before any request` |
| The same with `--cacert "$TRIAL_CERTS"` | The answer | `ok`, exit code 0 | `let through (GET /v1/run)` |

**2.4 300 requests on one kept connection to an address with `via`.**
One `curl` made them, three times in each run, and gave the time of each. It made one connection each time, and every answer was `200`.
The server sends the headers and the body apart. Both versions ran at the same time.
For `v1.7.0`, the slow requests were counted in the last round of the first run and in all rounds of the second:
the script of the first run did not count them, and each round wrote over the times of the one before.
The zero for `b160e54` in that run rests on the slowest request of each round, which took under 20 ms.
The ranges cover both runs, whose load was 56.4 to 59.9 in the first and 14.5 to 23.2 in the second.

| Version | Median of a round, ms | All 300 requests, ms | Requests of 35 ms or more |
| --- | --- | --- | --- |
| `v1.7.0` | 3.9 to 41.9 | 4922 to 7506 | 91, 160, 122 and 103 of 300 |
| `b160e54` | 1.3 to 3.0 | 435 to 1174 | 0 of 300, in all six rounds |

**2.5 A crash in a tent.** A shell in the tent ended itself with `ABRT`.
`coredumpctl list` was expected to show it with the core file `none`, and did, both times.
The shell in the tent still prints `Aborted (core dumped)`, though nothing was stored.
The same crash outside a tent was not made, since its core file would have stayed on the machine.

**2.6 The two mistakes** are those that the change description of `6f17dcf` names.
Each was made alone and taken back. Both tests pass on the unchanged code.

| Mistake | The test that was run | What it said |
| --- | --- | --- |
| `100.64.0.0/10` left out of the refused ranges | `TestAddressesAreJudgedBeforeTheyAreReached` | Fails for `100.64.0.0` alone: the answer is 200 and not 403, and the proxy connected to it |
| A folder in the `PATH` of `renew` is kept though a tent can write one of its files | `takes_folders_that_lead_to_an_agent_out_of_the_search_path` | Fails: that folder is still in the `PATH` |

## Part 3: the git door with one closed folder

The repository had 200 small files and 30 worktrees in one folder with nothing else in it.
Five tents of each version were alive, each in a worktree of its own, in two camps with a copy of the repository each.
The commands ran one at a time: a tent of one version, one of the other, then a bare `bwrap` that ran `true`.
Which version came first changed from pair to pair.
There were 13 rounds of five pairs for each command, after one round that is not counted.
The times are in milliseconds, taken by the shell in the tent from right before git until it had ended.

**The first run. Load 30.3 to 34.4 during the rounds.**

| Command | `b275dde`, before: median (middle half) | `19cb99b`, after | Pairs where the new one was faster | Median gain in a pair | Bare `bwrap` |
| --- | --- | --- | --- | --- | --- |
| `git add` | 157.8 (93.8 to 203.9) | 129.0 (83.2 to 168.6) | 54 of 65 | 20.2 | 15.3 |
| `git commit` | 168.0 (107.1 to 218.0) | 143.6 (90.8 to 183.7) | 53 of 65 | 21.7 | 15.2 |

**The second run. Load 14.1 to 17.8 during the rounds.**

| Command | `b275dde`, before: median (middle half) | `19cb99b`, after | Pairs where the new one was faster | Median gain in a pair | Bare `bwrap` |
| --- | --- | --- | --- | --- | --- |
| `git add` | 67.8 (64.3 to 72.1) | 57.8 (53.5 to 62.3) | 60 of 65 | 10.7 | 5.9 |
| `git commit` | 74.6 (70.4 to 77.7) | 63.3 (60.8 to 68.8) | 62 of 65 | 9.7 | 6.0 |

- **Both commands take about 15 % less time** at the lower load. At the higher one they take 15 to 18 % less.
- **The new rooms have fewer mounts.** Before the rounds of the second run, the mounts of git were read over and over.
  The most that were seen were 74 with the old version and 50 with the new.
  The machine itself has 50, which git may have shown before its room was made, so the new room has 50 or fewer.
- No command failed, and each branch had the right number of commits afterwards.

## How it was run

- **Each version was built** with the commands of `README.md`, in a linked worktree at its commit.
- **Two proxies were used.** `tenter-proxy` refuses every address of this machine, and the server of the trial was on it.
  For part 2 and the other runs of part 1, the proxy was therefore built from the same commit with another first function:
  names below `trial.example` led to the trial's server, and its certificate was trusted.
  One whole run of part 1 used the unchanged `tenter-proxy` of both versions. It tried all but the open address, with the same result.
  Part 3 used the unchanged one too. `tenter` itself was never changed.
- **Each command got four variables**, `HOME`, `PATH`, `USER` and `LANG`, with a `HOME` of the trial's own.
- **A live tent ran `bash`**, which got its commands through its input.
- **Faults of the trial's own scripts:**
  - The first run of part 1 waited for an answer that its script could not see, and was cut off after 115 s. None of its results are used.
    Part 1 was so started four times, one more than the three that were planned.
  - The first run of item 2.3 read the log too early, so only its second run counts.
    That script also printed wrong answers for 2.1, where `tenter log` itself was right.
  - After the first run of part 3 two camps without tents were left, and were stopped by hand. The times had been taken by then.
- **How long it took:** the whole runs of part 1 took 7 to 10 s, those of item 2 3 to 22 s, and those of part 3 118 and 33 s.
  At most 10 tents were alive at once.

**Nothing of the trial is left.** No process had the trial's folder in its command line, no camp in the runtime folder was of a project there,
and that folder and the four worktrees are removed. The files in `~/.local/bin` and the camps that were there before were not touched.

## Not tried

- The link of item 2.2 in a browser.
- A download or a command outside that is under way at `tenter up`.
  [The trial of the update from `v1.7.0`](trial-update-from-v1-7.md#case-2-what-was-under-way) has both, at an older commit.
- A command under `outside`, called from a tent of `v1.7.0` after `tenter up`.
  [The trial of the update from `v1.7.0`](trial-update-from-v1-7.md#the-cases) has it, at an older commit.
- An open address, and items 2.1, 2.3 and 2.4, through the unchanged `tenter-proxy`,
  since it refuses every address of this machine and the trial sent nothing outside.
- A login that lives through the update, a step back to `v1.7.0`, and an update from an older version.
- The pack `claude`, and any call to a model.
- `git switch` and the other commands of the git door, for time, and more than one command at a time.
- A quiet machine.
- A build at the tag itself. At the tried commit, `tenter --version` prints `tenter v1.7.0-53-gb160e54`.

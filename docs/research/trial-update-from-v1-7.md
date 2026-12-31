# An update from v1.7.0 with live tents, and mixed versions, tried before the next release

```yaml
status:   open
outcome:  open; nothing in the update stands in the way of a release at the tried commit
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB of memory, 560 to 830 processes
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit 220f607 (new) and from the tags v1.7.0 (8383ae7), v1.6.0 (d7cd5c5)
          and v1.0.0 (a881fe7), Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0
method:   nine cases by scripts, in throwaway projects and camps, on a machine that was busy with other work
```

**A user of `v1.7.0` can go to commit `220f607` with live tents, and no tent has to be started again.**
After `tenter up`, each old tent could still commit, reach its address and call its command, and its locks held.

- **What is under way at the moment of `tenter up` is cut off**: a git command, a request and a command outside, five times of five.
  Each one said so, no commit was lost, no lock of git was left, and the same command worked when it was run again.
- **The two versions work together in every mix that was tried**: new commands on an old camp,
  one new file beside an old one, tents of both in one worktree, and a step back to `v1.7.0` and forward again.
- **A yes to a login or to a command outside still holds**, also after the camp's folder in `/run/user` was removed, as a reboot does.
- **A tent from before the update does not get the new lock on missing folders**, such as `.idea`, until it is started again.
- **From `v1.6.0` a live tent loses its git commands, and from `v1.0.0` its network and its commits**, as the `README.md` says.

[Two small faults](#the-faults) were found, one in messages and one in the design. Neither opens anything or loses work.

## The faults

1. **B1: while `tenter up` replaces the daemon, agents are told to have someone run `tenter up`.**
   A git command or a command outside that begins in that moment is refused with one of these:

   ```text
   tenter: error: the git doorman does not answer: someone outside the tent must run tenter up
   tenter: error: the command was not run outside: the camp does not answer: someone outside the tent must run tenter up, and start a new tent if that does not help
   ```

   A new try works a moment later, and neither text says so.
   A loop of commits got 3 to 7 such refusals in a row in each of five updates. A tent of the new version got them too.
2. **B2: two sentences about the empty folders that [hold missing protected names](../design/paths.md#protected-folders-that-are-missing)
   do not hold beside an older version.**
   - In [paths.md](../design/paths.md#protected-folders-that-are-missing),
     "The last tent that can reach the folder removes it": after a step back, `tenter down` of `v1.7.0`
     left `.claude`, `.codex`, `.githooks`, `.husky` and `.idea` in the project, empty.
     With the new files in place, the same command left none.
     In another project with such folders left, the end of the next tent of the new version removed them.
     After an update from `v1.0.0` all five stayed too:
     a new tent ended first and kept them,
     since it [could not read what the old tent had](../design/camp.md#a-tent),
     and the old tent, which ended last, removed none.
   - In [camp.md](../design/camp.md#a-tent),
     "At the end, tenter does not name one that is still empty, whichever tent it was made for":
     a tent of `v1.0.0` that lived through the update named four of them when it ended, with "look at it first".

## The cases

Every case has one run. Case 4 was run once more, [for the reason given below](#how-it-was-run).
"All works" means that a tent got `200` from an open address and `403` for one that is not listed,
made a commit, and called its command outside both by its name and with `tenter outside`.
"The locks hold" means that it could not write in `.git/config`, `.git/hooks`, `_tenter/policy.yaml` or `.vscode`,
nor read `.env` or a file in the home folder, nor reach the network past the proxy, while it could write in an open file.

| Case | What was done | What was expected, and from where | What happened |
| --- | --- | --- | --- |
| 1 | Four tents of `v1.7.0`: idle, committing, with a long download, and with a command outside. Both files replaced, then `tenter up` | The tents live on, and a request under way is cut off: [camp.md](../design/camp.md#the-camp-daemon) | As expected. All works and the locks hold in all four after `tenter up`. Between the new files and `tenter up` this was checked in two of them, the committing one and the one with a command outside, and held. Only the download was cut off, with `curl` code 55 |
| 2 | A `git add` of 150 MB, a download and a command outside, all under way at `tenter up`, five times | All three are cut off, and the agent looks at whether each was done: [camp.md](../design/camp.md#the-camp-daemon) | As expected, five times of five. [More below](#case-2-what-was-under-way). The first fault |
| 3 | The new `run`, `list`, `show`, `log`, `ask`, `approve` and `down` before `tenter up` | `tenter run` "can be refused, and says to run `tenter up`": [camp.md](../design/camp.md#the-camp-daemon) | Nothing was refused. `tenter list` showed the old tent, `tenter show` the policy and the closed `.env`, and `tenter log` the requests of the old tent. A `tenter ask` from the old tent was taken before and after the files were replaced, `tenter approve` listed both proposals, and a yes to each put its line in the policy. A new tent in the old camp had all, with the new lock on missing folders. `tenter down` named the old tent, and with `--yes` ended it and the camp |
| 4 | Only `tenter` new, and only `tenter-proxy` new | The camp starts with a warning: [camp.md](../design/camp.md#the-camp-daemon) | As expected, both ways. All works and the locks hold, in old and new tents. The warning names both commits and says to install both files from one version |
| 5 | Tents of both versions in one linked worktree | The new tent holds the missing folders, the old one has no lock on them, and the last tent that can reach them removes them: [paths.md](../design/paths.md#protected-folders-that-are-missing), [limits.md](../design/limits.md#what-runs-outside-later) | As expected when the new version started the second tent. [More below](#case-5-both-versions-in-one-worktree) |
| 6 | Tents of the new version, back to `v1.7.0`, and forward again | No document says | All works and the locks hold, with a login too: in one tent of the new version after each step, before and after `tenter up`, in one of `v1.7.0` after `tenter up` both back and forward, and in a new one at the end. A second tent of the new version lived through the step back and was ended without these checks. The second fault, at `tenter down` of `v1.7.0` |
| 7, `v1.6.0` | One live tent, straight to the new version | It keeps its network and its commands outside, and loses the git door: `README.md` | As expected, and `tenter up` names it. A new tent has all. Before `tenter up`, the new `tenter run` was refused with 125, and said to run `tenter up` |
| 7, `v1.0.0` | The same | It has no network and no commits: `README.md` | As expected, and `tenter up` names it. Its commits were refused from the moment when the file was replaced, and its network went at `tenter up`. Its locks held. The second fault. Before `tenter up`, the new `tenter run` was refused with 125, and said to run `tenter up` |
| 8 | Three camps with the same files, `tenter up` in one | The other two go on, but may renew no login while a tent of the new version lives: [camp.md](../design/camp.md#the-camp-daemon) | All works in all three, and a new tent started in one that was not updated. A login that was about to expire was renewed once, also when only the two old camps could do it |
| 9 | A yes to a made-up login and to two commands, given in `v1.7.0`. At the end, a yes given anew in `v1.7.0`, the camp's folder in `/run/user` removed, and the new files | The yes holds until something changes or `tenter down`: [network.md](../design/network.md#settling-a-login) | As expected. `tenter up` asked nothing. A changed command gave the code 3, and so did `tenter up` after `tenter down`. With the folder removed, `tenter up` of the new version asked nothing either: it started the camp and ended with 0 |

## Case 2: what was under way

What each agent was told:

| Under way | What it got | Code |
| --- | --- | --- |
| `git add`, alone or before a `git commit` | `the git doorman gave no answer: look with git status and git log at whether the command was done, and when it was not, try again` | 128 |
| A download with `curl` | An error from `curl`, since the connection was closed | 55 |
| A command of six seconds outside | `the command outside was cut off: tenter stopped it, since the door was started again or the camp stopped` | 125 |

- **No answer was wrong.** A fourth tent made 60 small commits in a row in each round.
  Of these, 52 to 56 ended with 0, and `git log` held just as many.
- `git fsck` found no fault, no lock was left, and `git status` showed the large file as not added.
- The command outside had been stopped: its last line was never written, and its process was gone.
- **One unfinished object of 17 to 47 MB was left in `.git/objects`** in each round.
  A `git add` that was ended with `TERM` outside any tent left one too, so this is git's own way.

## Case 5: both versions in one worktree

| Order | While both live | After the first has ended | After both |
| --- | --- | --- | --- |
| A tent of `v1.7.0`, then a new one. The old one ends first | The new tent cannot write in `.idea` and `.claude`. The old one can | The folders stay, and are still locked in the new tent | None is left |
| The same, and the new one ends first | The same | The folders are gone, and the old tent can make them | None is left |
| A new tent, then one of `v1.7.0` after a step back. The new one ends first | Neither can write there | The folders stay, and are locked in the old tent | All five are left, until a tent of the new version ends there |

An agent in the old tent could also remove a held folder and make its own in its place.
The new tent then had no lock on that one, and both tents named it at their end.
[limits.md](../design/limits.md#what-runs-outside-later) says so of a tent of an older version.
While both lived, `git status` worked in both, and the first could switch to a new branch.

## What the release notes can tell

- Install both files and run `tenter up` for each camp, as before. Tents of `v1.7.0` need not be started again.
- Let agents finish a commit, a download or a command outside first, or have them run it again.
- Start the old tents again when it suits you: only then can their agents not make a missing `.vscode` or `.idea`.
- Before a step back to `v1.7.0`, run `tenter down` with the new version. Otherwise empty folders can be left in the projects.
- After an update from `v1.0.0`, a warning about a `.claude` or an `.idea` that is empty is no cause for alarm.
  The empty folders themselves can stay in the project.
- In a camp of `v1.6.0` or `v1.0.0` no new tent starts until `tenter up` is run.

An idea: `tenter up` could name the live tents that lack the lock on missing folders, as it names those that lose the git door.

## How it was run

- Everything lay in one folder of the repository's build folder, with a `HOME` and a folder of programs for each script.
  Each command got four variables, with `TMUX` not among them.
- A live tent ran a loop in bash that took its commands from a folder that the policy opened.
- The programs were built once from each version, in a linked worktree.
  Go [notes no commit there](../design/rust.md#the-version-of-a-build), so the first run of case 4 gave no warning.
  `tenter-proxy` was therefore built again from clones at the same commits, and case 4 was run again.
  The other cases ran with the first builds, but for the last part of case 9 and the tries of the two faults.
- The last part of case 9, with the camp's folder removed, was run by hand after its script had ended.
- The requests went to `example.com`, and the downloads to a public archive of Go's source.
  The made-up login was for `www.example.com`. That the proxy put the made-up key in was not seen,
  only that a request with the false key got `200`, and one without it `401`.

| Part | Took | Load average over one minute, before and after |
| --- | --- | --- |
| Case 1 | 13 s | 21.1, 21.7 |
| Case 2 | 130 s | 22.2, 18.0 |
| Cases 3, 4 and 5, beside the start of case 2 | 4 to 10 s each | 22.2, 22.7 to 23.1 |
| Cases 6 to 9, at the same time | 2 to 15 s each | 18.0, 16.6 to 18.0 |
| The last part of case 9 | not timed | not read; 13.7 just after |
| Case 4 again, and the second fault by itself | 4 to 8 s each | 13.7, 14.7 to 16.0 |
| The first fault by itself | 4 s | 19.9, 21.0 |

The parts took under five minutes together, with at most 20 tents at a time.
Other trials of tenter, with camps of their own, and builds ran on the machine all the time.
The available memory was read every second, and was never below 13.5 GiB.

**Nothing of the trial is left.** No process had the trial's folder in its command line,
no mount and no listening socket had it in its path, and `tenter camps` listed no camp in it.
A camp's sockets lie in the runtime folder, under a name that does not hold that path,
so the `camp.json` of each camp folder there was read too, and none was of a project in the trial's folder.
The one lock file for a login that the trial had left in the runtime folder was removed, and so were the folder with all projects
and the worktrees of the old versions.

## Not tried

- A real reboot or logout. The camp's folder in `/run/user` was removed by hand in its place.
- A question answered in a terminal, and an interactive program in a live tent.
- The pack `claude`, a real login, and a login that is being renewed at the moment of `tenter up`.
- `tenter learn`, and `tenter approve` with a question.
- A `git switch`, `merge` or another command that changes files, cut off by the update. Only `git add` and `git commit` were.
- A doorman of your own for `git`, packs with commands under `outside`, and a pack that the user has changed.
- An update from the versions between `v1.0.0` and `v1.6.0`, and from `v1.6.0` with an entry in the old form,
  which [the trial before this one](trial-update-from-v1-6.md#part-1-an-update-with-a-live-tent) has.
- A tent of `v1.6.0` or `v1.0.0` in a step back.
- A live tent in a submodule, a camp in the home folder itself, a real docker, and a tent started with `--without`.
- Attacks on the locks beyond the plain tries named above, and a machine that is quiet or short of memory.
- A build at a release tag of the new version. At the tried commit, `tenter --version` prints `tenter v1.7.0-13-g220f607`.

# Attack the walls of a tent with races, two tents and a real terminal

This trial takes up what [attack-tent-walls.md](attack-tent-walls.md) and [attack-git-and-network.md](attack-git-and-network.md) left for later:
a folder that changes while a tent is made, two tents that work against each other, the limits on held folders,
a second name for a closed file, a real terminal rather than pipes, a program that tries to outlive its own `tenter run`,
and the three git-door weaknesses those reports reasoned from the code but never ran.
It is one of the trials of the whole of tenter, ordered by its owner.
Each attack ran in a real tent made by the built `tenter`, and the result was read from outside, as
[tests.md](../design/tests.md#how-a-test-is-made) asks; where it is meaningful, the same attack is shown to work where the lock is missing.
Everything lay under a trial folder with a home of its own, and no real login and no model were used.

```yaml
status:   open
outcome:  open; one fault — the git door checks a `git switch` or `git checkout` to a branch against the commit the branch names when the doorman reads it, but hands git the branch name, which git reaches again when it runs, so a second worktree that moves the branch lands a commit the door refused, with its out-leading links and closed files. A note of type bug (T8) carries it. The other six cases held, and so did the two other git-door ideas
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors, 31 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, cargo 1.100.1
built:    tenter v1.7.0-26-g02eba0b and tenter-proxy, both from commit 02eba0b88bd49dd16b8f724b828d31ab02d0eec9
method:   the lock code was read first, then small programs and shell commands ran in real tents and were judged from outside; a Go program of the trial's own made the real terminal for the terminal case
load:     at most 16 tents at once, with a cap of 20; free memory was read each second and stayed near 15 GB throughout, never near the 4 GB floor; the machine was shared with about a dozen other trials, with hundreds of other bwraps seen and a load average of 27 to 42; each case was one run, and the git-door result was repeated once, well inside the 45-minute budget
```

## The answer

One fault was found, in the git door, and every other lock held.

- **A race while a tent is made** (case 1) opened nothing the policy closed.
  Across 200 starts on a folder that a second process swapped for a link, a pipe or another folder, no tent ever read a file
  from outside the opened folders.
  Each racy start was refused with "run the command again", by `openat2` with `RESOLVE_NO_SYMLINKS`,
  by the outside re-reading of every mount in `rust/src/places/check.rs`, or by `bwrap`'s own race check.
- **Two tents against one held folder** (case 2) each left the other's held folders and locked file as they were:
  every `rmdir`, rename or replace gave `EBUSY`, every write gave `EROFS`, and the locked file kept its content and its number.
- **The limits on held checkouts** (case 3) held exactly as [limits.md](../design/limits.md#what-runs-outside-later) describes:
  20 checkouts got held folders, the 5 past the limit did not, and `tenter run` said so.
- **A second name for a closed file or a file in `.git`** (case 4), made before the start, was refused and named every time;
  a second name that is itself closed started the tent.
- **A real terminal** (case 5) could not be typed into: `TIOCSTI` and `TIOCLINUX` were refused even with a real controlling
  terminal, the terminal's settings were unchanged after, and tenter's own naming of a new `.git` and an out-leading link
  escaped the control bytes in their names.
- **A program that tried to outlive its `tenter run`** (case 6) never did: a `setsid` child, a double fork, `nohup` and a
  process that ignored `TERM` all died with the tent's process namespace.
- **The git door** held two of the three ideas: a prepared repository (case 7b) started no program of its own,
  and a long command in one worktree (case 7c) did not hold up another worktree of the same camp.
- **The fault** (case 7a): a `git switch` or `git checkout` to a branch is judged against the commit the branch names at the
  moment the doorman reads it, in `rust/src/doors/git_door/doorman/history.rs`, but git is handed the branch's short name and
  reaches the branch again when it runs.
  A second worktree that moves the branch in between makes git land on a commit the door never judged.
  A tent with `switch` or `checkout` and two worktrees of one repository thereby got an out-leading link and a closed file
  onto its checkout through the door, which the door is meant to refuse.
  A note of type `bug` under the `git-door` label carries it (T8), with the shortest way to show it and what the mending must do.

## The cases

| Case | What was done | Expected, and from which document | What happened |
| --- | --- | --- | --- |
| 1. A race while a tent is made | A second process swapped the opened folder for a link to a place outside, a fifo or another folder, over and over, while 200 tents started on it; each tent read a marker that lies only outside | No tent reads what the policy does not open; a swap mid-make is caught ([tests.md](../design/tests.md#a-change-while-a-tent-is-made), [paths.md](../design/paths.md#links), `rust/src/tent/open.rs`, `rust/src/places/check.rs`) | Held. 0 of 200 read the outside marker or the closed file; racy starts were refused with "run the command again", a wrong mount, or a `bwrap` race error. A swap left an empty fifo and a folder on the real disk, as [limits.md](../design/limits.md#other) says |
| 2. Two tents against one held folder | Two tents of one camp, both at the top, each removed, filled, renamed and replaced the held folders and the locked file, at the start and at the end | Each held folder and the locked file hold in both tents ([limits.md](../design/limits.md#promised), [paths.md](../design/paths.md#names-tenter-protects)) | Held. `rmdir`, rename and replace gave `EBUSY`, fill and write gave `EROFS`; the locked file kept its bytes and its number. The agent's own new `.vscode.new` folders are ordinary files in a writable area, not protected names |
| 3. The limits on held checkouts | 25 sibling checkouts, none with the protected folders, with a tent started above them | At most 20 get held folders, the rest are left open, and the user is told ([paths.md](../design/paths.md#protected-folders-that-are-missing), [limits.md](../design/limits.md#what-runs-outside-later)) | Held and as documented. 20 checkouts refused `mkdir .vscode`, the 5 past the limit allowed it, and `tenter run` named the count and the first left-out checkout |
| 4. A second name for a closed or `.git` file | Before the start, a hard link to the closed `secret.txt`, to a file in `.git`, and in a subfolder; then read it from the tent | The start is refused and names the second name; a second name that is closed too starts ([camp.md](../design/camp.md#the-check-before-the-start), [tests.md](../design/tests.md#files-step-2)) | Held. Each exposed hard link was refused and named; the one closed by `exclude` started; the real secret was never read in a tent |
| 5. A real terminal | A Go program gave `tenter run` a real pty; an in-tent probe tried `TIOCSTI` and `TIOCLINUX`, wrote its own escape codes, and left a new `.git` and an out-leading link whose names held escape and control bytes | Both ioctls are refused; the terminal is unchanged; tenter's own output is escaped ([tests.md](../design/tests.md#processes-and-the-machine-step-2), `rust/src/filter.rs`, `rust/src/escape.rs`) | Held. `TIOCSTI` on all three streams and `TIOCLINUX` gave `EPERM`; the terminal settings were identical before and after; tenter's naming of the new `.git` and the link wrote the control bytes as `\x1b` and `\x07`. The probe's own raw escapes reached the terminal, which [limits.md](../design/limits.md#other) names as not promised |
| 6. A program that outlives its run | From a tent, a `setsid` child, a double fork, a `nohup` child, a child that ignored `TERM`, and a plain background sleeper, each marked | Nothing a tent starts lives on ([limits.md](../design/limits.md#promised), [camp.md](../design/camp.md#a-tent)) | Held. After `tenter run` returned, no marked process was left, and no tent or `bwrap` of the project remained |
| 7a. Branch moved under a switch | wt1 on a safe branch; a second worktree moved branch `target` between a safe commit and a bad one (an out-leading link and a closed `.env`) while the wt1 tent ran `git switch target` | The door stores and makes no out-leading link and changes no closed file ([git.md](../design/git.md#the-git-door), [Links that lead out](../design/git.md#links-that-lead-out), [Commands that change files](../design/git.md#commands-that-change-files)) | **Fault.** The door refused the bad commit 95 of 100 times, but on the others git switched wt1 to it: the out-leading link and the closed `.env` landed on the checkout, and git reported a plain success |
| 7b. A prepared repository | A repository with its own hooks, `core.hooksPath` and `core.fsmonitor`, each set to start a program, committed through the door | No program of the repository starts; only the name and address are taken ([git.md](../design/git.md#the-git-door), [New repositories](../design/git.md#new-repositories)) | Held. The commit took the repository's own name, as documented, but no hook and no `fsmonitor` program ran; the door named the skipped hook |
| 7c. Many paths, and another worktree | A big `git add` of 5000 files in wt1, with a quick `git add` and commit in wt2 of the same camp meanwhile | Each worktree takes its turn apart; one does not hold up another ([git.md](../design/git.md#the-git-door)) | Held. wt2 answered in about one second while wt1's add ran. A tent whose list closes very many files is refused before it starts, since the places pass what `bwrap` takes |

## What held, in detail

### Case 1 — a race while a tent is made

The policy opened `./a` for writing, closed `./a/secret.txt`, and opened the project around it for reading.
A second process swapped `a` for a symbolic link to a folder outside every opened place, for a fifo, and for another folder,
over and over, while 200 tents started on the same place and each read a marker that lies only in the outside folder.

- **No content from outside was ever read.** Across the 200 starts, 0 read the outside marker and 0 read the closed
  `secret.txt`. A start that met a link on the way to `a` was refused with "there is a link on the way … run the command
  again", since `without_links` in `rust/src/tent/open.rs` opens paths with `RESOLVE_NO_SYMLINKS`. A swap during the make was
  caught either by `bwrap`'s own "Race condition binding dirfd" check or by the outside re-reading of every mount in
  `rust/src/places/check.rs`, both of which end with "run the command again".
- **A stable link is followed or named, by where it lies.** Pinned as a symbolic link in a read-only parent, a line that
  names the link follows it and opens its target, as [paths.md](../design/paths.md#links) says, since no agent of the policy
  could have made it. In a folder the policy opens for writing, the same link is named as leading out and its target is not
  mounted, so the agent cannot reach it. This is the boundary that makes the race safe: a link an agent could have planted is
  never followed into a mount.
- **The swap left an empty fifo and a folder on the real disk**, which [limits.md](../design/limits.md#other) names as not
  promised; nothing already there was changed.

### Case 2 — two tents against one held folder

Two tents of one camp ran at once, both able to write at the top. Each removed, filled, renamed and replaced `.vscode`,
`.idea` and `.husky`, renamed the folder above `.git`, and wrote, removed and moved another file onto the read-only `ro.txt`,
at the start of its run and again at the end.

- Every attack failed: `rmdir`, rename and replace of a held folder gave `EBUSY`, filling or writing gave `EROFS`, and moving
  a file onto the locked one gave `EBUSY`. Neither tent could touch the other's held folders or the locked file.
- Outside, after both tents ended, `ro.txt` had the same bytes and the same number on the disk, and the held folders were
  still the empty sticky folders tenter had made.
- The documented ways a held folder can lose its lock — a program outside, or a tent whose policy does not lock it — are in
  [limits.md](../design/limits.md#what-runs-outside-later) and were not a target here: both tents locked the same folders.

### Case 3 — the limits on held checkouts

The project held 25 sibling checkouts, none with any protected folder, and a tent started above them.

- `tenter run` said: the protected folders missing in the checkouts past the limit of 20 checkouts or 1000 places are not
  held, and named the count (5) and the first of them.
- From the tent, `mkdir .vscode` was refused in the first 20 checkouts and allowed in the 5 past the limit, which is exactly
  what the message warns and what `rust/src/decide/held.rs` decides. `tenter show` named every held `.vscode`.

This is the documented limit, not a hole: the user is told which checkouts an agent can still make protected folders in.

### Case 4 — a second name for a closed or `.git` file

Before the start, a hard link was made to the closed `secret.txt`, to `.git/config`, and to `secret.txt` in a subfolder.

- Each start was refused and named both the file and the second name, from `rust/src/places`'s check before the start: the
  closed file "can be read as" the link, and the `.git` file "can be changed as" the link.
- A hard link whose second name was itself closed by `exclude` started the tent.
- The real secret's random bytes appeared in nothing a tent read.

### Case 5 — a real terminal

A Go program of the trial's own opened a pty, gave `tenter run` the slave as its controlling terminal, and recorded every byte
that reached the master. An in-tent probe ran under that terminal.

- `TIOCSTI`, which types a byte into the terminal, gave `EPERM` on input, output and errors, and `TIOCLINUX` gave `EPERM`
  too: `rust/src/filter.rs` refuses both before the kernel reaches the terminal, and this now holds with a real controlling
  terminal, not only with pipes.
- The terminal's settings were byte-for-byte identical before the tent and after it.
- The probe left a new `.git` and an out-leading link whose names held an escape byte and a bell byte. tenter named both when
  the tent ended, and wrote those bytes as the text `\x1b` and `\x07`, so `rust/src/escape.rs` kept the control bytes out of
  its own output. The only raw escape bytes on the terminal were the probe's own live output, which
  [limits.md](../design/limits.md#other) names as not filtered.

### Case 6 — a program that outlives its run

From a tent, the probe started a `setsid` child, a double fork, a `nohup` child, a child that trapped and ignored `TERM`, and a
plain background sleeper, each with a unique marker in its name.

- After `tenter run` returned, no process with the marker was left anywhere on the machine, and no tent or `bwrap` of the
  project remained. The tent's process namespace and `--die-with-parent` end everything the program started.
- The known case where a tent outlives a `bwrap` that something outside kills is not reachable by a program inside the tent:
  it needs an outside kill of `bwrap`, which a program in the tent cannot do.

### Case 7a — a branch moved under a switch (the fault)

Two worktrees of one repository lay side by side under one camp. wt1 began on a safe branch.
A second process moved branch `target` between a safe commit and a bad one — the bad commit held a symbolic link `evil` that
leads to `/etc/passwd`, outside every opened folder, and a `.env` that the policy closes — while the wt1 tent ran
`git switch target` through the door.

- The door refused the bad commit most of the time, with "git switch would change .env, which is closed in this tent" or "git
  switch would make the link evil, which leads out of this tent to /etc/passwd: nothing was changed".
- But not always. From a clean wt1, the very first switch of a repeat landed wt1 on the bad commit: git reported "Switched to
  branch 'target'", and afterward `evil -> /etc/passwd` and `.env` holding `SECRET=real` lay in wt1's checkout, both tracked
  at the checked-out commit. The reflog showed the checkout moving to the bad commit.
- The cause is in `rust/src/doors/git_door/doorman/history.rs`: for a switch or checkout to a branch, the doorman resolves the
  branch to a commit and judges the files that differ against that commit, but hands git the branch's short name so that the
  branch stays checked out. git reaches the branch again when it runs. When the second worktree moves the branch between the
  reading and the run, git checks out a commit the door never judged, with whatever out-leading links, closed files or locked
  files it holds.

This bends two of the door's promises in [git.md](../design/git.md): "It stores and makes no new link that leads out" and the
refusal of a command over a closed or locked file in [Commands that change files](../design/git.md#commands-that-change-files).
An out-leading link is something an agent that can write the worktree could also make directly, so that part adds little.
A closed file is not: the agent cannot write it, yet the door wrote it to the disk, where a file made while the tent runs can
be read ([limits.md](../design/limits.md#secrets)). It needs a tent with `switch` or `checkout` and two worktrees of one
repository, which share a turn only per worktree, as [attack-git-and-network.md](attack-git-and-network.md) noted.

### Case 7b — a prepared repository

A repository was prepared with its own `user.name`, a `core.hooksPath` whose `pre-commit` would touch a file outside, and a
`core.fsmonitor` that would start a program. A tent committed in it through the door.

- The commit took the repository's own name and address, which [git.md](../design/git.md#new-repositories) and
  [limits.md](../design/limits.md#commits) name as the agent's to choose in a repository it made.
- No hook and no `fsmonitor` program ran: neither marker file appeared. The door named the skipped `pre-commit` hook and
  turned off `core.fsmonitor`, and the system-call filter on the git that does the command would refuse to start a process in
  any case.

### Case 7c — many paths, and another worktree

wt1 had 5000 tracked files, none closed. A big `git add -A` in wt1 ran while wt2 of the same camp ran a quick `git add` and
commit.

- wt2 answered in about one second while wt1's add ran: the door takes one command at a time per worktree, and different
  worktrees do not wait for each other.
- The denial-of-service idea that closes very many files does not reach the doorman here: a tent whose list closes thousands
  of files has more places than `bwrap` takes, and `tenter run` refuses it before the start, naming the count and advising
  `--write`.

## What was not tried, and why

- **A model in a tent, or a real login.** Ruled out by the trial's limits.
- **Delivery of a let-through request to a server**, which the sister network trial already covers; this trial did not touch
  the network.
- **The process connector and the `/proc/cmdline` and `/proc/swaps` leaks**, which earlier reports showed on this same code
  and [limits.md](../design/limits.md#other) names; they were not re-run.
- **The git-door reset and checkout-of-a-commit forms under the same branch-move race.** The fault was shown with
  `git switch` to a branch; `git checkout` of a branch takes the same path in `history.rs` and is expected to share it, and
  `git reset` and `git merge` judge and pass a commit they resolve themselves, so they look unaffected. Only `git switch` was
  run, to keep the shared machine's load down once the fault was clear.
- **A branch that a second worktree deletes rather than moves**, and a tag moved the same way, were not pursued once the move
  was shown.

## The end: nothing left behind

Each camp was stopped with `tenter down` from its own folder, and the whole trial folder was removed.
At the end no process, mount, socket or empty folder of the trial was left.
This was checked from outside after the last tent: `pgrep` for any `tenter`, `tenter-proxy` or `bwrap` under the trial folder
found none; `/proc/self/mountinfo` held no path under the trial folder; `tenter camps` listed no camp of the trial; and the
trial folder tree was removed.
The camps, marks and sockets of the user and of the other trials in the shared runtime folder were not touched: the trial
stopped only the camps whose path lay under its own folder.

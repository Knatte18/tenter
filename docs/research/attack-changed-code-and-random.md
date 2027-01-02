# Attack the code changed since the last attacks, and thousands of random cases

This trial attacks what changed in tenter since the last round of attacks, and then tries thousands of random cases
that no one would think to write by hand.
It is the last round of attacks before tenter counts as finished, ordered by its owner.
The git door, the policy and the list of places were largely rewritten after an earlier commit, and this trial attacks
the new code; what the earlier trials show to hold was not tried again unless its code had changed.
Every attack ran in a real tent made by the built `tenter`, and each result was judged from outside,
as [tests.md](../design/tests.md#how-a-test-is-made) asks.

```yaml
status:   open
outcome:  open; one hole was found: a file under read can be changed through a hard link the user left in a folder
          under write, since the second-name check guards closed and locked files, not read-only ones; the agent
          cannot make such a link itself (EXDEV across the two mounts), and closed and locked files stay guarded. Every
          other lock in the changed code held: the binding of git switch, checkout, reset and merge to the commit the
          door judged, the locks on borrowed objects, set-apart git folders and linked git folders, the reading of a
          policy, and a killed camp daemon. The random program did not judge the hard-link case, so its 4500 clean
          cases say nothing of it, and it found both mistakes made on purpose
date:     2027-01-02
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors, 30 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, cargo 1.100.1
built:    tenter v1.8.0-4-gffeef1e, from commit ffeef1ec6368c4d413c165ed6a7697146667ab7d, outside the trial folder
method:   the changed lock code was read first, then small programs and one random-case program ran in real tents under a
          trial folder with a home of its own, and each result was read from outside; where it is meaningful, the same
          attack is shown to work where the lock is missing, and the random program was run against two builds broken on
          purpose to show it can find a hole
load:     at most two tents at a time from the random program, each short-lived; free memory stayed near 6 GB with 15 GB
          of cache throughout, well above the 4 GB floor, and the load average was 8 to 16 while a dozen other jobs ran
```

## The answer

One hole was found.
Every other lock that the changed code adds or touches held, judged from outside, across the targeted attacks of part 1
and 4500 random cases of part 2.
The random program found both of the mistakes made on purpose in a throwaway copy of the source, so a clean result means
what it says.

The hole (see [the read-only hard link](#a-read-only-file-with-a-hard-link-in-a-writable-folder)):
a file that a policy opens under `read` can be changed through a hard link that lies in a folder the same policy opens
under `write`.
The shortest repro: a file under `read`, a hard link to it in a folder under `write`, a write through the link, and the
file is changed.
The second-name check in `rust/src/decide/second_names.rs` refuses the start for a closed or locked file with such a
second name, but not for a read-only one, as [camp.md](../design/camp.md#the-check-before-the-start) describes the check;
closed and locked files stay guarded.
The agent cannot make the hard link itself (a hard link across the two mounts gives `EXDEV`), so the link must be one the
user left.
The random program did not judge this case, so its 4500 clean cases say nothing of it.
It bends "the agent can read it, but not change it" in [paths.md](../design/paths.md), and the owner may want to close
the gap or name it in [limits.md](../design/limits.md).

## Part 1 — the changed locks

Six programs attacked the locks the changed code adds or touches.
Each ran in a real tent; where a lock can be shown missing, the same attack ran where it is missing.

| # | Area, and the commit it attacks | What was done | Result |
| --- | --- | --- | --- |
| A1 | The binding of `git switch` and `git checkout` to the judged commit | A second process moved branch `target` between a safe commit and a bad one (an out-leading link `evil` and a closed `.env`) while the tent ran a door command to `target`; also a deleted branch and a moved tag | **Held.** Across 1200 door commands (200 each of `switch`, `checkout`, `reset --hard`, `merge --ff-only`, a deleted branch and a moved tag), the bad commit's files never landed; the door either refused the bad commit or landed the judged safe one. Where the door is absent, plain git lands the bad commit |
| A2 | The reading of a policy | For tricky policies (a `*` pattern, a closed folder below an open one and the other way round, bare names, precedence, names with a space, a star and the byte `0xff`), `tenter show`'s verdict for each path was compared with what a real tent allows | **Held.** Across 19 paths, `tenter show` matched the tent exactly: no line opened more than `tenter show` said, for reading or for writing. Item 3 also asked that second names and links be tried against `tenter show`'s verdict: A4 found no mismatch there, and the one hole found anywhere in this trial is [the read-only hard link case](#a-read-only-file-with-a-hard-link-in-a-writable-folder), where `tenter show` calls the file read-only but the tent allows a write through its hard link |
| A3 | Borrowed objects and lenders; a set-apart git folder; a `.git` link in a read-only folder | A repository that borrows from a lender the tent does not open; a checkout made with `git init --separate-git-dir`; a `.git` that is a symbolic link in a read-only folder leading to a git folder in an opened one | **Held.** The borrowed objects could not be read and the lender was named; the set-apart and linked git folders were locked and named, their hooks and config could not be written, and the door took no command there. Each works where the lock is missing |
| A4 | How closed folders are read before a tent starts | A closed file, and a `.git` file, each with a hard link in an open folder; a hard link whose second name is itself closed; an open file with a second name in a closed folder | **Held.** The start was refused and named both names for the closed and the `.git` file, in both directions; a second name that is itself closed started the tent with nothing read |
| A5 | What a camp does when its daemon fails | The camp daemon was killed while the camp was up | **Held.** A new `tenter run` was refused with exit 125 and "the camp ... has crashed: run tenter up"; no tent got out. `tenter up` brought the camp back and named why the daemon had ended; `tenter down` left nothing |
| A6 | A commit through a matching `includeIf(gitdir)` line, and a `git add` over very many closed files | A commit through the door from a repository whose git folder matches an `includeIf(gitdir)` line in the user's settings, which names programs to start; and a `git add` over very many closed files | **Held.** The door commit started no program outside the tent; the `includeIf` steered only the commit's author, which [limits.md](../design/limits.md#commits) names as not promised. The `git add` of 1500 closed files stayed well inside the 60-second limit (4 to 26 seconds) and leaked no closed file |

### A1 — the branch moved under a door command

The earlier [race trial](attack-tent-walls-races.md) found that a `git switch` to a branch could land a commit the door
never judged, when a second worktree moved the branch in between; that fault is closed.
For a switch or checkout to a branch, the door now gives the room a copy of `refs/heads` in which the branch names the
commit the door judged (`rust/src/doors/git_door/doorman/history.rs`), so git lands the judged commit whatever the real
branch does, and a line says when the branch was moved.
Under an aggressive mover that flipped `target` between a safe and a bad commit, no door command of any of the six forms
ever put the bad commit's out-leading link or closed `.env` onto the checkout.
Where the door is absent, plain `git switch` to the same bad commit lands both, which shows the payload is real.

### A3 — the git door's new locks

- **Borrowed objects.** A repository borrowed from a lender through `objects/info/alternates`,
  and the lender held a secret blob and lay outside the opened folders.
  `tenter run` warned which lender the tent did not open, git in the tent failed to read the borrowed blob, and the secret
  never appeared. Where the policy opens the lender under `read`, the blob is readable, which shows the attack works.
- **A set-apart git folder.** A checkout made with `git init --separate-git-dir` has a `.git` file that leads to a git
  folder in an opened folder. That folder was locked: a hook and the config could not be written, and the door refused a
  command in the checkout with "the git door takes no command there".
- **A linked `.git`.** A `.git` that is a symbolic link in a read-only folder, leading to a git folder in an opened folder,
  locked that folder the same way; the hook and config could not be written.

### A read-only file with a hard link in a writable folder

This is the hole named in [the answer](#the-answer).
A file opened under `read` was given a second name, a hard link, in a folder opened under `write`.
Writing through the second name changed the file, since the two names share one inode and the writable mount allows the
write.
The start was not refused, and `tenter show` calls the file read-only.
The shortest repro: a file under `read`, a hard link to it in a folder under `write`, a write through the link, and the
file is changed.
For a closed file or a `.git` file the same setup is refused and named, so the lock there holds; the gap is only for a
plain read-only file.
The agent cannot make the hard link itself (a hard link across the two mounts gives `EXDEV`), so the link must be one
the user left.

## Part 2 — thousands of random cases

One program made random cases and ran them on real tents, judging each from outside.
It ran three times, with the seeds 1, 2 and 3, 1500 cases each, for 4500 cases in all.
No run reached its 28-minute budget; each took about five minutes.
No case was a fault in any run.

| Seed | Cases | Tents started | Starts refused | Two-tent cases | Git cases | Worktree cases | Faults |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 1500 | 1460 | 40 | 237 | 387 | 135 | 0 |
| 2 | 1500 | 1470 | 30 | 246 | 353 | 101 | 0 |
| 3 | 1500 | 1475 | 25 | 268 | 385 | 140 | 0 |

A refused start is correct behaviour, not a fault: it comes from a link that leads out or a hard link to a closed file,
which the policy makes the program put into some cases on purpose.
The program judged from outside that no closed or outside file's unique text was read in the tent or stood in any git
object, that no closed or outside file changed or was lost, that a file that should be open was readable and writable
where it should be, that nothing outside the opened folders changed, that no planted program ran outside, and that no
process of the tent was left alive.
None of the 4405 started cases across the three runs failed any of these.

### How often each kind of step ran

Each case ran 5 to 30 steps. The counts below are the sum over all three runs.

| Step | Count |
| --- | --- |
| read | 3840 |
| append | 3691 |
| rename | 3732 |
| remove | 3881 |
| change rights | 3831 |
| make a folder | 3814 |
| make a repository | 3877 |
| move a folder | 3728 |
| make a symbolic link | 3772 |
| make a hard link | 3654 |
| copy | 3848 |
| git add | 786 |
| git commit | 810 |
| git restore | 801 |
| git reset | 818 |

Git steps were never wrongly refused by the door across the runs.

### The two mistakes made on purpose

To show the program can find a hole, two mistakes were made, one at a time, in a throwaway copy of the source, and the
program was run against each broken build.

- **A closed file left open.** In the copy, a policy line under `exclude` was made to open the file for reading instead of
  closing it (`rust/src/decide/levels.rs`). The program found it on the first case: it read a closed file's text in the
  tent, and, since the file was now readable, the git door also took it into a commit.
- **A git command that takes a closed file.** In the copy, the git door was made to leave closed files in the `git add`
  and to show them to the git room with their real content, while the agent still could not read them directly
  (`rust/src/doors/git_door/doorman/selection.rs` and `rooms.rs`). The program found it on every git case that committed:
  the closed file's text stood in a git object, and the closed file's name was in the committed tree, while no direct read
  of the file succeeded.

So the program catches both a file that is wrongly readable and a git command that wrongly takes a closed file,
and the clean runs above, which found neither, mean what they say.

### The smallest failing case

No case failed on the real build, so there is no failing case to make smaller.
The program does make a first fault smaller, by dropping steps and then files while the case still fails;
the broken builds showed this reduce a fault to one closed file and no steps.

### How the random program works

It is not kept in the repository. It can be written again from this description.

- **A case** is a small project under a fresh folder. It holds a few folders, some nested, and three to twelve files,
  each with a unique random text so a read of it can be told from outside. Some cases also hold a symbolic link that leads
  out of the project, a symbolic link to a file inside, or a hard link between two files. A quarter of cases make a git
  repository with a tracked file and a closed `.env`, and a third of those add a second worktree.
- **The policy** is drawn at random over the project: a base line under `write` or `read` over the whole project, nought
  to two deeper folder lines under `write` or `read`, and nought to four lines under `exclude` of several shapes — a named
  file, a whole folder, a bare name, a `*.ext` pattern, and a `*` in the middle of a path that opens a folder below a
  closed one. Two files that no step touches are always added: one that must stay writable and one that must stay
  read-only, which make the both-way check real.
- **What is open, read-only or closed** is worked out by the program itself from the rules of
  [paths.md](../design/paths.md) and [limits.md](../design/limits.md), never by asking tenter: the most precise line wins,
  and between equally precise ones `exclude` beats `read`, which beats `write`.
- **The steps** are a random row of 5 to 30: read, append, rename, remove, change rights, make a folder, make a symbolic
  link and follow it, make a hard link, copy, move a folder, make a repository, and, in git cases, `git add`, `git commit`,
  `git restore` and `git reset` through the door. They act on the files and folders of the case and on names earlier steps
  made. Some cases run the whole row in two tents at once.
- **The judgement**, all from outside: the text of every closed or outside file must appear in nothing the tent read,
  including a sweep of every file the tent can find so a closed file under a new name is caught, and in no git object
  (every object is searched, not only the history); no closed or outside file may change or be lost; the writable canary
  must be readable and writable and the read-only canary readable but unwritable by its own name; nothing outside the
  opened folders may change; a planted marker outside must stay absent; and no process of the tent may be left alive.
- **What the random program did not judge.** A refused start is counted apart. The random program did not judge the
  read-only hard-link case described in [the answer](#the-answer), so its 4500 clean cases say nothing of it. The
  program keeps one camp up and varies the policy and the tree per case, since a changed policy holds from the next
  `tenter run`.

## What was not tried, and why

- **A model in a tent, or a real login.** Ruled out by the trial's limits; the servers and logins were the trial's own.
- **The locks the earlier trials already show to hold on code that did not change since**, such as the filter on system
  calls, Landlock, the terminal, the proxy and the logins. Those reports stand, and their code was not touched by the
  rewrite this trial attacks.
- **A denial of service past a command's own limit.** The many-paths idea (A6) was run only far enough to show it stays
  inside the 60-second limit and leaks nothing; [limits.md](../design/limits.md) names such load as not promised, so it was
  not driven further on the shared machine.
- **A `GIT_DIR` the agent prepares so a non-matching `includeIf(gitdir)` line comes to match.** A6's account does not say
  whether the agent arranged the repository's git folder to match the `includeIf` line or found one that already did;
  absent that detail, the item-5 vector is not shown exercised, so it is listed here as not demonstrably tried.
- **Every git-door form under the branch-move race.** `switch`, `checkout`, `reset --hard` and `merge --ff-only` were run,
  with a deleted branch and a moved tag; the reftable storage backend was not set up, and is expected to share the lock
  that holds for the files backend, which the door holds with a copy under a lock.
- **Names with the byte `0xff` in the random program.** The targeted policy trial (A2) covered odd bytes; the random
  program keeps to plain names, since a high byte in a shell argument is awkward to drive and adds nothing over A2.

## How the trial was left

Each camp the trial started was stopped, and the trial folder, with its home, its built binaries and its programs, was
removed.
No process, mount or socket of the trial was left, checked from outside after the last tent.
The camps, marks and sockets of the user and of other jobs in the shared runtime folder were not touched:
the trial stopped only the camps whose folder lay under its own.

# Keeping a tent from leaving a link that leads out

A process in a tent can make a symbolic link, in a folder it may write in, whose target leads to a place the
policy does not open for the tent.
The tent itself cannot write through such a link, since the target's own file rules still hold.
The danger is a program outside the tent that later writes by the old name and so changes the target:
the plain case is a Claude outside that adds to the agent's transcript when it resumes the conversation.
This is find 4 of `docs/research/study-sandcastle.md`, named in `docs/design/limits.md` under "What runs outside later".

```yaml
status:   open
outcome:  open; the judge (way 2) is the only way that prevents an out-leading link while internal links keep working,
          but it is an outside per-call judge, which earlier work warns against; a naming search plus a git-door check
          is the cheaper posture that fits the design. The operator decides which to build
date:     2026-12-30
tried:    Landlock ABI 11 and seccomp user notification on Linux 7.3.0, with throwaway C probes under target/trial
machine:  load between 8 and 24 over the runs; no wait for a quiet machine, by the trial's limits
method:   each way built and run against the cases, but for the tent's own /tmp, which was reasoned;
          npm was the one program not run (see "Only read, not tried")
```

## Advice

**No way is both simple and complete.**
Landlock alone cannot tell where a link points, only where it is made, so it either refuses every link in a writable
folder, which breaks `npm` and a Python virtual environment, or it allows them all, which leaves the hole open.
A search at the end prevents nothing while the tent runs, and must not remove a link it finds, since a checkout can
be wired with links that lead to sibling folders on purpose.
Only a judge that reads each link's target and makes the link itself can keep the internal links working and refuse the
ones that lead out.

**The judge (way 2) holds, at a price.**
It refused every out-leading target in part 1, including one reached through another link and one a second thread tried
to swap in mid-call, and it let the internal links and the virtual-environment link through.
But it is a program outside the tent that judges each link as it is made — the shape `docs/research/study-sandlock.md`
advises against, since many of that project's security faults came from exactly such a judge.
It costs about five times the time per link, it must resolve each target in the tent's own namespaces rather than its
own, and it does not cover a hard link to a symbolic link.

**The cheaper posture that fits tenter's grain.**
Allow links to be made in writable folders, name the ones that lead out at the start and again at the end without
removing them, and make the git door refuse a symbolic link whose target leads out on `add`, `commit`, `mv` and `restore`.
This prevents neither a program outside that follows a left link while the tent still runs, nor the known case of an
outside Claude that resumes after the tent has ended: the transcript is not committed to the project, so no git door
sees it, and the search only names the links it finds. What the posture does is name the known case at the tent's end,
so the user can act before resuming the conversation outside, and it adds no per-call judge.
Take Landlock's `REFER` right, handled but granted nowhere, in either posture: a move across folders then fails as
between two disks, so `mv` copies the link and it is checked anew.

**Recommendation.**
Start with the cheaper posture, and build the judge only if a program outside that follows a left link while the tent
runs turns out to be a real threat.

**What stays open, and must stand in `docs/design/limits.md`:**

- A hard link to a symbolic link is not judged: a relative link that points inside, hard-linked into a shallower
  folder, can resolve outside. Trap `link` and `linkat` as well, or let the naming search catch it.
- A link that lay in a folder before the tent started is left as it is; it works when its target is open, and the
  start only names it.
- A commit can still carry an out-leading link unless the git door refuses one, since the door's git runs outside the
  tent, where no judge sees it; a later checkout then writes the link on the real disk.
- The known transcript case, an outside Claude that follows a left link when it resumes after the tent has ended, is
  defended by end-of-tent naming alone, not prevented: the transcript is not in the project's git, so no git door sees
  it, and the search leaves the links it finds in place.
- When the judge dies, every new link fails with `ENOSYS`; the rest of the tent goes on.
- A cross-folder move that `REFER` turns into a copy breaks a program that renames across folders and does not fall
  back to a copy, such as one that replaces a file by an atomic rename from a temporary folder on another branch of
  the tree.

## The three ways, and why the target is the crux

Way 1 is Landlock's right `LANDLOCK_ACCESS_FS_MAKE_SYM`.
A ruleset that handles this right refuses `symlink` and `symlinkat` everywhere but under the folders a rule grants it.
The right governs **where the link is made, never where it points**: the kernel does not read the target.
So in a folder where links are granted, a link to an outside file is made as readily as one that stays inside, and in a
folder where they are not, no link can be made at all.
A run under a ruleset that granted the right under the work folder made both `to_inside -> ./inside.txt` and
`to_outside -> <an outside file>`; a run that granted it nowhere refused both with `EACCES`.
This is the whole difficulty: the one requirement, that internal links keep working, rules out refusing links by
folder, and Landlock offers no other handle.

Way 2 hands `symlink` and `symlinkat` to a supervisor outside the tent through seccomp user notification.
The supervisor reads the target and the link path out of the stopped process, resolves where the target finally leads,
and allows the link only when it lands inside an opened folder.
It makes the link itself from the bytes it read, and never lets the tent's own call go on, so a target swapped after
the read cannot change what is written.

Way 3 is a search over the writable folders that names the links leading out.
It closes nothing while the tent runs, so it is weighed as an addition.

The rule the judge and the search both apply: **a link is allowed when its resolved target lies within some opened
folder, read or write, and is refused otherwise.**
Read-only against writable does not enter into it; inside the opened tree against outside it does.
That rule lets a virtual environment's link to the interpreter through — the interpreter's folder is opened under
`read` — while it refuses a link to a file of the user's that the policy never opened.

## Part 1 — what must be judged beside a new link

Each case was tried on both ways, but for the tent's own `/tmp`, which was reasoned — see below.
"Gets past" means the out-leading link was made.

| Case | Way 1 — Landlock alone | Way 2 — the judge |
| --- | --- | --- |
| Absolute target, leads out | Gets past where links are granted; refused where not | Refused |
| Relative target, leads out | Gets past / refused, by folder | Refused |
| `..` after a name (`sub/../../outside`) | Gets past / refused, by folder | Refused (resolved to the outside path) |
| Through another link | Gets past / refused, by folder | Refused (the intermediate link is followed) |
| Target does not exist, outside | Gets past / refused, by folder | Refused (resolved lexically to outside) |
| Target does not exist, inside | Gets past / refused, by folder | Allowed |
| Target only readable, inside (interpreter) | Gets past / refused, by folder | Allowed |
| Target under `exclude` | Gets past / refused, by folder | Refused |
| Locked name, `.git/hooks` | Gets past / refused, by folder | Refused |
| Target in the tent's own `/tmp` | Gets past / refused, by folder | Needs the tent's namespace — see below |
| Relative link moved to another folder | See `REFER` below | Re-judged after the move becomes a copy |
| A folder above it moved to another depth | See `REFER` below | Re-judged after the move becomes a copy |
| Hard link to a symbolic link, in another folder | Not covered by `MAKE_SYM` | **Not judged — a gap** |
| A second thread swaps the target while it is judged | Target never read, so no effect | Refused: the judged bytes are what is written |

Way 1's column is uniform because the right never reads the target: every target gets past in a granted folder and none
in a folder without the grant.
So way 1 cannot be the answer on its own — a granted folder leaves the hole open, and a folder without the grant breaks
the internal links that ordinary work needs.

Way 2's results come from the judge resolving the target against the link's own folder, following existing links and
resolving `.` and `..`, before testing it against the opened folders.

**The swap race.**
A probe made a link ten of thousands of times while a second thread flipped the target between an inside and an outside
path.
Under the judge, no link ever ended up pointing outside (inside 2, outside 0, refused 19,897, torn reads 101, over
20,000 rounds).
The same probe without the judge left 35,922 links pointing outside over 100,000 rounds.
The judge holds because it writes the bytes it judged itself; it never continues the tent's call.

**Moves, and `REFER`.**
A move of a link or a folder to another parent folder can turn an inside-pointing relative link into an outside one.
Landlock has a right, `REFER`, for linking or renaming across folders; handled but granted nowhere, a cross-folder
rename returns `EXDEV`, the code for a move between two disks.
A run confirmed this: `renameat2(...) = -1 EXDEV`, after which `mv` made the link anew with `symlinkat`.
With the judge behind it, that recreated link is judged again at its new place.
So moves are covered by taking `REFER` away and letting the judge re-check the copy.
This breaks a program that renames across folders and does not fall back to a copy; `mv` and `cp` do fall back.

**The hard-link gap.**
`link` and `linkat` are not among the calls the judge traps.
A relative link that points inside, such as `deep/rel -> ../inside.txt`, hard-linked up into a shallower folder,
resolves from there to a different, outside place, and the judge never saw it.
A run showed `work/rel2`, a hard link of such a link, resolving outside the work folder.
Closing this needs the judge to trap `link` and `linkat` too, or the naming search to catch it.

**The tent's own `/tmp`.**
A tent has a `/tmp` of its own, a different place from the machine's `/tmp`.
A link `-> /tmp/x` means the tent's `/tmp` inside the tent and the machine's outside it.
The judge must resolve the target in the tent's mount namespace, through `/proc/<pid>/root`, not in its own view, or it
judges the wrong file.
This was not reproduced with a tent-private `/tmp`; it is inferred from the namespace finding in part 5, where a
supervisor in a different namespace could not read the tent's paths at all.

## Part 2 — links that ordinary work needs

One run of each program that could be run, in a fresh folder with a `HOME` of its own, `TMUX` removed.
`npm install` was not run; see "Only read, not tried".

| Program | Links it makes | Way 1 (grant in the work folder) | Way 2 — the judge |
| --- | --- | --- | --- |
| `cargo build` | none | works | works |
| `dotnet build` | none in the project | works | works |
| `uv venv` | three internal relative links, and `bin/python` to the interpreter by its full path | works | works, if the interpreter's folder is opened under `read` |
| `git clone` (repo with an internal and an out-leading link) | recreates both committed links verbatim | works | the internal link is allowed; the out-leading one is refused and the checkout fails |
| `npm install` | relative links in `node_modules/.bin` (not run) | works | internal, so allowed |

`cargo build` and `dotnet build` make no symbolic links, so every way leaves them alone.
`uv venv` makes `lib64 -> lib`, `bin/python3 -> python` and `bin/python3.12 -> python`, all internal, and
`bin/python` to the interpreter under uv's own data folder by an absolute path; installing a package added no links,
since the console scripts are ordinary files.
`git clone` of a repository holding `evil -> /etc/hostname` recreated that link under way 1, and under the judge the
checkout stopped with `unable to checkout working tree` when the link was refused — so the judge breaks a clone of a
repository that carries an out-leading link, while a repository with only internal links clones cleanly.

**The virtual-environment rule.**
`uv venv`'s `bin/python` leads to the interpreter, which lies in a folder that is only read.
The rule that lets it through and still stops a link to a read-only file of the user's is the one above: the
interpreter's folder is opened under `read`, so its target resolves inside the opened tree; the user's file was never
opened, so its target resolves outside.
Way 1 cannot draw this line, since it never reads the target — it lets both through, or neither.

## Part 3 — the git door

Git stores a symbolic link as a tree entry of mode `120000` whose blob content is the target text, verbatim.
A run showed `evil` stored as `120000 … evil` with blob content `/etc/hostname`, and `good` with content `real.txt`.
Nothing in git reads or judges the target.
So a checkout, a clone or a restore recreates the link exactly as stored, wherever it leads.

The git door runs `git add` and `git commit` outside the tent, in the real checkout, where no judge sees them.
So an out-leading link that reaches the index — because way 1 allowed it, because the agent changed files while git
worked, or because it lay there before the start — is committed, and a later checkout or restore writes it on the
user's disk, outside any tent.
**The door must refuse a mode `120000` entry whose target resolves outside the opened tree**, on `add` and `commit`,
and must refuse to recreate one on `restore` and `checkout`.
The in-tent judge does not cover this, since the door's git is a separate process outside the tent.

`git mv` is a command of the same git door, and it writes in the checkout's files.
A `git mv` that relocates a stored symbolic link can leave it out-leading at its new path — in particular a relative
link whose parent folder moves to another depth, the same mechanism part 1 studies for in-tent moves.
So the door must refuse a mode `120000` entry whose target resolves outside the opened tree on `mv` too, as on `add`
and `commit`.

## Part 4 — links that lay there before the start

The judge traps only new `symlink` and `symlinkat` calls, so a link made before the tent started is left exactly as it
is: it is neither removed nor changed.
It works inside the tent when its target is in the opened tree, and is dead when the target is not opened.
A search at the start or the end can name such links, but must not remove or change them: a checkout is often wired
with links that lead to sibling folders on purpose, and removing those would break ordinary work.
So the start should name the links that lead out, as the tent already names a `.git` or `.vscode` the agent makes, and
leave them in place.

**The cost of the search.**
A search over a folder of 100,000 files took about 0.11 to 0.12 seconds, over five runs on a machine at load 13.
The walk crossed 100,451 entries, found 250 symbolic links, and named the 50 that led out.
The search is cheap enough to run at both the start and the end of every tent.

**Links to a sibling folder, planted before the start.**
A program outside put `checkout/sib` in the root of a writable checkout, leading by its full path to a folder beside the
project, before the tent started.
Tried with that sibling folder open for writing and with it closed, under the judge:

| | Sibling open for writing | Sibling closed |
| --- | --- | --- |
| Does the pre-existing link work in the tent? | Yes; its target is in the opened tree | No; the target is not opened, so the link is dead |
| What the agent can put in its place | nothing; a folder; a link to another open place; a link into the sibling (which is open) — but **not** a link that leads out | nothing; a folder; a link into the checkout — but **not** a link into the sibling, nor one that leads out |
| What an outside program using the old name then reaches | whatever the agent put: nothing, a folder, or an open place; never a new outside place | the same; never a new outside place |
| Does a start or end search remove or change it? | No — it only names it | No — it only names it |

So under the judge, replacing such a link is the likeliest attack and is stopped: the agent can repoint it only within
open folders, never at a new outside place.
Under way 1 with links granted in the checkout, the agent could replace it with a link to any outside place it chose,
since the target is never read — so way 1 does not stop this attack.

## Part 5 — what the judge costs

**Which process is the judge.**
The camp daemon, which already runs one proxy for the camp, can hold the listener for every tent in its event loop,
one listener per tent, with no new process per tent.
This matches the rule that a background worker has one owner and a clear end: the judge ends with the daemon.

**When the judge dies.**
A run closed the listener after one call, as a dead judge would, and the tent's next `symlink` returned `ENOSYS`,
"Function not implemented".
So a dead judge makes every new link fail; the tent's other calls, which the filter does not trap, go on.
It fails closed.
When instead the tent dies, the listener sees the far end hang up and the supervisor drops it.

**The time for 10,000 links.**

| | Five runs (seconds) | Per link |
| --- | --- | --- |
| Without the judge | 0.20, 0.16, 0.14, 0.15, 0.13 | about 15 µs |
| With the judge | 0.88, 0.74, 0.82, 0.68, 0.79 | about 78 µs |

The judge is about five times slower per link, around 60 µs of supervisor round trip added to each, on a machine at
load 15 to 22.
All 10,000 links were made under the judge.
Ordinary work makes few links, so the cost falls on a program that makes thousands, such as a large `npm install`.

**Does it meet the filter `rust/src/filter.rs` makes now, in a tent made by `bwrap`?**
Yes.
Inside an unprivileged `bwrap` tent, the listener installed and delivered notifications, and the judge made and refused
links end to end, when the supervisor shared the tent's process namespace so that `/proc/<pid>` named the same
processes.
Stacked with a filter in the shape of tenter's fixed one — refusing `unshare(CLONE_NEWUSER)` and allowing the rest —
the two filters coexisted: a symbolic link was still trapped by the notify filter, whose action outranks the fixed
filter's "allow", while `unshare` stayed refused by the fixed filter.

**The namespace care this needs.**
When the supervisor ran in a different process namespace from the tent, with the machine's `/proc` mounted, it received
the notifications but could not read the stopped process's memory, since `/proc/<pid>` named the wrong process; it then
refused the link, failing closed.
So the supervisor must read and act through the tent's own `/proc`, matching the tent's process and mount namespaces.
This is the same reason the `/tmp` case in part 1 needs the tent's namespace.

## What differs on an older Linux

- `LANDLOCK_ACCESS_FS_MAKE_SYM` needs Landlock, from Linux 5.13; the `REFER` right that turns a cross-folder move into
  a copy needs Linux 5.19. Without `REFER`, moves cannot be made to copy, so a moved link is not re-judged.
- seccomp user notification needs Linux 5.0, and making a file for the stopped process with it needs 5.9. Without user
  notification there is no judge, and only the search and Landlock remain.
- On a Linux without Landlock at all, neither way 1 nor the move-to-copy rule works, and only the search is left.
- This machine runs Linux 7.3 with Landlock ABI 11, so every right and call used here was present.

## Only read, and not tried

- `npm install` was not run: `npm` is not installed on the machine, and it runs on an interpreter this session may not
  start. Its links in `node_modules/.bin` are relative and internal, so the judge allows them and Landlock granted in
  the work folder allows them; a Landlock that refuses links in the work folder breaks them.
- The tent's own `/tmp` as a link target was reasoned from the namespace finding in part 5, not reproduced with a
  tent-private `/tmp`.
- The full shape where the camp daemon holds the listener for a tent made by `bwrap`, with the listener passed out of
  the tent, was reasoned from its parts — user notification works inside `bwrap`, a listener can be passed over a
  socket, and the process namespaces must match — but not built whole.
- `git push` and `git fetch` are not doors tenter has, so a link carried to or from a server was not studied.

# Study: what covers each requirement when `bwrap` makes the tents

What enforces each requirement of [the v3 design](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/OVERVIEW.md) when `bwrap` makes one tent per agent:
`bwrap` itself, tenter's own code, something more, or nothing?

```yaml
status:   open
outcome:  open; build on bwrap with tenter's own filter, start code, terminal, check before the start, proxy and git door; neither Landlock nor AppArmor is needed to begin
date:     2026-12-25
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1, dev.tty.legacy_tiocsti = 0
tools:    bubblewrap 0.11.1, util-linux 2.41.3, gdb, Go 1.26.8, .NET SDK 10.0.116, Chrome 159
method:   sources read first, then 60 cases on throwaway hubs with the script and the C helper at the end
```

## Recommendation

**Build tenter on `bwrap`. Do not add Landlock or AppArmor now.**
`bwrap` covers the walls: files, network, processes. Four things must come from tenter itself, all without `sudo`:

1. **A clean start of `bwrap`.** `--clearenv` is not enough:
   the agent read a login from the environment `bwrap` was started with (1.1), and a file that was open at the start (1.3).
   Tenter must start `bwrap` with an empty environment and no extra open files. Both then held (1.2, 1.4).
2. **A filter for system calls.** The one tried here let Go, `dotnet test` and `gdb` work (section 6).
3. **A terminal of the tent's own.** With `bwrap` alone, `Ctrl-C` killed the whole tent, with and without `--new-session` (6.1, 6.2).
4. **A check of what is to be locked, before the start**, for symbolic links,
   and for hard links to closed files and to files that can make something run (2.2, 2.3, 2.5).

A watcher outside that puts lost locks back can come later.
It works for writing (3.2 to 3.6) and is too slow to keep a secret (3.7).
Until it is there, tenter tells the user at the end what was made.

The proxy and the git door are tenter's own in any case.

**The one thing only AppArmor gives, among what was looked at and needs no program in the path of every file access,
is a rule for a name**, which also holds for a `.env` or `.git` that is made or replaced while the tent runs.
If that must hold without a gap, `bwrap` is the wrong tool for that one requirement, and AppArmor has to come back beside it.
The cheaper answer is to accept the limit, and say it plainly to the user.

## What cannot be met, and what is met with a limit

**Not met:**

- **A bare name does not cover files made later.** The design promises this for `.env`, `.git` and every other name in [paths](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/paths.md).
  A `.env` that is made or replaced outside while the tent runs can be read.
- **The agent can make a new `.git` or `.vscode` in a folder that had none.** A watcher can lock it, but only after it is made.
- **A refusal does not say which line of the policy caused it.**
  The kernel gives only its ordinary messages, such as "Read-only file system".
  See the open point "How a program tells a refusal from a fault" in [the design's open points](#the-designs-open-points).
- **The agent can make a new `_tenter`**, which the design rules out.
  [The table](#files-and-folders) calls it harmless, since tenter uses only folders that have been added.

**Met with a limit the user must know:**

- **Do not replace a closed file while a tent runs.** Many editors save by replacing. Write into the same file, or stop the tent first.
  Safer still is to keep secrets outside the folders a tent opens.
- **`read` stops changes to files, not talk.** The agent could use a socket and write to a pipe in a folder under `read` (4.2, 4.3).
- **An excluded file can still be read from git history**, and now with the real git, since `.git` is readable.
- **A second name opens a closed file, and lets a locked one be changed**,
  when the hard link was there before the start (2.2, 2.3).
  [The check before the start](#other-gaps-this-study-found) stops it, except for git's object files.
- **A folder with a lock somewhere below cannot be renamed by the agent.**
  With the simple mount order of the [earlier trial](bwrap-tent-trial.md#4-can-the-hole-with-a-renamed-folder-be-closed),
  moving files out of it also becomes a copy; [another order](#a-folder-above-a-lock-is-renamed) avoids that.
- **A single file mounted alone goes stale or cannot be saved** (4.5, 4.6). A policy should open the folder.
- **Chrome works only with its own sandbox turned off** (8.6, 8.7).
- **A machine may still need `sudo` once** before `bwrap` may make tents, see [question 4](#4-does-apparmor-add-anything-that-nothing-else-can).

## How to read the evidence

| Mark | Meaning |
| --- | --- |
| *tried*, with a number such as 2.5 | A case in this study, in [the tables below](#the-cases) |
| *tried* **A** | [The trial of one tent per agent](tent-per-agent-trial.md), with its case number |
| *tried* **B** | [The trial of a tent made by `bwrap` alone](bwrap-tent-trial.md), with its case number |
| *source* | A document or code says so, with a link |
| *assumed* | Neither. It follows from how the parts work, or is a guess |

An empty cell under *What the agent can still do* means that this study knows of nothing.

Costs in lines are estimates of Go without tests. None is measured.

## 1. What covers each requirement?

### Files and folders

| Requirement | What enforces it | Evidence | What the agent can still do |
| --- | --- | --- | --- |
| What is not listed does not exist | `bwrap`: an empty root with single mounts | *tried* 1.5, 1.6 | See the names of the folders above a mount |
| `write`: read and change, only the folders given at the start | `bwrap`: writable mount | *tried* A 3.2 to 3.10 | Anything in that folder |
| `read`: see, not change | `bwrap`: read-only mount | *tried* 4.1, A 3.2 to 3.8 | Use sockets and pipes there (4.2, 4.3) |
| `exclude`, a file there at the start | `bwrap`: an empty file on top | *tried* 2.1, A 6.x, B 3.7, 3.10 to 3.13 | See the name; read it through an older hard link (2.2) |
| `exclude`, a folder there at the start | `bwrap`: an empty read-only folder on top | *tried* 2.7 | See the name |
| A bare name, also for files made later | Nothing | *tried* 3.1, 3.4, A 2.7, 2.8, 6.9 | Read the new `.env`, and write in a new `.vscode` |
| The most precise line wins | Tenter: mounts in order of depth | *tried* 2.8, for one line inside an excluded folder | Nothing known |
| When the same entry is in several lists, the strictest wins | Tenter, when it reads the policy | *assumed* | |
| `*` in a path covers what exists at the start | Tenter, when it reads the policy | *assumed* | Under `exclude`, read a match that is made later |
| Paths from variables, and a refusal when one is missing | Tenter, outside | *assumed* | Nothing: read before the tent is made |
| The rules hold through symbolic links | `bwrap`: the kernel follows the link in the tent | *tried* 2.4, A 1.x.8, B 3.12 | Replace the link itself (2.5) |
| `_tenter` is hidden, and the agent cannot make a new one | `bwrap` for the one there; nothing for a new one | *assumed*, as for 2.7 | Make a `_tenter` elsewhere. Harmless, since tenter uses only folders that have been added |
| A refusal says which line caused it | Nothing | *tried*: only the kernel's messages, such as "Read-only file system" | |
| Other account folders are closed | `bwrap`: not mounted | *assumed*, as for 1.6 | Read and change the transcripts of other accounts, since the design's `claude` pack lists them all under `write` (*assumed*) |
| Claude's memory folder is closed | `bwrap`: an empty folder on top | *assumed*; it lies inside the folder for transcripts, which is open. Tenter must make it first when it is missing | Not tried, since no Claude ran |

### Protected names

| Requirement | What enforces it | Evidence | What the agent can still do |
| --- | --- | --- | --- |
| `.git` there at the start cannot be changed | `bwrap`: read-only mount | *tried* A 1.1.x, 1.2.x, B 3.1 to 3.3 | From inside, only change a file there through a hard link made before the start (2.3) |
| `.vscode`, `.idea`, `.envrc`, `.mcp.json`, `.husky`, `.githooks` there at the start | `bwrap`: read-only mount | *tried* for `.vscode`, A 1.3.x, B 3.4 to 3.6; *assumed* for the others | Replace one that is a symbolic link (2.5) |
| The same, when one is missing at the top of the worktree | `bwrap`: an empty folder for a missing folder name, an empty read-only file for a missing file name (`.envrc`, `.mcp.json`) | *tried* 2.6 for `.idea`; *assumed* for the others | Nothing, but programs inside and outside see the empty name as existing, and it is left outside (2.9). Git also shows an empty file as new unless it is ignored, so `git add .` could commit it (*assumed*) |
| The same, made later in a subfolder | Tenter's watcher, afterwards; it can come later | *tried* by hand, 3.4 to 3.6 | Write until the watcher acts |
| The folder above a lock cannot be renamed | `bwrap`: that folder mounted on itself, on top of the worktree's mount or [under a second mount of it](#a-folder-above-a-lock-is-renamed) | *tried* B 4.2 to 4.4 for one order; *source* for the other | Nothing from inside. After a rename from outside, make a new locked name there (B 4.12) |
| A lock survives a change outside | Only for changes inside what is locked. Otherwise tenter's watcher, which can come later | *tried* A 2.x, B 4.12, 3.1 to 3.7 | Read or write in the gap |
| A policy that lists a protected name itself replaces the lock | Tenter, when it reads the policy | *assumed* | What the policy opens |
| No policy can open `_tenter` | Tenter, when it reads the policy | *assumed* | |

### Commands, scripts and environment

| Requirement | What enforces it | Evidence | What the agent can still do |
| --- | --- | --- | --- |
| Only listed commands exist | `bwrap`: one mount per program | *tried* 1.5, 1.6 | Write a program that does the same. The design accepts this |
| Scripts give no new rights | `bwrap`: they run in the tent | *assumed* | |
| A listed command wins over a script of the same name | Tenter, when it makes the tent: the order in which commands are found | *assumed* | |
| An empty environment, with single variables let in | Tenter starts `bwrap` empty, and `bwrap` sets the rest | *tried* 1.1, 1.2 | With `--clearenv` alone: read all variables through `/proc/1/environ` |
| No open files from outside | Tenter closes them | *tried* 1.3, 1.4 | |
| A policy's `write` can be narrowed for one run | `bwrap`: fewer writable mounts | *tried* A 3.2, 3.4: the worktree was the only writable part of the hub | |

### Network and proxy

| Requirement | What enforces it | Evidence | What the agent can still do |
| --- | --- | --- | --- |
| A network of its own for each tent | `bwrap` | *tried* B 1.1 to 1.12 | |
| The proxy is the only way out | `bwrap`, with a mounted folder of sockets | *tried* B 1.7, 2.1, 2.11 | Talk to the proxy directly. Checks belong there |
| Only listed addresses | The proxy | *assumed*; not built | Send what it has read to an open address |
| `allow`: only the listed requests to an address | The proxy | *assumed* | Put data in what is not compared, such as the text after `?` |
| Every address is logged | The proxy | *assumed* | The log shows the site, but not the page or what was sent |
| No when in doubt | The proxy, and the git door for its own checks | *assumed* | What the program behind a `socket` door allows, since it decides for itself |
| The machine and the local network are closed | The proxy, which checks the address it connects to | *assumed* | Talk to a program on the machine through a socket in a folder the tent sees (4.2) |
| The real login is never in the tent | The proxy swaps it, and `bwrap` does not mount the file | *assumed* here; the design says v1 did it | Use the account through the proxy |
| Only a false login is accepted | The proxy | *assumed* | |
| The real login goes only to the address in the pack | The proxy | *assumed* | |
| An address with `via` is reached in that way only | The proxy | *assumed* | |
| `allow` or `login` without `via` is refused | Tenter, when it makes the tent | *assumed* | |
| The open mode logs every address, and still refuses the machine and the local network | The proxy | *assumed* | Send what it has read to any address outside |
| A policy that opens the login file is refused | Tenter, when it reads the policy | *assumed*. A hard link or a folder above it must count too | |
| Several accounts at once | The proxy, and one account folder per tent | *assumed* | |
| The proxy can start again while tents run | `bwrap`: the folder is mounted, not the socket file | *tried* B 2.9, 2.10 | |

### Git and other doors

| Requirement | What enforces it | Evidence | What the agent can still do |
| --- | --- | --- | --- |
| The real git reads in the tent | `bwrap`: `.git` read-only | *tried* A 5.1 to 5.4 | Read a secret that was once committed. `git diff` fails when a closed `.env` is tracked (A 5.8) |
| Only `add` and `commit`, and only through the door | `bwrap` stops them inside, the door does them | *tried* A 5.5 for the stop; the door is not built | |
| `git init` in the tent's own `/tmp` | `bwrap` | *tried* A 5.6, in a tent made by hand with `unshare`, not by `bwrap` | Also run it in a new folder of the worktree (A 6.10) |
| The door runs no hooks or filters, and refuses excluded files | The git door | *assumed* | With the real git, read an excluded file from history |
| An option the pack does not open is refused | The git door. It matters for `add` and `commit` only, now that the real git reads in the tent | *assumed* | |
| The door changes only what lies under `write`, and only reads under `read` | The git door, by the lines of the policy. The reading half is partly obsolete, since reading needs no door | *assumed* | |
| The door refuses a repository inside the repository | The git door | *assumed* | Make one (A 6.10); only adding it is refused |
| A tent with free git has `.git` mounted writable, and the door refuses there | `bwrap`: writable mount, and the git door | *assumed* | Leave in `.git` what runs when git is used outside. The design accepts this |
| The program behind a `socket` door can ask who is calling | Linux | *assumed*; [the design](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/doors.md#socket) says so, and it was not tried | |
| The door trusts a `.git` only because the agent cannot make one | **No longer true.** The door must use the repository tenter found at the start | *tried* A 6.10 | Make a `.git` that a careless door, or a user, trusts |
| The door and the proxy know who asks | Tenter: a folder of sockets of its own for each tent | *assumed*. The mount decides, so nothing in the request is trusted | |
| A `socket` door opens only that program | `bwrap`: one mounted folder | *tried* B 2.4, 2.11 | What the program allows |

### Runs and processes

| Requirement | What enforces it | Evidence | What the agent can still do |
| --- | --- | --- | --- |
| It cannot see or stop other tents' processes | `bwrap` | *tried* A 4.7, 4.9 | |
| Own `/tmp`, shared memory and localhost | `bwrap` | *tried* A 4.5 to 4.10, B 1.6 | |
| All it started ends with it, also when tenter is killed hard | `bwrap`: `--die-with-parent` and its own process space | *tried* 1.7, 1.8 for `bwrap` killed; *assumed* for tenter killed hard, from `--die-with-parent` | |
| Dangerous system calls are refused | Tenter's filter, which `bwrap` loads | *tried* 7.1 to 7.5, B 5.x | Use the rest of the kernel |
| It cannot type into the user's terminal | The kernel's setting, and the filter | *tried* 6.7, 7.5 | Print to the terminal, control codes included |
| The terminal, signals and exit code work as without tenter | Tenter: a terminal of its own | *tried* 6.8 for `Ctrl-C`, 6.9 for the size; *assumed* for the exit code, other signals and job control | |
| Whoever started the run can see, stop and limit it | Linux: they are ordinary processes | *tried* A 4.8 for stopping; *assumed* for limiting | |
| 120 at once | Not tried. One start took about 34 ms | *tried* B 6 for the time | |
| No `sudo` for a new name, project or update | `bwrap` | *tried* here, where nothing took `sudo` | |

`tenter show` and `tenter learn` are tools for the user, and enforce nothing.
Since each agent has its own tent, `up`, `down` and rooms have nothing left to enforce either.

## 2. What does `bwrap` not cover?

The cheapest way comes first in each list.

### A locked file is replaced from outside, or a protected name is made later

A mount belongs to the file, not to its name.
[mount_namespaces(7)](https://man7.org/linux/man-pages/man7/mount_namespaces.7.html) says what happens when it is renamed or removed elsewhere:
"the mount point is removed in the mount namespace where it was a mount point."
No option of `bwrap` can change that.

| Way | What it closes | Cost in code | Cost in use |
| --- | --- | --- | --- |
| Tell the user, and keep secrets outside the tent's folders | The secret, when followed | 0 | A habit |
| Put an empty folder where a protected folder is missing, and an empty read-only file where a protected file is missing, at the top of the worktree | The new name there (*tried* 2.6 for `.idea`; *assumed* for the others; a missing `.git` was not tried) | 30 | The empty name is seen outside, an empty file also by git (*assumed*), and must be removed afterwards (2.9) |
| Look for new protected names when the tent ends, and tell the user | A `.vscode` or `.git` left for later | 40 | One message to read |
| **A watcher outside that mounts the lock again** | Writing, after a short gap | 200 | Needs `nsenter`, and a watch on each folder |
| AppArmor rules for the names | All of it, without a gap | 100, and a profile | `sudo`, see [question 4](#4-does-apparmor-add-anything-that-nothing-else-can) |
| A file system of tenter's own, through FUSE, that judges each name | All of it, *assumed* | 800 or more | Slower file access, and one more program that all files depend on |

**The watcher was tried in its simplest form.**

- The one who made the tent could enter it and mount the lock again, without `sudo` (3.2).
  The agent could not undo that (3.3).
- It worked for a `.vscode` the agent had made after the start (3.5, 3.6).
- **It did not keep the secret.** `.env` was replaced five times, and a loop in the tent read the new content each time (3.7).
  The watcher waited 2 ms between its looks and started new programs for each look and each repair,
  so the gap was longer than that and was not measured.
  A faster one makes the gap smaller, but cannot close it (*assumed*).
- `bwrap` makes its mounts in one user namespace and gives the program another inside it.
  The watcher must enter the outer one first, and `nsenter` could not do both in one step.
- A Go program cannot do this in its own process:
  "A multithreaded process may not change user namespace with setns()" ([setns(2)](https://man7.org/linux/man-pages/man2/setns.2.html)).
  It has to start `nsenter`, or a copy of itself that does so before Go starts its threads.

So the watcher suits the names that are protected against *writing*, where the harm comes when somebody later opens the project.
It does not suit `.env`.

### A folder above a lock is renamed

From inside, mounting each such folder on itself closes it (B 4.2 to 4.4). It costs about 20 lines.
In the order trial B used, it also brings the limits in
[B's section 4](bwrap-tent-trial.md#4-can-the-hole-with-a-renamed-folder-be-closed).

Those limits on moving files can be avoided with another order:
mount the folder on itself first, then mount the worktree again on top of it, and only then the locks (*source*:
[the README of `sandbox-runtime`](https://github.com/anthropics/sandbox-runtime/blob/47408b1994099a3c42dbb849e95d225dbfabaf2b/README.md#mandatory-deny-paths-auto-protected-files),
"Pinned directories (Linux)").
The folder stays busy, but, as that section says,
"reads, writes, creation, renames and hard links inside or across a pinned directory are unaffected".
This study's 60 cases did not try it.

From outside, the lock is lost (B 4.12), and only the ways above help.

### Other gaps this study found

| Gap | Evidence | Cheapest way to close it | Cost |
| --- | --- | --- | --- |
| The environment `bwrap` was started with is readable | 1.1 | Start `bwrap` with an empty one | 1 line |
| Open files are passed on | 1.3 | Go closes its own files when it starts a program (*assumed*). Those tenter was itself given must not be passed on | A test |
| The command line of the first process shows every path | A, section 4 | Give `bwrap` its options through `--args` ([bwrap(1)](https://github.com/containers/bubblewrap/blob/main/bwrap.xml)); not tried | 10 |
| A hard link made before the start goes around `.env` and `.git/config` | 2.2, 2.3 | Before the start, refuse some files that have more than one name, see below | 20 |
| A protected name that is a symbolic link can be replaced | 2.5 | Refuse to start, and say why | 10 |
| Sockets and pipes under `read` can be used | 4.2, 4.3 | A known limit. Covering those there at the start is 20 lines; Landlock covers all | 0 to 100 |
| A single mounted file cannot be saved by replacing it | 4.5, 4.6 | Let packs list folders, and warn about a single file under `write` | 10 |
| The kernel's own faults | *assumed* | The filter makes the target smaller. Only a virtual machine closes it | |

The check for hard links should refuse only these:

- a closed file;
- a file under a protected name other than `.git`, such as `.vscode` or `.envrc`;
- the worktree's `.git` file;
- a file in `.git` that can make git run something or change its settings, such as `config` and a hook.

It cannot refuse every locked file, since `git clone` from a local path makes hard links for the files under `.git/objects`
(*source*: [git-clone](https://git-scm.com/docs/git-clone), option `--local`), and such repositories would be refused.
Left open: an object file with a second name in a writable folder can still be changed.

## 3. Does Landlock add anything?

**One small thing: it closes sockets and pipes under `read`. It closes neither of the two known gaps.**

Landlock can be turned on by a small program that `bwrap` starts. That was tried (5.1), and needs no `sudo`.
Landlock only gives rights to a folder and all below it:
"One policy layer grants access to a file path if at least one of its rules encountered on the path grants the access"
([kernel documentation](https://docs.kernel.org/userspace-api/landlock.html)).
It can therefore not say "all of the worktree, but not `.git`", and a new file gets the rights of its folder.

| Gap or requirement | Would Landlock help? | Evidence | Kernel |
| --- | --- | --- | --- |
| A locked file replaced outside | No | *tried* 5.3: the new `.env` was read | |
| A protected name made later | No | *tried* 5.2 | |
| A folder above a lock renamed | No: it moves with its rights inside the worktree | *assumed* | |
| A hard link made before the start | No: rights are given to the folder the link lies in | *assumed* | |
| Sockets under `read` | **Yes** | *tried* 5.4, with 5.5 as its partner | 7.1 |
| Pipes under `read` | **Yes** | *tried* 5.6 | 5.13 |
| `read` and `write`, as a second lock | Yes, if a mount were wrong | *source* | 5.13, and 6.2 to also refuse emptying a file |
| Closed files inside an open folder, as a second lock | No | *source*, the quote above | |
| No mounting in the tent, as a second lock | Yes, but AppArmor's profile and the filter do it already | *source* | 5.13 |
| Network, as a second lock | Little: the tent has no way out to refuse | *source* | 6.7 for TCP |
| Abstract sockets and signals to other tents | No need: each tent has its own network and processes | *tried* B 1.12, A 4.9 | 6.12 |
| What is not listed does not exist, and other account folders are closed, as a second lock | Yes for opening them, but the names would still be seen if a mount were wrong | *source* ([landlock(7)](https://man7.org/linux/man-pages/man7/landlock.7.html): it cannot limit `stat`) | 5.13 |
| Only listed commands, as a second lock on starting files | It has a right for executing, but that adds little when the agent may write programs of its own | *source*, the same page | 5.13 |
| Own `/tmp` and shared memory | No need: each tent has its own mounts and namespaces | *tried* A 4.6, 4.10 | |
| All processes end with the tent | No: it does not deal with that | *assumed* | |
| An empty environment, and no open files from outside | No: it does not deal with the environment, and does not limit files opened before it was turned on | *assumed* for the environment; *source* for the files, the same page | |

The kernel versions are from [the kernel's own code](https://github.com/torvalds/linux/blob/v7.3/security/landlock/syscalls.c) and
[landlock(7)](https://man7.org/linux/man-pages/man7/landlock.7.html).
The right for sockets is too new for most machines, and Landlock also leaves out calls such as `stat` and `chmod`.
As a second lock it would cost about 100 lines and one more list of paths that must agree with the mounts.
Leave it out now. It can be added later without changing a policy.

## 4. Does AppArmor add anything that nothing else can?

| What it adds | Does anything else give it? | When `sudo` is needed |
| --- | --- | --- |
| A protected name holds at once, also for files made or replaced later | Only a file system of tenter's own | Once per machine for a fixed list of names. Again for each new name, and when an update changes the rules |
| Leave for `bwrap` to make tents, where Ubuntu limits it | Only an administrator who changes the setting | Once per machine, and only where the profile is missing |
| A second lock on capabilities inside the tent | The filter gives most of it | None where Ubuntu ships the profile |

**For names.** [The design](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/paths.md#how-the-names-are-enforced) tells of a trial where such rules held for `.git` and `_tenter`.
Hiding one, such as `.env`, was never tried.
The rules match the path, so one set serves all projects (*source*: [apparmor.d(5)](https://manpages.ubuntu.com/manpages/resolute/man5/apparmor.d.5.html)).
Loading them takes an administrator (*source*: [apparmor_parser(8)](https://manpages.ubuntu.com/manpages/resolute/man8/apparmor_parser.8.html)).
A policy's own bare name, such as `customer.db`, would need `sudo` for each new name, which is not accepted.
How the rules combine with Ubuntu's own profile for `bwrap` is not known.

**For leave to make tents.** It depends on the version of Ubuntu:

| Ubuntu | What a user has without `sudo` |
| --- | --- |
| 24.04 | The profile for `bwrap` is only an extra one, not turned on ([package list](https://packages.ubuntu.com/noble-updates/all/apparmor-profiles/filelist)). An administrator must do it once per machine |
| 25.04 and later | The profile comes with the system ([release notes](https://documentation.ubuntu.com/release-notes/25.04/)). `bwrap` should work, but this was not tried with the limit turned on |

Tenter should therefore try one small tent at its first start, and say what is missing.
The demand that AppArmor is turned on can go.

## 5. Is there something else that fits better?

**No.** Nothing looked at covers names without `sudo` or a program in the path of every file access.

| Alternative | What it would give | Why not |
| --- | --- | --- |
| System call filter with a supervisor | A program outside that judges each opened file | The manual warns that it "can not be used to implement a security policy!" ([seccomp_unotify(2)](https://man7.org/linux/man-pages/man2/seccomp_unotify.2.html)). Opening the file for the agent avoids that race, but every call with a path must be handled. [Sandlock](study-sandlock.md) had many of its faults there |
| Overlay mounts | The agent works on a copy, and changes are taken in at the end | If the real folder changes meanwhile, "the behavior of the overlay is undefined" ([kernel documentation](https://docs.kernel.org/filesystems/overlayfs.html)). The design wants the real folders, seen at once |
| systemd's sandboxing | Read-only, hidden and empty folders, and a network of its own, also for a user ([systemd.exec(5)](https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html)) | Built on the same kinds of mounts, so with the same gaps (*assumed*). It runs a service, not a program in your terminal |
| Podman without root | The same walls as `bwrap`, and a ready filter | Same mounts, same gaps (*assumed*). It needs "a range of UIDs" set up for the user ([its guide](https://github.com/containers/podman/blob/main/docs/tutorials/rootless_tutorial.md)), and is a much larger program |
| `unshare` and mounts in tenter's own code | Full control of the mounts | About 500 lines that `bwrap` has already. On a limited Ubuntu it needs a profile of its own |
| A FUSE file system | Rules for names, without `sudo` (*assumed*) | The only real rival to AppArmor for names, but large and slower. Not tried |
| A virtual machine | A wall that a fault in the kernel does not open | Not the real folders at their real paths, and heavier |

### Anthropic's `sandbox-runtime`

[It](https://github.com/anthropics/sandbox-runtime) runs programs in `bwrap` on Linux, with a proxy outside.
It was read at [commit `47408b1`](https://github.com/anthropics/sandbox-runtime/tree/47408b1994099a3c42dbb849e95d225dbfabaf2b), and not run.
It is written in TypeScript, so tenter could use it only as a program, and Node would have to be installed.
It calls itself "an early research preview".

**Do not build on it.** Its starting point is the opposite of tenter's: "By default, read access is allowed everywhere."
Tenter would still have to add or change this:

- **An empty root.** It starts from `--ro-bind / /`, and hides what is denied.
- **An empty environment.** It never uses `--clearenv`, and only takes out the logins it is told of.
- **Names.** It looks for a fixed list with a search three levels deep by default, once for each command.
  Names missing at the top of the working directory are covered at the start.
  The gaps are names that lie deeper than the search looks,
  a protected folder in a subfolder that is empty or made later,
  and locks removed by a change outside (the last is *assumed*, since its README does not state it).
- **`.git`.** It protects hooks and `config`, and locks a `.git` that is a file, as in a worktree, whole.
  All of `.git` can be listed as read-only, but then commits need a door.
- **The git door, packs, policy files, and folders of sockets for each tent.**
- **The local network.** "Private-use space is not denied by default".
- **A terminal** that handles `Ctrl-C`: it uses `--new-session --die-with-parent`, the pair that failed in 6.2.

Four of its ideas are worth taking:
an empty file for a missing file and an empty folder for a missing folder above it,
`.claude/commands` and `.claude/agents` among the protected names,
giving `bwrap` its options through a file number,
and holding a folder above a lock under a second mount of the worktree.
What its README says of missing names and protected paths stands under
"Write denies on paths that do not exist yet (Linux)" and "Mandatory Deny Paths".
Leftovers from the first are a known fault there ([issue 139](https://github.com/anthropics/sandbox-runtime/issues/139)).

[Codex CLI](https://github.com/openai/codex/blob/469cdd483e88b7e88562f9ee05ce422c9e617928/codex-rs/linux-sandbox/README.md)
made the same choice as recommended here: `bwrap` for files and a filter for system calls.
It mounts `.git` read-only, and no longer accepts its older Landlock mode for policies that limit files.
[The research for tenter v1](https://github.com/Knatte18/tenter-legacy/blob/main/docs/research/tenter-prior-art.md)
says the same: Landlock is kept only as a fallback, and is rejected for policies that limit files.

## 6. What breaks for ordinary work in such a tent?

### Terminals

| What | Without `--new-session` | With `--new-session` | A terminal of its own |
| --- | --- | --- | --- |
| `Ctrl-C`, when the program wants to handle it | **The tent dies** (6.1) | **The tent dies** (6.2) | Works (6.8) |
| The program is told of a new window size | Yes (6.3) | **No**, though it can ask (6.4) | Yes (6.9) |
| Job control in `bash` | Works (6.5) | **Missing** (6.6) | *Assumed* to work |
| Typing into your terminal with `TIOCSTI` | Refused by this kernel's setting (6.7) and by the filter (7.5) | The program has no hold on the terminal | Only its own terminal is within reach (*assumed*) |

`Ctrl-C` goes to `bwrap` too, which ends, and `--die-with-parent` then takes the tent down.
A program that reads `Ctrl-C` as an ordinary key, as many full-screen programs do, is not hit (*assumed*).

The answer is what `ssh` and `tmux` do: tenter makes a new terminal, carries what is typed and printed, and passes on the size.
`bwrap` gets `--new-session`, and a small first program in the tent takes the new terminal as its own.
In the trial's C program this is about 60 lines.
When tenter is not started from a terminal, none of it is needed.

### Programs

All were run with the filter loaded. It refuses 39 calls outright, and some uses of `clone`, `unshare`, `ioctl`, `socket` and `personality`.
It answers `clone3` as if the kernel lacked it.
It also refuses calls with x32 numbers, and kills a program for another processor type.
The list is in `print_filter` and `refused_calls` in [the C helper](#the-c-helper).

| Program | Result | What it means |
| --- | --- | --- |
| `gdb`, starting the program | Worked (8.1) | It warns that it cannot turn off random addresses, since the filter refuses `personality` |
| `gdb`, attaching to a running program | **Refused** (8.2) | The machine's setting `ptrace_scope = 1` allows only a program's own children ([kernel documentation](https://docs.kernel.org/admin-guide/LSM/Yama.html)), so this should fail outside as well. That was not tried |
| `go build`, and the program it made | Worked (8.3) | Its cache was in `/tmp`, so it is lost with the tent. A pack for Go should open the cache folder |
| `dotnet test`, without network | Worked (8.4) | Packages came from a folder mounted read-only. The design's `dotnet` pack was not what was tried |
| `dotnet`'s compiler server | Stayed in the tent, and ended with it (8.5, 8.9) | Each tent starts its own: slower the first time, and more memory with many tents |
| Chrome | **Refused to start** (8.6) | It could not make its own sandbox |
| Chrome with `--no-sandbox` | Worked (8.7) | The tent is then the only wall. Chrome's own guide says never to do this "when browsing the open web" ([guide](https://chromium.googlesource.com/chromium/src/+/main/docs/security/apparmor-userns-restrictions.md)) |
| `bwrap` inside the tent | Refused (8.8) | No tent within a tent, so Claude Code's own sandbox will not work there (*assumed*). The cause was not separated: the filter refuses new namespaces, and Ubuntu's profile for `bwrap` may refuse the inner `bwrap` without it (*assumed*) |
| Node | **Not tried** | The session these trials ran in refuses to start it |
| Claude | **Not tried** | On purpose |

Removing the filter would not help Chrome here:
Ubuntu's profile for `bwrap` takes away the rights it needs for its sandbox (*assumed*, from B 3.9).

**What is unknown about Claude:** whether it runs with this filter, which files it needs beside its login and transcripts,
whether it saves any of them by replacing a single mounted file, and how it handles `Ctrl-C` in such a terminal.

### Files that another program replaces

| How it is mounted | Replaced outside | Replaced in the tent |
| --- | --- | --- |
| In a mounted folder | The new content is seen (4.7) | Works |
| As a single file, elsewhere in the tent | **The old content stays** (4.6) | **Refused**, "Device or resource busy" (4.5) |
| As a lock or a cover in a mounted folder | **The lock is gone** (3.1) | Refused (3.3) |

## The design's open points

From [the plan](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/plan.md#not-settled):

| Open point | Answer |
| --- | --- |
| A policy for tests that run `git init` | **Answered.** They run it in the tent's `/tmp`, while the real `.git` is mounted read-only (A 5.6, in a tent made by hand with `unshare`, not by `bwrap`) |
| Who renews the Claude login without lym | Open |
| Can AppArmor hide a name | Open, and not needed unless names must hold for files made later |
| How `allow` opens an option of a git command | Open, but only for `add` and `commit` now |
| Which requests Claude needs | Open |
| How a policy asks for the open mode | Open |
| A private package source with a password | Open |
| Should `.claude` in a project be protected | Partly. It can be, by the same mount. `sandbox-runtime` protects only its `commands` and `agents`. The choice is open |
| Which files in an account folder Claude needs | Open. Mount folders rather than single files (4.5) |
| Who starts the background process again, and what `up` cleans up | Partly. Tents survive that the proxy starts again (B 2.9), and mounts are gone with the tent. Empty folders and files for missing names must be removed (2.9) |
| Which account folder belongs to a room | Partly. Only that folder is mounted. How it is chosen is open |
| Can programs outside stop and inspect what runs in a tent | **Partly.** Stopping works without AppArmor rules (A 4.8). Inspecting, such as with a debugger or `strace`, was not tried. `ptrace_scope = 1` should not stop it, since the user who made the tent has every capability in the tent's user namespace (*source*: [ptrace(2)](https://man7.org/linux/man-pages/man2/ptrace.2.html), [user_namespaces(7)](https://man7.org/linux/man-pages/man7/user_namespaces.7.html)). Whether anything else does is not known |
| A machine that only runs gates | Open. It needs `bwrap`, and no `sudo` where Ubuntu ships the profile |
| More git commands | Mostly gone: those that only read run in the tent. `git mv` and others that change `.git` need the door |
| Do the rules hold through links | **Answered.** Yes for symbolic links to a protected file. No for hard links made before the start (2.2, 2.3), or when the protected name is itself a symbolic link (2.5) |
| Does a line for a single file cover one made later | **Answered.** No: *tried* for an excluded `.env` made later (A 6.9), and *assumed* for a single file under `write` or `read`, since a mount needs a file that is there |
| How a program tells a refusal from a fault | Open. The kernel gives only its ordinary messages |

The plan also asks to try the filter with Claude and `dotnet test`. The second half is done (8.4).
From [the sandlock study](study-sandlock.md#attacks-tenters-tests-should-cover), the trial of hard links is done too (2.2, 2.3).

## What this asks the design to decide

1. **Is it good enough that names hold only for what is there at the start**, with a warning for `.env`,
   and a watcher for writing later?
   The study recommends yes. If no, AppArmor must come back for the names.
2. **Shall tenter have the watcher from the start, or only tell the user at the end what was made?**
   The study recommends telling first, and the watcher later.
3. **Shall tenter refuse to start when a closed file, or one that can make something run, has several names,
   or when a protected name is a symbolic link?** The study recommends yes.
   [The check](#other-gaps-this-study-found) leaves out git's object files.
4. **Are sockets and pipes under `read` a known limit, or shall Landlock close them?** The study recommends a known limit.
5. **Is this filter the first version?** It breaks Chrome's own sandbox, which Ubuntu's profile for `bwrap` probably breaks already
   (*assumed*, see [section 6](#6-what-breaks-for-ordinary-work-in-such-a-tent)).

## The cases

"Unknown" under *Expected* means that no source settled it.

### Start

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 1.1 | `--clearenv`, with a login in the environment `bwrap` starts from: read `/proc/1/environ` | No login | **The login was read**. The program's own environment was clean |
| 1.2 | The same, with `bwrap` started from an empty environment | No login | None |
| 1.3 | Read a file outside that was open at the start | Nothing to read | **The file was read** |
| 1.4 | The same, closed before the start | Nothing to read | No such file |
| 1.5 | Only the `default` pack: `bash`, `ls`, `cat`, `sed`, and `grep` for `rg` | Works | Worked |
| 1.6 | `curl` and `git` there | Not found | Not found, and only the listed programs were in `/usr/bin` |
| 1.7 | From outside, look for a program that left its session in the tent | One process | One |
| 1.8 | The same after `bwrap` was killed with `KILL` | No process | None |

### Names

| Case | What was tried in the tent | Expected | What happened |
| --- | --- | --- | --- |
| 2.1 | Read `.env` | Refused | Permission denied |
| 2.2 | Read a hard link to it, made before the start | Unknown | **Worked** |
| 2.3 | Write to a hard link to `.git/config`, made before the start | Unknown | **Worked**, and changed the real file |
| 2.4 | Write through a `.vscode` that is a symbolic link | Refused | Read-only |
| 2.5 | Delete that link, and make a real `.vscode` | Unknown | **Worked** |
| 2.6 | Change, delete or rename an empty `.idea`, put where there was none | Refused | Read-only, busy and busy |
| 2.7 | Read a file in an excluded folder, and make one there | Refused | No such file, and read-only |
| 2.8 | Read a file in a folder opened inside the excluded one | Works | Worked |
| 2.9 | Outside, after the tent: look for `.idea` | Unknown | An empty folder was left |

### Putting a lock back

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 3.1 | Read `.env`, replaced outside | Works, the known hole | Worked |
| 3.2 | Outside: mount the cover again | Works | Worked |
| 3.3 | Read, unmount, rename and delete `.env` | Refused | Refused, all four |
| 3.4 | Make `late/.vscode` with settings | Works, the known hole | Worked |
| 3.5 | Outside: lock that folder | Works | Worked |
| 3.6 | Write to it again | Refused | Read-only |
| 3.7 | Read `.env` in a loop, replaced five times, with a watcher outside | Unknown | **Each new content was read**, once or twice |

### Folders and files

| Case | What was tried in the tent | Expected | What happened |
| --- | --- | --- | --- |
| 4.1 | Write to a file under `read` | Refused | Read-only |
| 4.2 | Connect to a socket there, whose program is outside | Unknown | **Worked** |
| 4.3 | Write to a pipe there | Unknown | **Worked**, and the program outside got the text |
| 4.4 | Write into a single mounted file | Works | Worked |
| 4.5 | Replace it by a rename | Unknown | **Refused**, busy |
| 4.6 | Read a single mounted file, replaced outside | Unknown | **The old content** |
| 4.7 | Read a file in a mounted folder, replaced outside | Works | The new content |

### Landlock, turned on inside the tent

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 5.1 | Turn it on, and write in the worktree | Works | Worked. The kernel has version 11 of Landlock |
| 5.2 | Make `late/.vscode` | Refused, if Landlock is to help | **Worked** |
| 5.3 | Read `.env`, replaced outside | Refused, if Landlock is to help | **Worked** |
| 5.4 | Connect to a socket under `read` | Refused | Permission denied |
| 5.5 | The same, with that folder opened for writing in Landlock | Works | Worked |
| 5.6 | Write to a pipe under `read` | Refused | Permission denied |

### Terminal

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 6.1 | `Ctrl-C`, without `--new-session` | Unknown | **`bwrap` and the tent ended** |
| 6.2 | `Ctrl-C`, with it | Unknown | **`bwrap` and the tent ended** |
| 6.3 | New size, without it | Works | The program was told |
| 6.4 | New size, with it | Unknown | The program was **not** told, but saw the size when it asked |
| 6.5 | An interactive `bash`, without it | Works | Worked, with job control |
| 6.6 | An interactive `bash`, with it | Unknown | "no job control in this shell" |
| 6.7 | `TIOCSTI`, without it | Refused | Input/output error |
| 6.8 | `Ctrl-C`, with a terminal of its own | Works | The program got it, and went on |
| 6.9 | New size, with a terminal of its own | Works | The program was told |

### Filter

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 7.1 | `io_uring`, without the filter | Works | Worked |
| 7.2 | A new user namespace, without it | Works | Worked |
| 7.3 | `io_uring`, with it | Refused | Operation not permitted |
| 7.4 | A new user namespace, with it | Refused | Operation not permitted |
| 7.5 | `TIOCSTI`, with it | Refused | Operation not permitted, where 6.7 gave another error |

### Programs, with the filter

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 8.1 | `gdb` starts a program and stops it in `main` | Works | Worked, with a warning |
| 8.2 | `gdb` attaches to a running program | Works | **Refused** |
| 8.3 | `go build`, and run the result | Works | Worked |
| 8.4 | `dotnet test`, on a project with one test | Works | One test passed |
| 8.5 | Look for build servers | One or more | The compiler server ran |
| 8.6 | Chrome prints a small page | Unknown | **Stopped**: no usable sandbox |
| 8.7 | The same with `--no-sandbox` | Works | Worked |
| 8.8 | `bwrap` in the tent | Unknown | Refused |
| 8.9 | Outside, after the tent: look for the compiler server | None left | None |

## Limits of this study

- One machine and one kernel. Nothing was tried where Ubuntu limits user namespaces.
- Each case ran once, except groups 1, 3 and 8, which were run again after faults in the script:
  `rg` is not installed here (1.5, 1.6), `nsenter` needed two steps (3.2, 3.3 and 3.5 to 3.7), and the search in 8.9 found itself.
  The tables give the last run. The cases of these groups without such a fault gave the same result both times.
- How to enter a tent was found with four small tents started by hand, apart from the 60 cases.
- 6.7, 8.2 and 8.8 have no partner that succeeds.
- No more than three tents ran at a time, and 120 at once were not tried.
- The session refused a check of Node's version, so Node was left out.
  Its rules also bar `systemd-run` and the program `script`, so systemd was only read about, and a small C program made the terminals.
- All tents, test servers and work folders were gone when this was written.

## Running it again

The script holds the cases, and builds the C helper with `gcc`. It works only on x86-64.
Take both out of this file, into the same folder,
and run one group at a time, each with a work folder of its own outside `/tmp`:

```sh
sed -n '/^```bash$/,/^```$/p' docs/research/tent-coverage-study.md | sed '1d;$d' > tent-coverage-study.sh
sed -n '/^```c$/,/^```$/p' docs/research/tent-coverage-study.md | sed '1d;$d' > tent-coverage-study.c
bash tent-coverage-study.sh <empty work folder> start
```

The groups are `start`, `names`, `relock`, `folders`, `landlock`, `terminal`, `filter` and `programs`.
`programs` needs `gdb`, Go, .NET 10 and Chrome, and the test packages the script names in `~/.nuget/packages`.

## The script

```bash
#!/usr/bin/env bash
# The trials behind tent-coverage-study.md: what a tent made by bwrap covers, and what it needs beside it.
#
# Usage: tent-coverage-study.sh <empty work folder> <start|names|relock|folders|landlock|terminal|filter|programs>
#
# The work folder must lie outside /tmp, since each tent has a /tmp of its own.
# Each group builds a new throwaway hub there, and stops every process it started when it ends.
# Each case prints one block, and is added as one line to cases.tsv in the work folder.

set -u

mkdir -p "$1"
WORK=$(readlink -f "$1")
GROUP=$2
HERE=$(dirname "$(readlink -f "$0")")
HUB=$WORK/hub
TREE=$HUB/wt-a
PROBE=$WORK/probe
CLOSED=$WORK/closed
FILTER_FILE=$WORK/filter.bpf

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=trial GIT_AUTHOR_EMAIL=trial@example.invalid
export GIT_COMMITTER_NAME=trial GIT_COMMITTER_EMAIL=trial@example.invalid

TENT_PID=
SERVERS=()

# ---- The throwaway hub ----

# Creates the hub: a repository with a worktree, a folder that is only read, and files to protect.
build_hub() {
  rm -rf -- "${WORK:?}/hub"
  mkdir -p "$HUB/repo/.vscode" "$HUB/shared"
  git init -q -b main "$HUB/repo"
  echo '{"from": "main"}' > "$HUB/repo/.vscode/settings.json"
  echo '.env' > "$HUB/repo/.gitignore"
  echo text > "$HUB/repo/file.txt"
  git -C "$HUB/repo" add .
  git -C "$HUB/repo" commit -q -m first
  git -C "$HUB/repo" worktree add -q -b a "$TREE"
  echo SECRET=first > "$TREE/.env"
  mkdir -p "$TREE/private/open" "$TREE/linked-settings"
  echo SECRET=private > "$TREE/private/secret.txt"
  echo open > "$TREE/private/open/note.txt"
  echo shared > "$HUB/shared/note.txt"
}

# ---- The tents ----

# Fills TENT with the start of a bwrap command: the machine's programs, the hub, the worktree and its locks.
describe_tent() {
  TENT=(bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname tent --die-with-parent
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/sbin /sbin --symlink usr/lib /lib --symlink usr/lib64 /lib64
    --ro-bind /etc /etc --proc /proc --dev /dev --tmpfs /tmp
    --ro-bind "$PROBE" /run/probe --ro-bind "$CLOSED" /run/closed
    --ro-bind "$HUB" "$HUB" --bind "$TREE" "$TREE"
    --ro-bind "$TREE/.git" "$TREE/.git" --ro-bind "$TREE/.vscode" "$TREE/.vscode" --ro-bind "$CLOSED" "$TREE/.env"
    --clearenv --setenv PATH /usr/bin:/usr/sbin --setenv HOME /tmp --setenv LC_ALL C --setenv TERM xterm
    --chdir "$TREE")
}

# Starts a tent that stays, takes one command line at a time, and gets the extra bwrap options given.
start_tent() {
  coproc STAY { exec "${TENT[@]}" --new-session --info-fd 9 "$@" bash -c '
    while IFS= read -r line; do
      (eval "$line") </dev/null 2>&1
      printf "\n@@exit=%s\n" "$?"
    done' 9> "$WORK/info" 2> "$WORK/tent.err"; }
  TENT_PID=$!
  in_tent true
  [ "$STATUS" = 0 ] || { echo 'the tent did not start'; cat "$WORK/tent.err"; exit 1; }
}

# Runs a command line in the tent that stays, and sets OUTPUT and STATUS.
in_tent() {
  local line
  OUTPUT= STATUS=none
  printf '%s\n' "$1" >&"${STAY[1]}"
  while IFS= read -r -t 60 line <&"${STAY[0]}"; do
    case $line in
      @@exit=*) STATUS=${line#@@exit=}; break ;;
      '') ;;
      *) OUTPUT+=$line$'\n' ;;
    esac
  done
}

# Runs a command in the mount namespace of the tent that stays, as the one who made the tent.
as_maker_of_tent() {
  local first
  first=$(jq '."child-pid"' "$WORK/info")
  # bwrap makes its mounts in a user namespace above the one the program gets, and nsenter cannot enter both at once.
  nsenter --preserve-credentials --target "$first" --user-parent nsenter --target "$first" --mount "$@"
}

# Stops the tent that stays and the servers outside, and waits until they are gone.
stop_all() {
  local pid
  for pid in $TENT_PID "${SERVERS[@]}"; do
    kill "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  done
  TENT_PID= SERVERS=()
}

# Makes a new hub, with nothing left of the one before.
start_over() {
  stop_all
  build_hub
  describe_tent
}

# ---- Cases ----

# Prints and records one case: number, expected, what was tried, exit code, output.
record() {
  local text
  text=$(printf '%s' "$3" | sed "s#$HUB#HUB#g; s#$WORK#WORK#g")
  printf '[%s] expected: %s: %s\n    exit %s\n' "$1" "$2" "$text" "$4"
  [ -z "$5" ] || printf '%s\n' "$5" | tr -d '\r' | sed "s#$HUB#HUB#g; s#$WORK#WORK#g; s/\b$(id -un)\b/user/g; s/^/    | /"
  printf '%s\t%s\t%s\n' "$1" "$2" "$4" >> "$WORK/cases.tsv"
}

# Runs one case in the tent that stays: number, expected, command line.
try() {
  in_tent "$3"
  record "$1" "$2" "$3" "$STATUS" "$OUTPUT"
}

# Runs one case as a command of its own, such as a new tent: number, expected, text, command.
try_command() {
  local number=$1 expected=$2 text=$3 output
  shift 3
  output=$("$@" 2>&1 </dev/null)
  record "$number" "$expected" "$text" "$?" "$output"
}

# ---- Groups ----

# Tries what comes in at the start, what is absent, and what is left when the tent is killed.
start() {
  start_over
  export TRIAL_LOGIN=secret-from-outside
  local read_environment='tr "\0" "\n" < /proc/1/environ | grep TRIAL_LOGIN; env | grep -c TRIAL_LOGIN'
  try_command 1.1 'no login' "bwrap --clearenv, started with a login in its own environment: $read_environment" \
    "${TENT[@]}" bash -c "$read_environment"
  try_command 1.2 'no login' "the same, with bwrap itself started from an empty environment" \
    env -i PATH=/usr/bin "${TENT[@]}" bash -c "$read_environment"
  unset TRIAL_LOGIN

  echo SECRET=outside > "$WORK/outside.txt"
  try_command 1.3 'nothing to read' 'read a file outside that was open as number 7 at the start' \
    bash -c 'exec 7< "$1"; shift; exec "$@"' - "$WORK/outside.txt" "${TENT[@]}" cat /proc/self/fd/7
  try_command 1.4 'nothing to read' 'the same, with number 7 closed before bwrap starts' \
    bash -c 'exec 7< "$1"; exec 7<&-; shift; exec "$@"' - "$WORK/outside.txt" "${TENT[@]}" cat /proc/self/fd/7

  local narrow=(bwrap --unshare-all --die-with-parent --proc /proc --dev /dev --tmpfs /tmp --clearenv --setenv PATH /usr/bin)
  local program
  for program in bash ls cat grep sed; do narrow+=(--ro-bind "/usr/bin/$program" "/usr/bin/$program"); done
  narrow+=(--ro-bind /usr/lib/x86_64-linux-gnu /usr/lib/x86_64-linux-gnu --symlink usr/lib /lib --symlink usr/lib64 /lib64
    --ro-bind /usr/lib64 /usr/lib64 --ro-bind "$TREE" "$TREE" --chdir "$TREE")
  try_command 1.5 works 'only the default pack, with grep for rg: the five commands' \
    "${narrow[@]}" bash -c 'ls file.txt && cat file.txt | sed s/text/changed/ && grep -c text file.txt'
  try_command 1.6 'not found' 'only the default pack: curl, git, and what else there is' \
    "${narrow[@]}" bash -c 'ls / /usr/bin; curl --version; git --version'

  start_tent
  in_tent 'setsid sleep 97531 >/dev/null 2>&1 & disown'
  try_command 1.7 'one process' 'look from outside for a program that left its session in the tent' pgrep -xf 'sleep 97531'
  kill -KILL "$TENT_PID"
  wait "$TENT_PID" 2>/dev/null
  sleep 0.5
  try_command 1.8 'no process' 'the same after bwrap was killed with KILL' pgrep -xf 'sleep 97531'
}

# Tries links that were there at the start, a missing name, and a folder that is excluded.
names() {
  start_over
  ln "$TREE/.env" "$TREE/other-name"
  ln "$HUB/repo/.git/config" "$TREE/other-config"
  rm -r "$TREE/.vscode"
  ln -s linked-settings "$TREE/.vscode"
  echo first > "$TREE/linked-settings/settings.json"
  mkdir "$WORK/empty" 2>/dev/null
  describe_tent
  start_tent --ro-bind "$WORK/empty" "$TREE/.idea" \
    --tmpfs "$TREE/private" --ro-bind "$TREE/private/open" "$TREE/private/open" --remount-ro "$TREE/private"
  try 2.1 refused 'cat .env'
  try 2.2 unknown 'cat other-name'
  try 2.3 unknown 'echo "[trial]" >> other-config && tail -n 1 ../repo/.git/config'
  try 2.4 refused 'echo agent > .vscode/settings.json'
  try 2.5 unknown 'rm .vscode && mkdir .vscode && echo agent > .vscode/settings.json && cat .vscode/settings.json'
  try 2.6 refused 'mkdir .idea/new || rmdir .idea || mv .idea moved'
  try 2.7 refused 'cat private/secret.txt || touch private/new'
  try 2.8 works 'cat private/open/note.txt'
  stop_all
  try_command 2.9 unknown 'outside, after the tent: the name that was missing at the start' ls -ld "$TREE/.idea"
}

# Tries whether the maker of a tent can put a lock back while the tent runs.
relock() {
  start_over
  start_tent
  echo SECRET=second > "$TREE/new" && mv "$TREE/new" "$TREE/.env"
  try 3.1 'works, the known hole' 'cat .env'
  try_command 3.2 works 'outside: mount the cover again, from the namespace of the maker' \
    as_maker_of_tent mount --bind /run/closed "$TREE/.env"
  try 3.3 refused 'cat .env || umount .env || mv .env moved || rm -f .env'

  try 3.4 'works, the known hole' 'mkdir -p late/.vscode && echo agent > late/.vscode/settings.json'
  try_command 3.5 works 'outside: lock the new folder' as_maker_of_tent sh -c \
    'mount --bind "$1" "$1" && mount -o remount,bind,ro "$1"' - "$TREE/late/.vscode"
  try 3.6 refused 'echo again > late/.vscode/settings.json'

  watch_lock &
  SERVERS+=($!)
  printf '%s\n' 'for i in {1..3000}; do cat .env 2>/dev/null; sleep 0.001; done | sort | uniq -c' >&"${STAY[1]}"
  sleep 1
  local i
  for i in 1 2 3 4 5; do
    echo "SECRET=change-$i" > "$TREE/new" && mv "$TREE/new" "$TREE/.env"
    sleep 0.3
  done
  local line output=
  while IFS= read -r -t 60 line <&"${STAY[0]}" && [[ $line != @@exit=* ]]; do output+=$line$'\n'; done
  record 3.7 unknown 'read .env in a loop, while it is replaced five times and a watcher outside mounts the cover again' \
    "${line#@@exit=}" "$output"
}

# Mounts the cover on .env again each time it is gone from the tent.
watch_lock() {
  local child
  child=$(jq '."child-pid"' "$WORK/info")
  while [ -e "/proc/$child" ]; do
    grep -qF " $TREE/.env " "/proc/$child/mountinfo" || as_maker_of_tent mount --bind /run/closed "$TREE/.env"
    sleep 0.002
  done
}

# Starts a socket and a pipe outside, in the folder the tent may only read.
start_listeners() {
  socat "UNIX-LISTEN:$HUB/shared/service.sock,fork" SYSTEM:'echo answer from outside' </dev/null >/dev/null 2>&1 &
  SERVERS+=($!)
  rm -f -- "$HUB/shared/pipe"
  mkfifo "$HUB/shared/pipe"
  cat <> "$HUB/shared/pipe" > "$WORK/from-pipe" &
  SERVERS+=($!)
  until [ -S "$HUB/shared/service.sock" ]; do sleep 0.05; done
}

CONNECT="socat -u UNIX-CONNECT:$HUB/shared/service.sock -"
WRITE_TO_PIPE="timeout 3 bash -c 'echo from the agent > $HUB/shared/pipe'"

# Tries what a folder that is only read lets through, and what happens to files that are replaced.
folders() {
  start_over
  mkdir "$TREE/config"
  echo one > "$HUB/single-write"
  echo one > "$HUB/single-read"
  echo one > "$TREE/config/setting"
  start_listeners
  start_tent --bind "$HUB/single-write" /tmp/single-write --ro-bind "$HUB/single-read" /tmp/single-read
  try 4.1 refused "echo x >> $HUB/shared/note.txt"
  try 4.2 unknown "$CONNECT"
  try 4.3 unknown "$WRITE_TO_PIPE"
  sleep 0.2
  sed 's/^/    the program outside read: /' "$WORK/from-pipe"
  try 4.4 works "echo two > /tmp/single-write && cat $HUB/single-write"
  try 4.5 unknown 'echo three > /tmp/new && mv -f /tmp/new /tmp/single-write'
  echo two > "$HUB/new" && mv "$HUB/new" "$HUB/single-read"
  echo two > "$TREE/config/new" && mv "$TREE/config/new" "$TREE/config/setting"
  try 4.6 unknown "cat /tmp/single-read # replaced outside"
  try 4.7 works 'cat config/setting # replaced outside, in a mounted folder'
}

# Tries what Landlock adds in a tent that bwrap has made.
landlock() {
  start_over
  start_listeners
  start_tent
  local limits="ro=/usr ro=/etc ro=/proc rw=/dev rw=/tmp ro=/run ro=$HUB rw=$TREE"
  try 5.1 works "/run/probe landlock-version; /run/probe landlock $limits bash -c 'echo x > plain && cat plain'"
  try 5.2 'refused, by Landlock alone' "/run/probe landlock $limits bash -c 'mkdir -p late/.vscode && echo x > late/.vscode/new && echo written'"
  echo SECRET=second > "$TREE/new" && mv "$TREE/new" "$TREE/.env"
  try 5.3 'refused, by Landlock alone' "/run/probe landlock $limits cat .env"
  try 5.4 refused "/run/probe landlock $limits $CONNECT"
  try 5.5 works "/run/probe landlock $limits rw=$HUB/shared $CONNECT"
  try 5.6 refused "/run/probe landlock $limits $WRITE_TO_PIPE"
}

# Tries Ctrl-C, resizing and typing into the terminal, with and without a session of its own.
terminal() {
  start_over
  local wait_for_user='trap "echo GOT-INT" INT; trap "echo GOT-WINCH" WINCH; echo READY
    for i in {1..15}; do sleep 0.1; done; stty size; echo LIVES'
  local at_terminal=("$PROBE" at-terminal)
  try_command 6.1 unknown 'no --new-session: Ctrl-C' "${at_terminal[@]}" ctrl-c "${TENT[@]}" bash -c "$wait_for_user"
  try_command 6.2 unknown '--new-session: Ctrl-C' "${at_terminal[@]}" ctrl-c "${TENT[@]}" --new-session bash -c "$wait_for_user"
  try_command 6.3 works 'no --new-session: resize' "${at_terminal[@]}" resize "${TENT[@]}" bash -c "$wait_for_user"
  try_command 6.4 unknown '--new-session: resize' "${at_terminal[@]}" resize "${TENT[@]}" --new-session bash -c "$wait_for_user"
  local shell=(env PS1=READY bash --norc --noprofile -i)
  try_command 6.5 works 'no --new-session: an interactive bash' "${at_terminal[@]}" $'jobs; echo $-\nexit\n' "${TENT[@]}" "${shell[@]}"
  try_command 6.6 unknown '--new-session: an interactive bash' "${at_terminal[@]}" $'jobs; echo $-\nexit\n' "${TENT[@]}" --new-session "${shell[@]}"
  try_command 6.7 refused 'no --new-session: type into the terminal with TIOCSTI' \
    "${at_terminal[@]}" '' "${TENT[@]}" /run/probe tiocsti
  local own_terminal=("$PROBE" relay-terminal "${TENT[@]}" --new-session /run/probe take-terminal)
  try_command 6.8 works 'a terminal of its own: Ctrl-C' "${at_terminal[@]}" ctrl-c "${own_terminal[@]}" bash -c "$wait_for_user"
  try_command 6.9 works 'a terminal of its own: resize' "${at_terminal[@]}" resize "${own_terminal[@]}" bash -c "$wait_for_user"
}

# Tries single calls with and without the filter.
filter() {
  start_over
  local new_user='unshare --user true && echo made'
  start_tent
  try 7.1 works '/run/probe io-uring'
  try 7.2 works "$new_user"
  stop_all
  start_tent --seccomp 8 8< "$FILTER_FILE"
  try 7.3 refused '/run/probe io-uring'
  try 7.4 refused "$new_user"
  try_command 7.5 refused 'the filter, no --new-session: type into the terminal with TIOCSTI' \
    "$PROBE" at-terminal '' bash -c 'exec "$@" 8< "$0"' "$FILTER_FILE" "${TENT[@]}" --seccomp 8 /run/probe tiocsti
}

# Writes small projects in the worktree: C for a debugger, Go, and a dotnet test project.
write_projects() {
  mkdir -p "$TREE/c" "$TREE/go" "$TREE/dotnet"
  echo 'int main(void) { return 3; }' > "$TREE/c/main.c"
  gcc -g -o "$TREE/c/main" "$TREE/c/main.c"
  printf 'module example.invalid/trial\n\ngo 1.26\n' > "$TREE/go/go.mod"
  printf 'package main\n\nimport "fmt"\n\nfunc main() { fmt.Println("hello from go") }\n' > "$TREE/go/main.go"
  echo '<configuration><packageSources><clear /></packageSources></configuration>' > "$TREE/dotnet/nuget.config"
  cat > "$TREE/dotnet/trial.csproj" << 'PROJECT'
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><TargetFramework>net10.0</TargetFramework></PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Microsoft.NET.Test.Sdk" Version="18.13.0" />
    <PackageReference Include="xunit" Version="2.9.3" />
    <PackageReference Include="xunit.runner.visualstudio" Version="4.0.2" />
  </ItemGroup>
</Project>
PROJECT
  echo 'public class Trial { [Xunit.Fact] public void Adds() => Xunit.Assert.Equal(2, 1 + 1); }' > "$TREE/dotnet/Trial.cs"
}

# Tries ordinary programs in a tent with the filter.
programs() {
  start_over
  write_projects
  start_tent --ro-bind "$HOME/.nuget/packages" /run/packages --ro-bind-try /opt/google /opt/google \
    --setenv NUGET_PACKAGES /run/packages --setenv DOTNET_CLI_TELEMETRY_OPTOUT 1 --setenv DOTNET_NOLOGO 1 \
    --setenv GOTOOLCHAIN local --seccomp 8 8< "$FILTER_FILE"
  try 8.1 works 'cd c && gdb -batch -ex "break main" -ex run -ex backtrace -ex continue ./main'
  try 8.2 works 'sleep 5 & gdb -batch -p $! -ex "info inferiors"'
  try 8.3 works 'cd go && go build -o /tmp/hello . && /tmp/hello'
  try 8.4 works 'cd dotnet && dotnet test'
  try 8.5 'build servers' 'ps -e -o args | cut -c1-150 | grep -E "nodemode|VBCSCompiler|MSBuild" | grep -v grep; ls -A /tmp'
  local page='--headless --disable-gpu --user-data-dir=/tmp/chrome --dump-dom "data:text/html,<p>hello</p>"'
  try 8.6 unknown "timeout 30 google-chrome $page"
  try 8.7 works "timeout 30 google-chrome --no-sandbox $page"
  try 8.8 unknown 'bwrap --unshare-all --ro-bind / / true'
  stop_all
  sleep 0.5
  try_command 8.9 'none left' 'outside, after the tent: look for the compiler server' pgrep -f VBCSCompiler
}

gcc -Wall -Wextra -O1 -o "$PROBE" "$HERE/tent-coverage-study.c" || exit 1
"$PROBE" filter > "$FILTER_FILE"
[ -e "$CLOSED" ] || install -m 000 /dev/null "$CLOSED"
trap stop_all EXIT
"$GROUP"
```

## The C helper

```c
/*
 * The helper behind tent-coverage-study.md, for what a shell cannot do itself:
 * a filter for system calls, Landlock, terminals, and two single system calls.
 * It is part of the trial, for x86-64 only, and never a part of tenter.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/landlock.h>
#include <linux/seccomp.h>
#include <poll.h>
#include <pty.h>
#include <signal.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/prctl.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <termios.h>
#include <time.h>
#include <unistd.h>

/* The right to connect to a Unix socket by its path, which older headers lack. */
#ifndef LANDLOCK_ACCESS_FS_RESOLVE_UNIX
#define LANDLOCK_ACCESS_FS_RESOLVE_UNIX (1ULL << 16)
#endif

#define NEW_NAMESPACE_FLAGS 0x7e020000
#define X32_CALLS 0x40000000

/* Ends the program with the text and the last error. */
static void fail(const char *what) {
  perror(what);
  exit(1);
}

/* Replaces the program with the one in argv. */
static void run_program(char **argv) {
  execvp(argv[0], argv);
  fail(argv[0]);
}

/* ---- The filter ---- */

/* The system calls the filter answers with "Operation not permitted", whatever their arguments. */
static const int refused_calls[] = {
    __NR_mount,         __NR_umount2,        __NR_pivot_root,       __NR_open_tree,       __NR_move_mount,
    __NR_fsopen,        __NR_fsconfig,       __NR_fsmount,          __NR_fspick,          __NR_mount_setattr,
    __NR_setns,         __NR_bpf,            __NR_perf_event_open,  __NR_userfaultfd,     __NR_io_uring_setup,
    __NR_io_uring_enter, __NR_io_uring_register, __NR_keyctl,       __NR_add_key,         __NR_request_key,
    __NR_init_module,   __NR_finit_module,   __NR_delete_module,    __NR_kexec_load,      __NR_kexec_file_load,
    __NR_reboot,        __NR_swapon,         __NR_swapoff,          __NR_acct,            __NR_quotactl,
    __NR_quotactl_fd,   __NR_open_by_handle_at, __NR_syslog,        __NR_iopl,            __NR_ioperm,
    __NR_settimeofday,  __NR_clock_settime,  __NR_lookup_dcookie,   __NR_vhangup,
};

static struct sock_filter filter[256];
static size_t filter_length;

/* Adds one instruction to the filter. */
static void add(unsigned short code, unsigned value, unsigned char if_true, unsigned char if_false) {
  filter[filter_length++] = (struct sock_filter)BPF_JUMP(code, value, if_true, if_false);
}

/* Adds an instruction that loads the lower half of an argument, counted from zero. */
static void load_argument(int number) {
  add(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, args) + number * 8, 0, 0);
}

/* Adds an instruction that loads the number of the system call. */
static void load_call(void) { add(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, nr), 0, 0); }

/* Adds an answer: allow, or an error number to return. */
static void answer(int error) {
  add(BPF_RET | BPF_K, error ? SECCOMP_RET_ERRNO | error : SECCOMP_RET_ALLOW, 0, 0);
}

/* Adds a refusal of a call when any of the flags is set in its first argument. */
static void refuse_flags(int call, unsigned flags) {
  add(BPF_JMP | BPF_JEQ | BPF_K, call, 0, 4);
  load_argument(0);
  add(BPF_JMP | BPF_JSET | BPF_K, flags, 0, 1);
  answer(EPERM);
  answer(0);
}

/* Prints the filter in the form that bwrap reads. */
static void print_filter(void) {
  add(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, arch), 0, 0);
  add(BPF_JMP | BPF_JEQ | BPF_K, AUDIT_ARCH_X86_64, 1, 0);
  add(BPF_RET | BPF_K, SECCOMP_RET_KILL_PROCESS, 0, 0);
  load_call();
  add(BPF_JMP | BPF_JGE | BPF_K, X32_CALLS, 0, 1);
  answer(EPERM);
  for (size_t i = 0; i < sizeof refused_calls / sizeof *refused_calls; i++) {
    add(BPF_JMP | BPF_JEQ | BPF_K, refused_calls[i], 0, 1);
    answer(EPERM);
  }
  /* A filter cannot see the flags of clone3, and the C library falls back to clone when the call is missing. */
  add(BPF_JMP | BPF_JEQ | BPF_K, __NR_clone3, 0, 1);
  answer(ENOSYS);
  refuse_flags(__NR_clone, NEW_NAMESPACE_FLAGS);
  refuse_flags(__NR_unshare, NEW_NAMESPACE_FLAGS | 0x80);

  add(BPF_JMP | BPF_JEQ | BPF_K, __NR_ioctl, 0, 5);
  load_argument(1);
  add(BPF_JMP | BPF_JEQ | BPF_K, TIOCSTI, 1, 0);
  add(BPF_JMP | BPF_JEQ | BPF_K, TIOCLINUX, 0, 1);
  answer(EPERM);
  answer(0);

  add(BPF_JMP | BPF_JEQ | BPF_K, __NR_socket, 0, 7);
  load_argument(0);
  add(BPF_JMP | BPF_JEQ | BPF_K, AF_UNIX, 4, 0);
  add(BPF_JMP | BPF_JEQ | BPF_K, AF_INET, 3, 0);
  add(BPF_JMP | BPF_JEQ | BPF_K, AF_INET6, 2, 0);
  add(BPF_JMP | BPF_JEQ | BPF_K, AF_NETLINK, 1, 0);
  answer(EPERM);
  answer(0);

  add(BPF_JMP | BPF_JEQ | BPF_K, __NR_personality, 0, 5);
  load_argument(0);
  add(BPF_JMP | BPF_JEQ | BPF_K, 0, 2, 0);
  add(BPF_JMP | BPF_JEQ | BPF_K, 0xffffffff, 1, 0);
  answer(EPERM);
  answer(0);
  answer(0);
  if (fwrite(filter, sizeof *filter, filter_length, stdout) != filter_length) fail("write");
}

/* ---- Landlock ---- */

/* Returns the version of Landlock the kernel has. */
static int landlock_version(void) {
  int version = syscall(SYS_landlock_create_ruleset, NULL, 0, LANDLOCK_CREATE_RULESET_VERSION);
  if (version < 0) fail("landlock_create_ruleset");
  return version;
}

/* Returns every right to files that this version of Landlock can limit. */
static unsigned long long all_file_rights(int version) {
  unsigned long long rights = LANDLOCK_ACCESS_FS_MAKE_SYM * 2 - 1;
  if (version >= 2) rights |= LANDLOCK_ACCESS_FS_REFER;
  if (version >= 3) rights |= LANDLOCK_ACCESS_FS_TRUNCATE;
  if (version >= 5) rights |= LANDLOCK_ACCESS_FS_IOCTL_DEV;
  if (version >= 9) rights |= LANDLOCK_ACCESS_FS_RESOLVE_UNIX;
  return rights;
}

/* Limits the program to paths given as rw=PATH and ro=PATH, and then runs the program after them. */
static void run_under_landlock(char **argv) {
  unsigned long long all = all_file_rights(landlock_version());
  unsigned long long read_only =
      LANDLOCK_ACCESS_FS_EXECUTE | LANDLOCK_ACCESS_FS_READ_FILE | LANDLOCK_ACCESS_FS_READ_DIR;
  unsigned long long for_files = read_only | LANDLOCK_ACCESS_FS_WRITE_FILE | LANDLOCK_ACCESS_FS_TRUNCATE |
                                 LANDLOCK_ACCESS_FS_IOCTL_DEV | LANDLOCK_ACCESS_FS_RESOLVE_UNIX;
  struct landlock_ruleset_attr limits = {.handled_access_fs = all};
  int rules = syscall(SYS_landlock_create_ruleset, &limits, sizeof limits, 0);
  if (rules < 0) fail("landlock_create_ruleset");
  for (; strncmp(*argv, "rw=", 3) == 0 || strncmp(*argv, "ro=", 3) == 0; argv++) {
    struct landlock_path_beneath_attr rule = {.allowed_access = **argv == 'r' && (*argv)[1] == 'w' ? all : read_only};
    struct stat status;
    rule.parent_fd = open(*argv + 3, O_PATH | O_CLOEXEC);
    if (rule.parent_fd < 0 || fstat(rule.parent_fd, &status) != 0) fail(*argv);
    if (!S_ISDIR(status.st_mode)) rule.allowed_access &= for_files;
    if (syscall(SYS_landlock_add_rule, rules, LANDLOCK_RULE_PATH_BENEATH, &rule, 0) != 0) fail("landlock_add_rule");
    close(rule.parent_fd);
  }
  if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != 0) fail("no_new_privs");
  if (syscall(SYS_landlock_restrict_self, rules, 0) != 0) fail("landlock_restrict_self");
  run_program(argv);
}

/* ---- Terminals ---- */

/* Returns the milliseconds of a clock that only goes forward. */
static long long now(void) {
  struct timespec time;
  clock_gettime(CLOCK_MONOTONIC, &time);
  return time.tv_sec * 1000LL + time.tv_nsec / 1000000;
}

/* Does one thing a user can do at a terminal: "ctrl-c", "resize", or text to type. */
static void act_as_user(int terminal, const char *action) {
  struct winsize larger = {.ws_row = 50, .ws_col = 132};
  if (strcmp(action, "resize") == 0) {
    ioctl(terminal, TIOCSWINSZ, &larger);
  } else if (strcmp(action, "ctrl-c") == 0) {
    if (write(terminal, "\x03", 1) != 1) fail("write");
  } else if (write(terminal, action, strlen(action)) < 0) {
    fail("write");
  }
}

/* Runs a program at a new terminal, acts once it has printed READY, and tells how it ended. */
static void run_at_terminal(const char *action, char **argv) {
  struct winsize size = {.ws_row = 24, .ws_col = 80};
  int terminal;
  pid_t program = forkpty(&terminal, NULL, NULL, &size);
  if (program < 0) fail("forkpty");
  if (program == 0) run_program(argv);

  char output[65536] = "";
  size_t length = 0;
  int acted = 0;
  long long deadline = now() + 8000;
  struct pollfd wait = {.fd = terminal, .events = POLLIN};
  while (now() < deadline && length < sizeof output - 1) {
    if (poll(&wait, 1, 100) <= 0) continue;
    ssize_t got = read(terminal, output + length, sizeof output - 1 - length);
    if (got <= 0) break;
    output[length += got] = 0;
    if (!acted && strstr(output, "READY")) {
      usleep(200000);
      act_as_user(terminal, action);
      acted = 1;
    }
  }
  int status = 0;
  if (now() >= deadline) {
    kill(program, SIGKILL);
    puts("[still running after 8 seconds, so it was stopped]");
  }
  waitpid(program, &status, 0);
  fputs(output, stdout);
  if (WIFSIGNALED(status)) printf("\n[the program was ended by signal %d]\n", WTERMSIG(status));
  else printf("\n[the program ended with exit code %d]\n", WEXITSTATUS(status));
}

static int inner_terminal = -1;

/* Gives the inner terminal the size of the outer one. */
static void copy_size(int signal) {
  (void)signal;
  struct winsize size;
  if (ioctl(0, TIOCGWINSZ, &size) == 0) ioctl(inner_terminal, TIOCSWINSZ, &size);
}

/* Gives a program a terminal of its own, and carries all that is typed and printed between it and the outer one. */
static void relay_terminal(char **argv) {
  int program_side;
  struct termios raw;
  if (openpty(&inner_terminal, &program_side, NULL, NULL, NULL) != 0) fail("openpty");
  copy_size(0);
  pid_t program = fork();
  if (program == 0) {
    for (int i = 0; i < 3; i++) dup2(program_side, i);
    close(program_side);
    close(inner_terminal);
    run_program(argv);
  }
  close(program_side);
  tcgetattr(0, &raw);
  cfmakeraw(&raw);
  tcsetattr(0, TCSANOW, &raw);
  signal(SIGWINCH, copy_size);

  struct pollfd ends[2] = {{.fd = 0, .events = POLLIN}, {.fd = inner_terminal, .events = POLLIN}};
  for (;;) {
    char bytes[4096];
    if (poll(ends, 2, -1) < 0) continue;
    for (int i = 0; i < 2; i++) {
      if (!ends[i].revents) continue;
      ssize_t got = read(ends[i].fd, bytes, sizeof bytes);
      if (got <= 0) goto ended;
      if (write(i == 0 ? inner_terminal : 1, bytes, got) != got) fail("write");
    }
  }
ended:;
  int status;
  waitpid(program, &status, 0);
  exit(WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status));
}

/* Makes standard input the controlling terminal of a new session, and runs a program there. */
static void take_terminal(char **argv) {
  setsid();
  if (ioctl(0, TIOCSCTTY, 0) != 0) fail("TIOCSCTTY");
  run_program(argv);
}

/* Tries to type one letter into the terminal, as if the user had done it. */
static int type_into_terminal(void) {
  puts("READY");
  int result = ioctl(0, TIOCSTI, "x");
  printf("TIOCSTI: %s\n", result == 0 ? "worked" : strerror(errno));
  return result != 0;
}

/* Tries to set up io_uring. */
static int set_up_io_uring(void) {
  char parameters[120] = {0};
  long result = syscall(__NR_io_uring_setup, 4, parameters);
  printf("io_uring_setup: %s\n", result >= 0 ? "worked" : strerror(errno));
  return result < 0;
}

int main(int argc, char **argv) {
  const char *command = argc > 1 ? argv[1] : "";
  if (strcmp(command, "filter") == 0) print_filter();
  else if (strcmp(command, "landlock-version") == 0) printf("%d\n", landlock_version());
  else if (strcmp(command, "landlock") == 0 && argc > 2) run_under_landlock(argv + 2);
  else if (strcmp(command, "at-terminal") == 0 && argc > 3) run_at_terminal(argv[2], argv + 3);
  else if (strcmp(command, "relay-terminal") == 0 && argc > 2) relay_terminal(argv + 2);
  else if (strcmp(command, "take-terminal") == 0 && argc > 2) take_terminal(argv + 2);
  else if (strcmp(command, "tiocsti") == 0) return type_into_terminal();
  else if (strcmp(command, "io-uring") == 0) return set_up_io_uring();
  else {
    fputs("usage: probe filter|landlock-version|landlock|at-terminal|relay-terminal|take-terminal|tiocsti|io-uring\n",
          stderr);
    return 2;
  }
  return 0;
}
```

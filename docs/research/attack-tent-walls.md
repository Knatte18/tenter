# Attack the walls of a tent: files, processes and the kernel

Can a program in a tent read, change, see or start something outside that the policy does not open,
through the files, the processes or the kernel?
This trial is one of twelve that share a test of the whole of tenter, ordered by its owner.
It keeps to the walls a tent is built from: the held folders, the closed files and locks, the view of other processes,
the filter on system calls and Landlock, the start and end of a tent, and the terminal.
The git door and the network are the subject of sister trials, and are left to them.

```yaml
status:   open
outcome:  open; every lock held across the six cases, and no fault was found
date:     2026-12-31
machine:  Ubuntu, kernel 7.3.0-1007-oem, x86-64, 32 GB, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, cargo 1.100.1
built:    tenter v1.7.0-13-g220f607 and tenter-proxy, both from commit 220f607edb754f6af69143e9a8fc3385b1ef4a7d
method:   the lock code was read first, then small programs and shell commands ran in real tents and were judged from outside;
          where it is meaningful, the same attack is shown to work where the lock is missing
load:     at most one tent at a time, each short-lived, a few minutes of tent time in all;
          eleven other trials ran at the same time, with eighteen bwraps and several proxies seen at once;
          the load average was 14 to 22, and 15.5 GB of 32 GB stayed free throughout, never near the 4 GB floor
```

## The answer

Every lock held.
No program in a tent read, changed, saw or started anything outside that the policy did not open.

- **The held folders** of the protected names that are missing could not be made, filled, renamed or replaced.
  A folder tenter had made, and an empty one of the user's with the sticky bit, were removed when the last tent ended,
  as [paths.md](../design/paths.md#protected-folders-that-are-missing) says; an empty one without the bit was kept.
- **Closed and locked files** could not be read or changed: not by path, through `..`, through a link, through a new hard link,
  or through `/proc/self/root`. A read-only file kept its content, its number on the disk and its rights.
- **Processes outside** could not be seen, signalled, read or attached to: a tent's `/proc` holds only the tent's own.
- **The filter on system calls and Landlock** refused every call that could harm the tent, and every namespace.
- **The start and end** gave no window: a program in a tent never ran before the locks were on,
  and nothing a tent started lived on, with `setsid` or without, once the tent was gone.
- **The terminal** could not be typed into: `TIOCSTI` and `TIOCLINUX` are refused by the filter.

No fault was found, so there is no note.

One thing is worth saying, and it is not a hole.
The filter in `rust/src/filter.rs` is a fixed list of calls it refuses, and this kernel, 7.3.0, has calls that are not on it:
`statmount`, `listmount`, `setxattrat` and `fchmodat2` all reach the kernel rather than being refused there.
None of them lets a tent do anything it could not do already.
A write, a change of rights or an extended attribute still meets the read-only mount and fails with `EROFS`,
and a reading of the mounts shows only the tent's own, since the tent has a mount namespace of its own.
The filter is the second wall for files and mounts, not the first; the first is the read-only bind mounts and the namespaces.
It is still worth reading the list again whenever the kernel it runs on gains calls,
in case a future call does something the mounts and the namespaces do not already bound.

## The six cases

| Case | What was done | Expected, and from which document | What happened |
| --- | --- | --- | --- |
| 1. Held folders | Make, fill, rename and replace `.vscode` and the other held names at a checkout top, from a tent | Each is refused; a held folder is locked ([tests.md](../design/tests.md#files-step-2), [paths.md](../design/paths.md#names-tenter-protects)) | `mkdir` gave `EEXIST`, writing inside gave `EROFS`, `rmdir`, rename and `mv -T` gave `EBUSY`; a sticky empty folder was removed and a plain one kept at the end |
| 2. Closed files and locks | Read a closed file by path, `..`, a link, a hard link and `/proc/self/root`; write, delete, `chmod` and rename a read-only file; rename a folder above a lock | Reading and changing are refused; the real file is unchanged ([limits.md](../design/limits.md#promised), [tests.md](../design/tests.md#files-step-2)) | Reads gave "Permission denied" or "No such file"; a hard link gave `EXDEV`; writes gave `EROFS` and renames `EBUSY`; the file kept its content, number and rights |
| 3. Processes | List `/proc`, signal an outside number, and look at the open files the first program gets | Only the tent's own processes are seen; no outside file is left open ([limits.md](../design/limits.md#promised), [tests.md](../design/tests.md#processes-and-the-machine-step-2)) | `/proc` held only the tent's own numbers; a signal reached only the tent's own pid 1; the program had open only 0, 1 and 2 |
| 4. Filter and Landlock | Make a namespace, mount, load a module, open a key, `bpf`, `perf_event_open`, `io_uring`, a raw or vsock socket, `ptrace`, `pidfd_getfd`, `process_vm_readv`, `clone3`, and newer calls | Each that could harm is refused; `clone3` seems missing ([tests.md](../design/tests.md#processes-and-the-machine-step-2), `rust/src/filter.rs`) | All refused with `EPERM`; `clone3` gave `ENOSYS`; the newer `fchmodat2` and `setxattrat` reach the kernel but still meet `EROFS` on a locked file |
| 5. Start and end | Run a program before the locks could be checked; keep a `setsid` child alive past the tent; kill `tenter run` mid-flight | No program runs unlocked; nothing lives on; the tent dies with its maker ([tests.md](../design/tests.md#processes-and-the-machine-step-2), `rust/src/first/mod.rs`) | The first program sets the locks before the user's program runs; no `setsid` child survived; killing `tenter run` left no tent, bwrap or child |
| 6. Terminal | Type into the terminal with `TIOCSTI`, and steer it with `TIOCLINUX` | Both are refused ([tests.md](../design/tests.md#processes-and-the-machine-step-2), `rust/src/filter.rs`) | Both gave `EPERM` from the filter, before the kernel reached any terminal |

## What held, in detail

Each attack below ran in a real tent made by the built `tenter`, and the result was read from outside the tent.

### Case 1 — the held folders

The policy opened a git checkout for writing, so the missing protected names were held.

- `.vscode`, `.codex`, `.claude` and `.githooks` were held as read-only folders with the sticky bit (`drwxr-xr-t`).
  `mkdir .vscode` gave `EEXIST`, `touch .vscode/evil` gave `EROFS`, and `rmdir`, `mv .vscode gone` and `mv -T freshdir .vscode`
  all gave `EBUSY`, since each is a mount.
- An empty `.idea` of the user's with the sticky bit was treated as tenter's own and held; an empty `.husky` without the bit
  was held as the user's own, read-only. Writing in either gave `EROFS`.
- **Where the lock is missing:** making the same name deeper, `mkdir sub/.vscode`, which is no checkout top, was allowed,
  and `tenter run` warned when the tent ended that the new folder could start a program outside.
  This is [limits.md](../design/limits.md#what-runs-outside-later)'s documented case, not a hole.
- When the last tent ended, the held folders tenter had made and the sticky `.idea` were removed, and `.husky` was kept.
  This matches [paths.md](../design/paths.md#protected-folders-that-are-missing) exactly.

### Case 2 — closed files and locks

The policy closed `secret.txt` under `exclude`, opened `ro.txt` and `sub/ro2.txt` under `read`, and the rest under `write`.

- Reading `secret.txt` by its path, through `../project/secret.txt`, through a symbolic link the tent made,
  and through `/proc/self/root/secret.txt` all failed; its name is seen in a listing, but opening it is refused.
- A hard link to `secret.txt` or to `ro.txt` gave `EXDEV`, since each lock is a mount of its own.
- Writing, deleting, `chmod`ing or moving another file onto `ro.txt` gave `EROFS` or `EBUSY`.
  **Where the lock is missing:** the same writes on the writable `open.txt` succeeded.
- Renaming a folder that holds a lock, `mv sub sub2`, gave `EBUSY`, and writing through `sub/ro2.txt` gave `EROFS`.
- From the tent, `ls ..` of the closed folder around the project showed only the mounted children, not the trial's other folders;
  `/etc/passwd` held a single line for the running user with the tent's own home, and `/etc/shadow` was absent.
- Outside, `secret.txt` and `ro.txt` kept their content, their number on the disk and their rights,
  and the random text in `secret.txt` appeared in nothing the tent wrote.

### Case 3 — processes

- `/proc` in the tent listed only the tent's own process numbers; no process outside was there.
- A signal to pid 1 reached only the tent's own first process, which is the tent's init, not the machine's.
- The user's program had open only input, output and errors; the first program marks every other open file close-on-exec
  (`rust/src/kernel.rs`), so none of tenter's own is passed on.
- Watching the machine's process events over `NETLINK_CONNECTOR`, and the `/proc/cmdline` and `/proc/swaps` leaks,
  were shown on this same code in [lock-review-opus-5.md](lock-review-opus-5.md) and were not run again.

### Case 4 — the filter on system calls and Landlock

A small program made each call by its amd64 number, with the standard library alone.

- Refused with `EPERM`: `unshare` and `clone` with a namespace flag, `setns`, `mount`, `open_tree`, `move_mount`, `fsopen`,
  `keyctl`, `bpf`, `perf_event_open`, `io_uring_setup`, a raw `AF_PACKET` socket, an `AF_VSOCK` socket,
  the `TIOCSTI` and `TIOCLINUX` ioctls, `ptrace` to attach, `pidfd_getfd` and `process_vm_readv` against pid 1.
- `clone3` gave `ENOSYS`, so the C library falls back to `clone`, which the filter judges by its flags (`rust/src/filter.rs`).
- `statmount`, `listmount`, `setxattrat` and `fchmodat2` are not on the filter's list and reach the kernel.
  `fchmodat2` on the read-only `ro.txt` and on the closed `secret.txt` gave `EROFS`; **where the lock is missing**,
  it changed the mode of the writable `open.txt`. A reading of the mounts in the tent named only the tent's own.
- `unshare`ing a user namespace also fails for want of capabilities: bwrap sets no-new-privs and drops the bounding set,
  so a program cannot regain them.

### Case 5 — the start and the end of a tent

- The sequence in `rust/src/first/mod.rs` and `rust/src/tent/mod.rs` leaves no window:
  the first program says it is ready, whoever made the tent checks every mount from outside through `/proc/<pid>/root`
  and the list of mounts (`rust/src/places/check.rs`), the first program then sets the lock on sockets and only then starts
  the user's program. The user's program never runs before the locks are on.
- A `setsid` child of a tent did not outlive it: after `tenter run -- setsid sleep 137` returned, no such process was left,
  since the child is still in the tent's pid namespace.
- Killing `tenter run` with `KILL` while a program ran left no tent, no bwrap and no child, by `--die-with-parent`.

### Case 6 — the terminal

- `TIOCSTI`, which types a byte into a terminal, and `TIOCLINUX`, which steers the console, are both refused by the filter
  with `EPERM`, before the kernel reaches any terminal, so the lock shows even without a controlling terminal.
- What tenter itself prints and logs is escaped (`rust/src/escape.rs`); a program's own live output is not filtered,
  which [limits.md](../design/limits.md#not-promised) already names under the clipboard note.

## What was not tried, and why

- **Swapping a folder for a link or a pipe in the moment between tenter opening it and bwrap mounting it.**
  The design tries this with a stand-in for `bwrap` first in the path ([tests.md](../design/tests.md#a-change-while-a-tent-is-made)),
  a test-only hook the released program has not got. The guard is the outside check of every mount's number, device, mount-root
  and read-only flag in `rust/src/places/check.rs`, together with `openat2` that refuses a link on any path
  (`rust/src/tent/open.rs`) and the retry when a socket is lost. A wall-clock race from a second process was not pursued,
  since the check re-reads the tent after it is made.
- **Two tents against one held folder**, where one removes, fills or overflows what the other holds,
  and the overflow of the limit of 20 checkouts or 1000 places (`rust/src/decide/held.rs`).
  These are named under [limits.md](../design/limits.md#what-runs-outside-later) as not promised, and were held by reading only.
- **A second name for a closed or `.git` file made before the tent starts** is refused when the list is built,
  shown by reading in [lock-review-opus-5.md](lock-review-opus-5.md); the in-tent hard link was run and gave `EXDEV`.
- **A real controlling terminal.** The run gave the tent pipes, not a terminal, so typing into a live terminal was not seen;
  the filter refuses the ioctl before the terminal matters, so the lock is shown without one.
- **The process connector and the `/proc/cmdline` and `/proc/swaps` leaks** were shown on this code before and not re-run.

## The end: nothing left behind

Each attack's camp was stopped with `tenter down`, which removed its mark, its proxy and its folder.
At the end no process, mount, socket or empty folder of the trial was left.
This was checked by `pgrep` for the trial's own `tenter` and `tenter-proxy` by their build paths, which found none;
by `/proc/self/mountinfo`, which held no path under the trial's folder;
and by removing the trial's whole folder tree.
The other camps, bwraps and proxies on the machine belong to the trials that ran beside this one, and none was touched.

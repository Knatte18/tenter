# Trial: tenter beside Sandlock, Sandcastle and `sandbox-runtime`

How does tenter do beside three others that shut in a coding agent, in the same work on the same machine:
[Sandlock](https://github.com/multikernel/sandlock),
the `bwrap` sandbox of [Sandcastle](https://github.com/mattpocock/sandcastle)
and Anthropic's [`sandbox-runtime`](https://github.com/anthropics/sandbox-runtime)?

```yaml
status:   open
outcome:  open; only tenter both locked .git and let the agent commit. Sandlock starts faster and keeps a replaced file closed. The other two were read, not run
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
run:      tenter v1.7.0-6-g5e324ee, commit 5e324ee; Sandlock v0.9.3, commit 9b3f18b
read:     Sandcastle v0.21.0, commit 4faceba; sandbox-runtime v0.0.84, commit 49abe53
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1, curl 8.18.0
method:   one throwaway repository with two worktrees, and the same commands in each sandbox and in none, on a machine that was busy with other work
```

**Sandcastle and `sandbox-runtime` were not run.**
Both are Node programs, and this repository's own rules for automated runs refuse those.
All that is said of them here comes from the source and documentation of the versions above, and is marked *read*.
What is said of tenter and Sandlock was *run*, unless it is marked.

## The four side by side

| What a user would choose by | tenter | Sandlock | Sandcastle's `bwrap` sandbox (*read*) | `sandbox-runtime` (*read*) |
| --- | --- | --- | --- | --- |
| **What it is** | A program, with a daemon for each project | One program, with no daemon | A library that drives agents and makes their sandboxes | A program and a library |
| **Systems** | Linux | Linux 6.12 or newer (*read*) | Linux, WSL2, and macOS by another sandbox | Linux, macOS, and Windows as an alpha |
| **Files that no line opens** | Do not exist | Refused, but their names and sizes can be asked for | The home folder is hidden; `/usr`, `/etc`, `/opt` and every folder in `PATH` can be read | Can be read, unless they are listed as closed. On Linux a folder listed as closed is replaced by an empty one |
| **`.git` locked, worktree writable** | Yes, by itself | For a `.git` folder, in a form that failed in 7 of 10 timed builds. Not for the `.git` file of a linked worktree | No. Hooks, settings and pointers are locked, the rest is open | Yes, when listed. Otherwise as Sandcastle, with a shorter list |
| **The agent commits** | Yes, with `.git` locked | Only with `.git` open for writing | Yes, `.git` is open | Only with `.git` open for writing |
| **A closed `.env`** | Closed. **Open again when it is replaced outside** | Closed, also when it is replaced | **No line can close a file** | Closed, also by a pattern, but on Linux by a mount over the file that was there at the start, so a replaced file is likely open again as in a tent; not tried |
| **One open address** | Yes, by name | Yes, by the numbers the name had at the start (*read*) | **No. The network is open** | Yes, by name |
| **`Ctrl-C` in a terminal** | Works | Works | Refuses interactive use | Likely ends the sandbox, see [below](#part-2-ordinary-work) |
| **A start and end, median** | 56 ms | **7 ms** | Not measured | Not measured |
| **40 at once, all ready after** | 1.6 s | **0.3 s** | Not measured | Not measured |
| **Memory for each, beside its program** | 1.5 MB with the daemon and the proxy that all tents share, about 1.1 MB without | 1.4 MB | Not measured | Not measured |

### Where another one is better than tenter

- **Sandlock starts eight times as fast**, and needs no `tenter up`, no daemon and no namespace (*read*).
  For an agent that runs for minutes, 56 ms is not felt. For a sandbox around each single command it would be.
- **Sandlock keeps a closed file closed when a program outside replaces it.** In a tent the new `.env` could be read.
  Many editors save in that way, and [limits.md](../design/limits.md#secrets) says so.
- **Sandlock can limit memory, processes and processor time** (*read*). tenter has no such line.
- **Sandlock says how to go on after some failures**, by a hint after the output.
  It prints the hint when it was started with `--profile-file` and the program ended with an error;
  the locked form, which was started with arguments, gave none.
  tenter says it only where [the program shows the proxy's answer](#what-tenter-should-take-from-it).
- **Sandcastle and `sandbox-runtime` also work on macOS**, and `sandbox-runtime` on Windows (*read*).
- **Sandcastle and `sandbox-runtime` leave git as it is** (*read*), so that merges, rebases and tags work with no list.
  The price is that an agent can change the history and every branch.
- **Sandcastle makes worktrees, runs agents in them and merges** (*read*), which tenter leaves to others.

### Where tenter is better

- It is the only one here that locks all of `.git` and still lets the agent commit.
- Against Sandlock, a file of the home folder is absent in a tent, name and all.
  Sandcastle hides the home folder too, and `sandbox-runtime` can on Linux when it is listed under `denyRead` (*read*).
- It has ready packs for git and Go, so its policy is shorter than Sandlock's.
  Sandlock's needed every folder of the system, the caches and a folder for temporary files by name.

## Part 1: the same policy in each

The folder `code` lies in a home folder of the trial's own.
It holds the repository `shop` and its linked worktree `shop-work`.
The agent works in `shop-work`. In a linked worktree `.git` is a file that points to a folder below `shop/.git`.

**tenter**, started with `tenter run --write .` in `shop-work`, so that the rest of `code` can only be read:

```yaml
path:     ..
write:    [.]
exclude:  [.env]
packs:    [git, go]
commands: [curl]
network:  [example.com]
```

All of the policy could be expressed.

**Sandlock**, started with `sandlock run --profile-file sandlock.toml --`:

```toml
[program]
clean_env = true
env = { HOME = "<home>", PATH = "/usr/bin:/bin", LANG = "C.UTF-8", TERM = "xterm", TMPDIR = "<tmp>" }

[filesystem]
read  = ["/usr", "/bin", "/lib", "/lib64", "/etc", "/dev", "/proc", "${HOME}/.gitconfig", "${HOME}/code/shop"]
write = ["${HOME}/code/shop-work", "${HOME}/go/pkg/mod", "${HOME}/.cache/go-build", "<tmp>", "/dev/null", "/dev/tty"]
deny  = ["${HOME}/code/shop/.env", "${HOME}/code/shop-work/.env"]

[network]
allow = ["example.com:443"]
```

Parts 2 to 4 also gave `--env GOCACHE=<cache>` and `-w <cache>`, for a build cache of Sandlock's own.

What it could not express:

- **The lock on the `.git` file of `shop-work`.** The agent could write in it and move it away.
  `shop/.git`, with the settings and hooks, held, since it lies in a folder that is only read.
- **"Every `.env`".** Each must be listed by its full path.
- **Home out of sight.** What is not listed is refused,
  but `stat` still gave the size of a closed file in the home folder and of `.env`.

**A `.git` folder can be locked, in another form.**
In the main checkout `shop`,
these arguments, given beside those that open the same system folders, caches and address as the profile,
made `.git` read-only while the rest could be changed,
and neither writing in it nor moving it away worked:

```text
--chroot / --cwd <shop> -w <shop> --fs-mount <shop>/.git:<shop>/.git:ro --fs-deny <shop>/.env
```

It is called *the locked form* below.
It takes one argument for each `.git`, so it covers none that is made later.
For the `.git` file of `shop-work` it gives no usable sandbox,
since `.git` itself then answers `Not a directory` and git cannot work there.
A mount leads to a folder and not to a file, by the documentation.

**`sandbox-runtime`** (*read*). By its README this says all of the policy, but it was not tried:

```json
{
  "network": { "allowedDomains": ["example.com"], "deniedDomains": [] },
  "filesystem": {
    "denyRead": ["~", "**/.env", "~/code/shop/.env"],
    "allowRead": [".", "~/.gitconfig", "~/code/shop", "~/go", "~/.cache/go-build"],
    "allowWrite": [".", "~/go/pkg/mod", "~/.cache/go-build"],
    "denyWrite": ["~/code/shop/.git"]
  }
}
```

- The pattern for `.env` starts at the current folder, which is why the `.env` of `shop` has a line of its own.
- On Linux it closes a file by a mount over the file that is there at the start,
  so a replaced `.env` is likely open again, as in a tent.
  Of patterns on Linux its README says that "a file that appears later is not covered".
- It locks the `.git` file of a linked worktree by itself.
- Everything outside the home folder can still be read.

**Sandcastle** (*read*). The options of `bwrap()` are `env`, `mounts` and a limit on output,
so little of the policy can be written:

```ts
await createSandbox({ sandbox: bwrap({ mounts: [{ hostPath: goCache, sandboxPath: goCache }] }), /* branch */ });
```

- The worktree is writable and the home folder hidden, with no line.
- **`.git` cannot be locked as a whole.** It is mounted for writing,
  with `config`, `hooks`, `info` and the pointers between worktrees read-only over it (`src/protectGitMounts.ts`).
- **A file cannot be closed.** A mount can only show a place at its own path.
  A worktree that Sandcastle makes has no ignored `.env`, but the checkout you stand in has.
- **The network cannot be limited.** Its guide says that `bwrap()` "has no such option".

## Part 2: ordinary work

| The work | tenter | Sandlock | Sandlock, the locked form |
| --- | --- | --- | --- |
| Read and write a file | Works | Works | Works |
| `git status` | Works | Works | Works, with an error line (1) |
| `git add`, `git commit` | Works | Works with a change (2) | Works with the same change, which removes the lock |
| `go build` | Works | Works | Fails in 7 of 10 timed tries (3) |
| Start the built program | Works | Works | Works with a change (4) |
| `curl` to the open address | Works, 200 | Works, 200 | Works, 200 |
| `curl` to another address | Refused (5) | Refused (6) | Refused (6) |
| A file in `/tmp` | Works, in a `/tmp` of its own | Works with a change (7) | As Sandlock |
| `ps` | Works, shows only the tent | Does not work (8) | Not tried |
| A terminal: `Ctrl-C`, jobs, a new window size, the exit code | Works | Works | Works |
| A file that is changed or replaced outside | The new content is seen | The same | The same |
| **A closed `.env` that is replaced outside** | **Can be read** | Stays closed | Stays closed |

1. `error: unable to open '.git/sequencer/todo': Permission denied`
2. `fatal: Unable to create '<shop>/.git/worktrees/shop-work/index.lock': Permission denied`.
   With `-w <shop>/.git` both work, and the agent can then also change `.git/config`, which was tried.
3. `open /usr/lib/go-1.26/src/runtime/debugcall.go: permission denied`, each time for other files.
   See [part 3](#part-3-speed).
4. `/proc/self/fd/5: Permission denied`. In this form a new file never gets the right to be started,
   since it is made with the mode `0666` (`crates/sandlock-core/src/chroot/dispatch.rs`, line 696, *read*).
   After `chmod +x` it starts.
5. `curl: (7) CONNECT tunnel failed, response 403`
6. `curl: (6) Could not resolve host: www.wikipedia.org`
7. `/tmp/trial-1344725: Permission denied`. With `-w /tmp` it works,
   in the `/tmp` that all programs of the machine share.
8. `Error, do this: mount -t proc proc /proc`

**The other two** (*read*):

- Both start `bwrap` with `--new-session --die-with-parent`, the pair with which `Ctrl-C` ended the whole sandbox in
  [an earlier trial](tent-coverage-study.md#terminals). That is likely to hold for `sandbox-runtime`.
  Sandcastle's `interactive()` stops with "interactive() is not supported on native providers".
- Both give a program in the sandbox no way to commit while `.git` is locked.
- `sandbox-runtime` reaches the network through a proxy, as tenter does,
  so a program that ignores the proxy variables has none.

## Part 3: speed

`go build` with an empty cache and a run of the built program took the place of `go test`,
which the same rules for automated runs refuse here.
Each sandbox had a build cache of its own.
All were run by turns, and the order was moved one step for each round.

| | None | tenter | Sandlock | Sandlock, the locked form |
| --- | --- | --- | --- | --- |
| Start and end around `true`, 20 times: median | 1 ms | 56 ms | 7 ms | 6 ms |
| Slowest | 1 ms | 240 ms | 20 ms | 8 ms |
| Build and run, 5 times: median | 8.0 s | 9.1 s | 10.5 s | 4 of 5 failed |
| Fastest and slowest | 6.2 s, 10.2 s | 7.8 s, 12.0 s | 9.1 s, 13.8 s | The one that worked took 10.9 s |

- The load average over one minute was 32 to 34 during the starts, and 32 to 50 during the builds.
- **The ranges of the builds overlap**, so the order between tenter and Sandlock is not certain.
  The medians of both lie above that with no sandbox, but their ranges overlap that one too,
  so the cost is not certain either.
- tenter's build had its temporary files in the tent's own `/tmp`, and the others in a folder on the disk.
- **The failures of the locked form** were hard to believe, so its five builds were repeated once.
  Three of the five failed again.
  Six of the seven failures were refusals to open files of Go's own library, which the sandbox had been given,
  and one was `fork/exec …/compile: invalid argument`.
  The few builds in this form before the timing, while part 2 was tried, had all worked.
  The cause was not looked for. The load was 54 to 67 in the repeat.
  Whether it also happens on a quiet machine is not known.

## Part 4: 40 at once

Each sandbox printed a line and then waited. One kind at a time was started, all 40 at the same moment.

| | None | tenter | Sandlock | Sandlock, the locked form |
| --- | --- | --- | --- | --- |
| Ready, median | 41 ms | 1432 ms | 134 ms | 140 ms |
| All 40 ready | 77 ms | 1600 ms | 288 ms | 268 ms |
| Own memory of all, the waiting programs included | 49 MB | 109 MB | 104 MB | 106 MB |
| The same for each, without the program | | 1.5 MB | 1.4 MB | 1.4 MB |
| Shared memory counted by share | 54 MB | 97 MB, without the daemon and the proxy | 100 MB | **250 MB** |
| Processes for each, beside the program | 0 | 4, and 2 for the whole camp | 2 | 2 |
| All ended after | 9 ms | 796 ms | 22 ms | 38 ms |

- Own memory is `RssAnon`, summed over the processes. Memory by share is `Pss`,
  which the kernel does not show for the camp daemon and the proxy. They held 17 MB of their own when the 40 had ended.
- tenter's own memory includes the daemon and the proxy, which all tents share,
  and the figures of the others leave them out.
  Without them a tent takes about 1.1 MB beside its program:
  the 80 `bwrap` processes held 17.1 MB and the 81 `tenter` processes 39.0 MB,
  of which the daemon held 11.6 MB when the 40 had ended.
- **The locked form copies each program into memory before it starts it** (`crates/sandlock-core/src/chroot/dispatch.rs`, *read*),
  so 40 of the same program are 40 copies.
- The load average was 49 to 51. At least 7.2 GB of memory was available all the time.
- All 40 started in each. More than 40 tents are covered by [the trial with 120](scale-trial.md).

## What tenter should take from it

**Nothing that changes how tenter is built.** Two small things are worth a decision:

1. **Say why an encrypted request was refused where more programs show it.**
   The proxy answers with a good text that names the line to add, and `curl` shows it for a plain `http` address.
   For `https`, `curl` prints only `CONNECT tunnel failed, response 403`, so the agent does not learn of the line.
   `sandbox-runtime` puts the reason in the status line of that answer, after the number (*read*), which many programs print.
   `curl` without `-v` does not, so for it only a line from `tenter run` itself, as Sandlock's hint, would help.
   **Advice:** take the status line, and leave the hint, since `tenter log --refused` has the addresses.
2. **A closed file that is replaced outside.**
   Sandlock holds here because a program outside judges every opening of a file (*read*).
   [The study of Sandlock](study-sandlock.md) advised against that program, and this trial gives no reason to change it:
   the form of Sandlock that leans on it most (*read*) is the one that failed in the builds.
   **Advice:** leave it. The limit is written down, and secrets kept outside the opened folders are not touched by it.

## Corrections to the earlier studies

- [study-sandlock.md](study-sandlock.md#conclusion) said that Sandlock cannot express a read-only `.git` in a writable folder.
  **It can for a `.git` folder that is listed**, by the locked form, and the study now says so.
  This is no news in v0.9.3, which is six commits older than what the study read.
  The conclusion stands: the form covers no `.git` file of a linked worktree and none made later, and failed in ordinary builds.
- The other claims of the three studies that this trial met still hold for the versions here.

## How it was run

- **Sandlock was built in a tent** with only `index.crates.io` and `static.crates.io` open, in 2 min 24 s.
  It needed the Rust toolchain, `cc`, `ld`, `as`, `ar`, `/usr/include` and the folders of `gcc`.
- The programs then ran outside a tent, with a home folder of their own, an environment with six variables, and no login.
- **tenter's folder under `/run/user`** cannot be moved by a setting.
  Everything therefore ran in a mount namespace where a folder of the trial stood in its place,
  so that the user's own camps were not touched.
  That puts each sandbox inside one more user namespace.
  What it does to the times was not measured, and it was the same for all.
- **The first run of the terminal was thrown away.**
  It was started in the background, where `Ctrl-C` is ignored, also with no sandbox.
- The runs of the four parts took about ten minutes together.
- Nothing used `sudo`, and no setting of the machine was changed.
- No fault was found in tenter.

## What was not tried

- **Sandcastle and `sandbox-runtime`**, in any part but the first.
- `go test`, for the reason given in part 3.
- A real agent, a model or a login.
- Attacks. Whether a lock holds against someone who wants to break it is for [the other trials](escape-hunt.md).
- A quiet machine, a kernel without Landlock, and Ubuntu's limit on namespaces turned on.
  Sandlock makes no namespace by default (*read*), so it should not meet that limit.
- Sandlock's other forms: its copy-on-write, its rules for web requests, and its mode without a supervisor.
- Why the locked form is refused files that it has been given.

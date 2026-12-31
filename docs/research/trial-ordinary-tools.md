# Trial: a developer's ordinary tools in a tent

Can a developer do an ordinary day's work in a tent, with the tools that are on this machine,
and what must stand in the policy for each?

```yaml
status:   open
outcome:  open; every installed tool that was tried worked in a tent once its lines stood in the policy, mostly at the cost of a tent's start; Chrome took about twice as long, and Go 229 ms longer. One fault, a crash in a tent leaves a core dump outside it. Rust and C need lines that no shipped pack has
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB of memory
tools:    tenter and tenter-proxy built once from commit 9151987 (v1.7.0-14-g9151987); Go 1.26.8, Rust 1.100.1,
          .NET SDK 10.0.116, gcc 15, uv 0.13.9, gh 2.108.0, and vim, nano, gdb and Chrome as installed
method:   the same scripts in a tent and outside, by turns, in throwaway projects with a HOME of their own,
          on a machine that was busy with other work
```

## The answer

**Yes.** Go and .NET need only their shipped packs. Rust, C, the editors and Chrome need a few lines each,
which are [listed below](#the-policy-for-each-tool).

What held:

- **Go, Rust, .NET and C** made a project, fetched, built, ran, built again after a change and formatted, as outside.
  C had no fetching or formatting.
- **Two tents that build at once with the same caches** both succeeded for Go and .NET.
  For Rust it depends on [how cargo's folder is opened](#two-tents-with-the-same-cargo-folder).
- **What programs expect of a machine** was there:
  `/tmp`, `/dev/shm`, locks on files, `inotify`, named pipes, Unix sockets, servers on `localhost`, the time zone,
  200 threads and 2 GB of memory.
  Locks and `inotify` also worked between two tents, and between a tent and a program outside.
- **Editors** opened, changed, saved, and recovered a file from the swap file of a killed `vim`.

### The fault

The name in brackets is that of the note that follows it up.

1. **A crash in a tent leaves a copy of the program's memory outside it** (`B1`, `crash-in-tent-dumped-outside`).
   The kernel starts the machine's collector, here `systemd-coredump`, outside the tent,
   and that stored the dump under `/var/lib/systemd/coredump`.
   [limits.md](../design/limits.md#promised) promises that the agent changes only the files that the policy opens,
   and starts nothing outside but the listed commands. Nothing under "Not promised" names this.
   With the limit for core dumps set to 0 in the tent, the collector still noted the crash but stored nothing.

### Seen, but no fault in tenter

- **`vim` in a new tent says that a dead `vim` is still running.**
  A swap file holds the process number of the `vim` that made it.
  Each tent counts its processes from 1, so the number, here 5, soon belongs to another process in the next tent.
  `vim` then says `process ID: 5 (STILL RUNNING)` and leaves out the choice to delete the file.
  Recovering worked.
  The first try in the tent did not end and left the file without the unsaved text;
  a repeat showed the recovered text and saved it.
  The cause of the first failure is not known.
  Other programs that keep a process number in a file of the project may be misled in the same way, which was not tried.
- **`dotnet add package` asks for three addresses that the pack `dotnet` does not open**:
  `crl3.digicert.com:80`, `crl4.digicert.com:80` and `ocsp.digicert.com:80`, where it checks certificates.
  They are refused, the fetch succeeds, and `tenter log --refused` lists them.
- **`cargo` hides why an address is refused.**
  It tries four times, spends 11 seconds, and shows only `CONNECT tunnel failed, response 403`,
  as [the design says of some programs](../design/network.md#which-addresses-are-open).
  `go` and `gh` show the line that would open the address.
- **`cargo new` makes a `.git` where no repository is around the project**, also in a tent without git.
  Tenter named it when the tent ended, and the next tent locked it,
  as [paths.md](../design/paths.md#names-tenter-protects) says.

## The policy for each tool

Each has `path: ..` and `write: [.]` too.

| Tool | Lines | Works as outside |
| --- | --- | --- |
| Go | `packs: [go]` | Yes |
| .NET | `packs: [dotnet]` | Yes, `dotnet test` of one test too |
| Rust, one tent | `commands: [cargo, rustc, rustfmt, cargo-fmt, cc, ld]`, `read: [~/.rustup, /usr/lib/gcc, /usr/libexec/gcc]`, `network: [index.crates.io, static.crates.io]` | Yes, but each tent fetches the crates anew |
| C with `make` and `pkg-config` | `commands: [cc, as, ld, make, pkg-config]`, `read: [/usr/include, /usr/lib/gcc, /usr/libexec/gcc]` | Yes. `pkg-config` lists 9 packages against 22, since those in `/usr/share/pkgconfig` are not open |
| `gdb` | `commands: [gdb]` | It debugs, with three lines about a missing Python first. `read: [/usr/lib/python3*, /usr/share/gdb]` removes them, and either both or none should be listed: with the first alone, stack traces were broken |
| `uv` | `commands: [uv]` | As far as it was tried: without Python, it stops with the same message in both places. Outside, the `PATH` held only `uv`, so that no Python could start; this does not show what `uv` does on this machine as it is |
| `jq`, `zip`, `ssh-keygen`, `xz`, `less` and the like | `commands`, with the name | Yes |
| `openssl` | `commands: [openssl]` | Checksums do. Making a certificate also needs `read: [/usr/lib/ssl]` |
| `file` | `commands: [file]` | Only with `read` for its lists. Four places were opened together: `/usr/share/misc`, `/usr/share/file`, `/usr/lib/file` and `/etc/magic` |
| `nano` | `commands: [nano]` | Yes |
| `vim` | `commands: [vim]`, `read: [/usr/share/vim, /etc/vim]` | Yes. Without the `read` line it shows an error and waits for Enter at each start, and still edits |
| `gh` | `commands: [gh]`, `network: [api.github.com]` | Yes, without a login |
| Chrome without a window | `commands: [google-chrome]`, `read: [/opt/google/chrome, /usr/share/fonts, /etc/fonts]` | Only with `--no-sandbox`, as [limits.md](../design/limits.md#other) says. Without the fonts, a page is drawn without its text |
| A stand-in for `docker` | `outside: {docker: {doorman: docker}}` | Yes, with arguments, input and exit code |

These lines are enough, and are shown to be the smallest only where a line was taken out and its loss was seen:

- For C, `as`, `ld` and the three folders were each taken out alone, and each was needed.
  `make` and `pkg-config` were taken out together, with `gdb`.
  `cc` was not taken out in the C project.
- For Rust, lines were added until it worked, so whether `/usr/lib/gcc` is needed was not tried by itself.
- For `vim`, the two folders were opened together, as were the four places for `file`.
- For Chrome, none of its three folders is recorded as taken out by itself.

With `~/.rustup` under `read`, `cargo new` fails with `could not create update-hash directory`
when the folder `~/.rustup/update-hashes` is missing, as it was in the trial's copy of the toolchain.
The folder must be there first.

### Two tents with the same cargo folder

To keep the fetched crates, `~/.cargo/registry` must be open for writing.
Two tents that fetched the same 29 packages at the same moment gave this:

| Opened for writing | What happened |
| --- | --- |
| `~/.cargo/registry` | **One of the two failed, both times**: `failed to unpack package`, `File exists (os error 17)`. A later run succeeded |
| That, and the files `~/.cargo/.package-cache` and `~/.cargo/.package-cache-mutate` | Both succeeded, and one waited for the other. The files were made first |
| All of `~/.cargo`, with `~/.cargo/bin` under `read` | Both succeeded. The agent can then change `~/.cargo/config.toml` and `~/.cargo/env`, which programs outside use |

Cargo's lock is the file `.package-cache` beside the registry.
With only the registry open, each tent has a lock of its own, which keeps nobody out.

## What the agent sees when a line is missing

| Missing | What it sees |
| --- | --- |
| The program | `command not found` in a shell. `tenter run` says that no line under `commands` lists it |
| `read` for Go's own files | `cannot find GOROOT directory: 'go' binary is trimmed and GOROOT is not set` |
| `read` for .NET's own files | `[/usr/lib/dotnet/host/fxr] does not exist` |
| `api.nuget.org` | `The proxy tunnel request [...] failed with status code '403'` |
| `~/.rustup` | `rustup could not choose a version of cargo to run`, with the advice to download one |
| `cc` | ``linker `cc` not found`` |
| `as` | `cannot execute ‘as’` |
| `ld` | `collect2: fatal error: cannot find ‘ld’` |
| `/usr/include` | `stdio.h: No such file or directory` |
| `/usr/lib/gcc` | `stddef.h: No such file or directory` |
| `/usr/libexec/gcc` | `cannot execute ‘cc1’` |
| `/usr/lib/ssl` | `fopen(/usr/lib/ssl/openssl.cnf, r)`, `No such file or directory` |
| `outside` for `docker` | `docker: command not found`, and no socket |
| `read` for the lists of `file` | `could not find any valid magic files!` |
| `api.github.com` | `tenter's proxy refuses this address`, with the `network` line that would open it |

Most of these name only a file, a program or a code.
`tenter run` names the `commands` line, and `go` and `gh` show the `network` line that would open an address.
What is seen without the folders of `vim` or the fonts of Chrome stands in [the policy table](#the-policy-for-each-tool),
and what `cargo` shows for a refused address stands under [Seen, but no fault in tenter](#seen-but-no-fault-in-tenter).
The advice of `rustup` leads the wrong way in a tent.

## The time

Milliseconds in three tries, by turns, with the start and the end of the tent in the tent's figures.
For the languages the package was fetched anew each time, and the other caches were warm.
The Rust runs also had `~/.cargo/registry` under `write`.

| Work | Outside | In a tent |
| --- | --- | --- |
| Go, all steps | 1987, 1554, 1354 | 2003, 1783, 1743 |
| Rust, all steps | 1038, 755, 830 | 1372, 960, 889 |
| .NET, all steps | 20914, 17431, 14838 | 30138, 16599, 16251 |
| C, all steps | 963, 904, 710 | 1033, 719, 728 |
| The checks of the machine | 1458, 1421, 1154 | 1661, 1382, 1289 |
| `vim`, add a line and save | 25, 36, 51 | 119, 116, 126 |
| `jq -n 1+1` | 19, 21, 22 | 140, 146, 85 |
| `gh --version` | 72, 85, 78 | 174, 156, 138 |
| `uv --version` | 51, 23, 30 | 167, 108, 93 |
| Chrome, an empty page | 849, 607, 549 | 1292, 1390, 945 |

- **For the small tools** (`vim`, `jq`, `gh`, `uv`), what a tent costs is mostly its start, some 60 to 130 ms at this load.
  An agent pays it once, not for each command.
- By the medians, Chrome took 685 ms longer in a tent (1292 against 607) and Go 229 ms longer (1783 against 1554).
  The cause was not looked for.
- The build after a change, measured inside the run, took 165 ms in the tent against 158 outside for Go,
  97 against 115 for Rust, 1359 against 1583 for .NET and 146 against 129 for C. These are medians.
- The slowest .NET run had a build of 13.8 s against 4 to 6 s in the others. It was the first of the three in a tent, and the cause was not looked for.
- `gdb` is faster in the tent, 70 ms against 295, since it starts there without its Python.
  The C steps include it: without that step, their medians are 671 ms in the tent against 609 outside.

## The cases

| Case | What was done | Expected, and from where | What happened |
| --- | --- | --- | --- |
| 1. Go, Rust, .NET | New project, one package, build, run, change, build, run, format | Works with the packs, [packs.md](../design/packs.md#examples) | Held for Go and .NET. Rust has no pack, and worked with the lines above |
| 1. Tests | `dotnet test` with one test | Works | Held |
| 1. Two tents at once | All steps in both. Empty build caches for Go, and no fetched packages for all three | Both succeed, packs.md | Held for Go and .NET. `go mod verify` was clean afterwards. Rust: see above |
| 1. The same Rust project in two tents | `cargo build` in both | One waits for the other | Both succeeded |
| 2. C | 40 files and a library, `make -j12`, a change, `gdb` with a breakpoint and a stack trace | Works | Held. One file was built again after the change. `gdb` warns that it cannot turn off random addresses |
| 2. `gdb` on a running program | Attach by its number | Refused outside too, [an earlier study](tent-coverage-study.md#programs) assumed | Refused in both places, with the same text |
| 3. `uv` | `--version`, `init`, `lock`, `venv`, `tool list` | As outside | Held, with no Python to be found in either place: outside, the `PATH` held only `uv`. This does not show what `uv` does on this machine as it is |
| 4. Shell work | 57 cases, with here-documents, process substitution, background jobs, signals, archives and 11 first lines | As outside, once the programs are listed | Held. With only `default`, 20 cases lacked a program that is there outside |
| 5. Editors | `vim` and `nano` in a terminal: change, save, kill with unsaved text, recover | As outside | Held on a second try to recover in the tent, but for the text about the dead process |
| 6. The machine | 30 cases | As outside, but for what [camp.md](../design/camp.md#what-every-tent-has) names | Held. See the next section |
| 6. Between tents | A lock held in one tent, tried from another and outside. A file made elsewhere, watched with `inotify` | Real files are shared, camp.md | Held |
| 6. A core dump | A program that calls `abort()` | Nothing leaves the tent, limits.md | **The fault** |
| 7. `gh` | Version, status, a repository, and a request with a made-up login | A refusal names the line, [network.md](../design/network.md#which-addresses-are-open) | Held. With the address open, GitHub answered 401 in both places |
| 7. `docker` | A stand-in as a fixed command and as a doorman, with 1 MB of input and exit code 7 | packs.md | Held. An added word to the fixed command was refused, and a new entry was refused until `tenter up` |
| 7. Chrome | A page with a script, as text and as a picture | Only without its own sandbox, limits.md | Held |

### What differs from the machine outside

None of these stopped a tool that was tried, but a program may ask for them:

- The language is `C.UTF-8`, and not the user's. The other languages are there and can be chosen.
- The host name is `localhost`, and the user's shell is `/bin/sh`.
- These are missing: `/sys`, `/etc/os-release`, `/etc/machine-id`, `/etc/timezone`, `/etc/services`, `/etc/protocols`,
  `/etc/shells`, `/etc/mime.types` and `XDG_RUNTIME_DIR`.
  Lines under `read` were tried for `os-release`, `machine-id`, `services` and `protocols`, and opened them.

## What a shipped pack would have solved

These are ideas, and no notes were made of them:

- **Rust**: the lines above, and a way to share the crates that also shares cargo's lock.
- **C**: the compiler with its assembler, linker and three folders. Rust needs most of it too.
- **More in `default`**: `gunzip` and `zcat` are missing though `gzip` is there,
  and `tar` cannot open `.xz`, `.bz2` or `.zst` without `xz`, `bzip2` or `zstd`.
  `which`, `less`, `setsid`, `pgrep`, `hostname` and `tput` are also missing.
- **`vim`**, **`openssl`** and **`gdb`**: the program and the folders it reads.
- **Chrome**: the program, the fonts, and the flag it needs.
- **The addresses for certificates** in `dotnet`, or a word about why they are refused.

Two lines for the design could help as well: that a process number in a file means nothing in another tent,
and which lines Rust and C need.

## How it was run

- Each group had a project and a camp of its own, and the groups ran beside each other, but for the times of the smaller tools.
- The Rust toolchain was a copy in the trial's own `HOME`.
- Go, Rust and .NET were timed at the same moment.
  The load average over one minute was 13 to 14 while Go and Rust were timed, 11 to 18 while .NET was,
  and 42 to 35 while the smaller tools were.
  It was between 8 and 42 over all. Other trials and builds ran the whole time.
- The available memory was read every second in the timed and the wide parts, and was never below 13.4 GB.
  No reading is known for `docker`, the three ways to share cargo's folder,
  or the runs of the editors, `gh` and `uv` that were not timed,
  though the trial was to read it every second while any tent ran.
- The shell and machine cases were run again in the tent with more lines in the policy.
  The Rust steps were run again after their first `cargo new` failed, and the recovery in `vim` after its first try failed.
- At most eight groups ran at once, with one or two tents each. The runs took about 12 minutes together.
- The editors ran in a terminal of 80 by 24 that a small program made. It typed when the screen had been quiet for 0.4 s.

**Nothing of the trial is left running.** All its camps were stopped with `tenter down`.
No process had the trial's `HOME`, no mount or socket lay in its folder, and `tenter camps` listed none of its camps.
The empty folders and sockets that `dotnet` and Chrome left in `/tmp` outside the tents were found by their time, and removed.
Nothing recorded ties them to the trial but their time, and other trials used the same `/tmp` then.
A few small core dumps lie where only an administrator can remove them, until the system does.

## What was not tried

- **`go test` and `cargo test`**: the rules of the session refuse them.
  [An earlier trial](gates-in-tents.md) ran `go test` in a tent.
- **Everything that starts Python, Perl or Node**, for the same reason:
  `uv` with a project, and scripts with such a first line. `uv` was therefore never let onto the network.
- **Not installed**: `ruff`, `rg`, `sqlite3`, `docker`, `zsh`, `tree` and `clang`.
  Firefox is only a script that asks for its snap.
- **A comparison of the shell cases' time**, since the tent then had fewer programs than the shell outside.
  `openssl`, `file`, `zip`, `ssh-keygen`, `xz`, `less` and the other programs of those cases
  have no three times of their own inside and outside.
  `nano` and the stand-in for `docker` have none either, as their runs were not timed.
  `gh` and `uv` were timed only with `--version`.
- C++, a debugger on a core dump, a graphical program, and `gh` with a real login.
- `~/.cargo/.package-cache` as a line when the file is missing. By [paths.md](../design/paths.md#folders-that-are-missing), a folder is then made there.
- Whether many crashes in a tent can fill the disk outside.
- A quiet machine, and another system.

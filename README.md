# tenter

tenter confines a process tree on Linux with Landlock.
It applies a ruleset built from the caller's list of grants, then starts the program it was given,
so the program and every process it starts stay inside what the grants allow.

The caller's grants file is the only source of what a program may reach:
tenter ships no grant list of its own and allows nothing the file does not list.

[docs/overview.md](docs/overview.md) maps the packages, the steps that start a restricted program,
what the restriction confines and how tenter is tested.

## Go package

Go code imports tenter as `github.com/Knatte18/tenter/tenter`, the module's one public package.
Its types are aliases for the implementation's under `internal/`, split by area:
`landlock` checks the kernel and applies the restriction, `grants` loads and resolves a grants file,
`contract` states a ruleset as a plain contract, and `beneath` opens paths without following links.
The `tenter` command lives in `cmd/tenter`.

## Requirements

- Linux on amd64 or arm64, with Landlock ABI 9 or later (Linux 7.1 or later).
- The kernel setting `dev.tty.legacy_tiocsti` at `0`, set as root with `sysctl dev.tty.legacy_tiocsti=0`.

## Running a program

```sh
tenter run --grants <file> -- <program> [<args>]
```

`--grants` is required: without it tenter starts nothing.
tenter takes these steps in order:

1. It checks that the kernel supports Landlock ABI 9 and that `dev.tty.legacy_tiocsti` reads `0`.
   A setting it cannot read counts as not `0`.
2. It loads the grants file.
3. It resolves the grants on the machine, with `~` standing for the home directory `$HOME` names.
4. It looks the program up on `PATH`.
5. It restricts itself to the grants: it closes every descriptor it inherited above standard error,
   applies the Landlock ruleset and installs a seccomp filter.
6. It replaces itself with the program, which keeps the caller's environment unchanged.

The program's exit status is tenter's, and every process the program starts stays under the same restriction.
No process can lift it.

### Exit statuses

When tenter itself fails, it prints one line opening `tenter:` on standard error and exits with:

| Status | Failure |
| --- | --- |
| 125 | a usage error such as a missing `--grants`, a refused kernel, a refused terminal setting, a bad grants file, no home directory, a grant that does not resolve, or a refused restriction |
| 126 | a program that exists but cannot be run, such as a directory, a file without permission, or a program outside every `exec` grant |
| 127 | a program that does not exist, or a bare name with no executable match on `PATH` |

These follow coreutils `env`, but for a bare name whose only match on `PATH` is not executable:
tenter skips that match and exits 127, where `env` exits 126.

## Grants file

A grants file is YAML with one top-level key, `grants`, mapping each grant's name to the grant:

```yaml
grants:
  system-usr:
    kind: path
    path: /usr
    access: [exec]
  system-lib:
    kind: path
    path: /lib
    access: [exec]
  project:
    kind: path
    path: ~/src/project
    access: [read, write]
```

The file lists everything the program reaches, the program itself and the libraries it loads included:
a program outside every `exec` grant does not start.

- `kind` is `path`, the one kind a grant has.
- `path` is absolute or opens with `~` for the home directory.
  A `*` in its last element matches files, such as `~/.ssh/*.pub`.
  A path that does not exist on the machine gets no rule.
- `access` lists some of:
  - `read`: read files and list directories;
  - `write`: every filesystem right but executing and connecting;
  - `exec`: read and execute;
  - `ioctl`: ioctl on devices;
  - `connect`: connect to unix sockets.

tenter refuses a file that holds no grant, an unknown key at any level, more than one YAML document,
or a grant it cannot check, naming the grant.

## What the restriction leaves open

The ruleset handles no network right, so a confined program reaches every host and port the machine reaches.

The restriction also leaves one channel open: the caller's controlling terminal.
The program holds it on its standard descriptors, or opens it through a grant on `/dev/tty`.
Such a grant's `ioctl` access reaches every terminal ioctl.
Landlock gates no ioctl on a descriptor opened before the restriction, and the seccomp filter allows ioctl.

The terminal check closes one use of that channel: TIOCSTI,
which pushes input into the caller's shell to run unconfined once tenter exits.
With `dev.tty.legacy_tiocsti` at `0`, the kernel refuses TIOCSTI to a process without `CAP_SYS_ADMIN`.
tenter checks the setting whether or not a standard descriptor is a terminal,
since a grant on `/dev/tty` reaches the controlling terminal either way.
Three uses stay open:

- A caller running tenter with `CAP_SYS_ADMIN`, such as root, keeps TIOCSTI open,
  since the kernel's refusal exempts that capability.
- A process the program leaves running in the caller's session can make its group the terminal's foreground group.
  It does so with TIOCSPGRP, and then reads what the caller types after tenter exits.
  Neither Landlock nor the seccomp filter gates the call.
- What the program writes to the terminal reaches the terminal emulator.
  The emulator's replies to query sequences arrive as the terminal's input.

Run a program you do not trust on a terminal of its own, such as a pane of a terminal multiplexer,
rather than on your shell's terminal.

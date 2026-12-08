# tenter overview

tenter confines a process tree on Linux with Landlock and a seccomp filter.
This document maps its packages, the steps that start a restricted program, what the restriction confines,
and how the code is tested.
The [README](../README.md) covers the command line, the grants file format and the exit statuses.

## Layout

| Package | What it does | Uses |
| --- | --- | --- |
| `tenter` | The module's one public package and the one import for Go code. Each type is an alias for an internal type, and each function delegates to an internal one unchanged. It also holds `Version`. | `internal/landlock`, `internal/grants`, `internal/contract`, `internal/beneath` |
| `internal/landlock` | Judges the kernel's Landlock ABI and its `dev.tty.legacy_tiocsti` setting, and applies the restriction to the calling process. Holds the Landlock ABI 9 filesystem rights, the `Rule` type and the seccomp filter. | `golang.org/x/sys/unix` |
| `internal/grants` | Loads the caller's grants file, resolves its path grants on the machine and builds the Landlock rules they yield. | `internal/landlock`, `gopkg.in/yaml.v3` |
| `internal/contract` | States a list of rules as a plain contract: the paths a restricted process may read, execute and write, and what it reaches beyond them. | `internal/landlock` |
| `internal/beneath` | Opens a path under a root and follows no symbolic link on the way, through `openat2`. | `golang.org/x/sys/unix` |
| `internal/landlocktest` | Decides whether a test that needs a working restriction runs, skips or fails. Only tests import it. | `internal/landlock` |
| `cmd/tenter` | The `tenter run` command: checks the machine, turns the grants file into rules, restricts itself and becomes the program. | `tenter` |

`cmd/tenter` imports the public package alone, so the command uses no more than an outside importer can.

## Starting a restricted program

`tenter run --grants <file> -- <program> [<args>]` takes these steps in order and stops at the first failure.

1. **Kernel check.**
   `LandlockABI` asks the kernel for its Landlock ABI, and `CheckKernel` refuses Landlock disabled or absent,
   and an ABI below 9.
2. **Terminal check.**
   `CheckLegacyTIOCSTI` refuses any content of `/proc/sys/dev/tty/legacy_tiocsti` but `0`,
   and a setting tenter cannot read counts as not `0`.
   The restricted program shares the caller's controlling terminal;
   with the setting at any other value, its TIOCSTI ioctl could push input into the caller's shell,
   which runs that input unconfined once tenter exits.
3. **Grants file to rules.**
   `LoadGrants` reads and checks the grants file.
   `ResolvePathGrants` expands `~` to the home directory, matches a `*` in a path's last element,
   resolves every symbolic link and drops a path that does not exist.
   `RulesFromPathGrants` makes one rule per resolved path,
   dropping from a rule on a single file the rights Landlock allows on directories alone.
4. **Program lookup.**
   The program is looked up on `PATH` before the restriction, as the unrestricted process.
5. **`Restrict`**, on one locked OS thread:
   1. It closes every open descriptor above standard error that is not close-on-exec.
      Go opens its own descriptors close-on-exec, so these are the ones tenter inherited;
      none of them reaches the program.
   2. It sets `no_new_privs`, which `landlock_restrict_self` requires.
   3. It creates a Landlock ruleset that handles every ABI 9 filesystem right and no network right,
      with the abstract unix socket and signal scopes, and adds each rule.
   4. It applies the ruleset with `LANDLOCK_RESTRICT_SELF_TSYNC`, so the kernel restricts every thread of the process.
      The kernel synchronises the threads because Go's `syscall.AllThreadsSyscall` refuses in a binary built with cgo.
   5. It installs the seccomp filter with `SECCOMP_FILTER_FLAG_TSYNC`, again on every thread.
      The filter refuses with `ENOSYS` every system call of a foreign ABI, such as x32 on amd64,
      and `clone3`, so glibc and Go fall back to `clone`.
      It allows every other call.
6. **Exec.**
   tenter replaces itself with the program, passing the caller's environment unchanged.
   The program and every process it starts inherit the restriction, and no process can lift it.

## What the restriction confines

**Files and directories** are reachable only through a rule, with the rights of the grant's access names:

| Access | Landlock rights |
| --- | --- |
| `read` | read files, list directories |
| `write` | every handled right but execute and connect to a unix socket |
| `exec` | read files, list directories, execute |
| `ioctl` | ioctl on devices |
| `connect` | connect to a unix socket file |

A rule covers its path and everything beneath it.
It covers the path with every link resolved, as the grant's path stood when tenter started.
The handled rights are fixed at ABI 9, so a restriction behaves the same on every kernel from ABI 9 on.

A descriptor opened before the restriction keeps the rights it was opened with.
After the descriptor close in step 5, the ones left to the program are standard input, output and error.

**Pathname unix sockets** are reachable only through a grant with the `connect` access, on the socket or its directory.

**Abstract unix sockets and signals** are scoped to the restriction's domain:
a restricted process connects to no abstract socket and signals no process outside its domain or a domain nested below it.

**The network is not confined.**
The ruleset handles no Landlock network right and the seccomp filter allows `connect`,
so a restricted process reaches every host and port the machine reaches.

**The caller's terminal** stays open to the program through its standard descriptors,
or through a grant on `/dev/tty`.
The terminal check closes TIOCSTI;
[the README](../README.md#what-the-restriction-leaves-open) lists the uses that stay open.

`ContractOf` states a list of rules in these terms for a reader who knows no Landlock.

## Kernel and platform

The restriction needs Landlock ABI 9 or later, which Linux 7.1 brings, on amd64 or arm64.
The seccomp filter names the native system call ABI of those two architectures.
On any other platform `LandlockABI` and `Restrict` answer `errors.ErrUnsupported`.
`OpenBeneath` and `OpenRegularBeneath` work on Linux on any architecture and fail elsewhere.

## Testing

`go test ./...` runs every test on any machine.
A test that needs a working restriction calls `landlocktest.Require`,
which skips it when the kernel check, or a check the test adds, refuses the machine.
With `TENTER_REQUIRE_LANDLOCK=1` such a refusal fails the test instead of skipping it,
so on a machine meant to run the restriction no test passes by skipping:
there, run `go vet ./...` and then `TENTER_REQUIRE_LANDLOCK=1 go test ./...`.

Tests that start a restricted process run it in a child copy of the test binary,
which an environment variable turns into the code under test, so the test process itself stays unrestricted.

| File | Covers | Needs a restriction |
| --- | --- | --- |
| `tenter/tenter_test.go` | `Version` is a semantic version without a leading `v`. | no |
| `tenter/facade_test.go` | Names every export of the public package, so a dropped export fails the build. | no |
| `internal/landlock/kernel_test.go` | `CheckKernel` and `CheckLegacyTIOCSTI` judging the kernel's answers. | no |
| `internal/landlock/restrict_linux_test.go` | A descriptor inherited without close-on-exec is closed by `Restrict`. | yes |
| `internal/grants/grants_test.go` | Loading a grants file and each refusal, `GrantsOf` picking one kind in name order, `~` expansion, and the rules a resolved list yields, with patterns, links, missing paths and single files. | no |
| `internal/contract/contract_test.go` | `ContractOf` listing each rule under the widest access it grants. | no |
| `internal/beneath/openbeneath_linux_test.go` | `OpenBeneath` and `OpenRegularBeneath` refusing links, escapes from the root, a fifo and a directory. | no |
| `internal/landlocktest/landlocktest_test.go` | `Decide` running, skipping or failing on a check's answer and `TENTER_REQUIRE_LANDLOCK`. | no |
| `cmd/tenter/main_test.go` | `tenter run`'s usage errors, and its failures before the program starts, each with its exit status and one line. | the failures only |
| `cmd/tenter/programs_test.go` | `sh`, `cat`, `ls`, `git` and `go` under fixture grants, each reaching what its grants allow and refused beyond, from child processes too; connecting to a granted unix socket and not to an ungranted one. | yes |

`programs_test.go` skips a program that is not on `PATH`.

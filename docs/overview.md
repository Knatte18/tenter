# tenter overview

tenter confines a process tree on Linux with Landlock and a seccomp filter,
in user, network and PID namespaces of its own.
This document maps its packages, the steps that start a restricted program, what the restriction confines,
and how the code is tested.
The [README](../README.md) covers the command line, the grants file format and the exit statuses.

## Layout

| Package | What it does | Uses |
| --- | --- | --- |
| `tenter` | The module's one public package and the one import for Go code. Each type is an alias for an internal type, and each function delegates to an internal one unchanged, but `Restrict`, which passes no TCP layer. It also holds `Version`. | `internal/landlock`, `internal/grants`, `internal/contract`, `internal/beneath` |
| `internal/landlock` | Judges the kernel's Landlock ABI and its `dev.tty.legacy_tiocsti` setting, and applies the restriction to the calling process. Holds the Landlock ABI 9 filesystem rights, the `Rule` type, the `TCPFence` layer and the seccomp filter. | `golang.org/x/sys/unix` |
| `internal/grants` | Loads and checks the caller's grants file with its `env` and `network` sections, resolves its path grants on the machine and builds the Landlock rules they yield. Builds the environment `env.keep` keeps and names the TCP layer the `network` section asks for. | `internal/landlock`, `gopkg.in/yaml.v3` |
| `internal/contract` | States a list of rules and a network policy as a plain contract: the paths a restricted process may read, execute and write, and what it reaches beyond them. | `internal/landlock`, `internal/grants` |
| `internal/beneath` | Opens a path under a root and follows no symbolic link on the way, through `openat2`. | `golang.org/x/sys/unix` |
| `internal/landlocktest` | Decides whether a test that needs a working restriction runs, skips or fails. Only tests import it. | `internal/landlock` |
| `cmd/tenter` | The `tenter run` command: checks the machine, turns the grants file into a policy and rules, and starts the program through a confined child in its own namespaces, staying as the child's supervising parent. | `tenter`, `golang.org/x/sys/unix` |

Of the module's packages `cmd/tenter` imports the public package alone,
so the command uses no more than an outside importer can.
The start sequence itself stays in `cmd/tenter`: starting a confined child from Go is not exported.

## Starting a restricted program

`tenter run --grants <file> -- <program> [<args>]` takes these steps in order and stops at the first failure.
The parent takes steps 1 to 5 and the child steps 6 to 9.

1. **Kernel check.**
   `LandlockABI` asks the kernel for its Landlock ABI, and `CheckKernel` refuses Landlock disabled or absent,
   and an ABI below 9.
2. **Terminal check.**
   `CheckLegacyTIOCSTI` refuses any content of `/proc/sys/dev/tty/legacy_tiocsti` but `0`,
   and a setting tenter cannot read counts as not `0`.
   The restricted program shares the caller's controlling terminal;
   with the setting at any other value, its TIOCSTI ioctl could push input into the caller's shell,
   which runs that input unconfined once tenter exits.
3. **Grants file to a policy and rules.**
   `LoadPolicy` reads and checks the grants file, its `env` and `network` sections included.
   `ResolvePathGrants` expands `~` to the home directory, matches a `*` in a path's last element,
   resolves every symbolic link and drops a path that does not exist.
   `RulesFromPathGrants` makes one rule per resolved path,
   dropping from a rule on a single file the rights Landlock allows on directories alone.
4. **Program lookup.**
   The program is looked up on `PATH` by the unrestricted parent.
5. **Namespace start.**
   The parent starts its own binary again as the child, with a hidden first argument that selects the child's role.
   The clone flags give the child new user, network and PID namespaces,
   since a multithreaded Go process cannot `unshare` a user namespace.
   The child maps its own uid and gid to themselves, holds `CAP_NET_ADMIN` as an ambient capability,
   runs in a process group of its own and gets `Pdeathsig` `SIGKILL`.
   The parent starts it from a goroutine locked to its OS thread until the child exits,
   since the kernel sends the death signal when the starting thread exits.
   The parent writes the rules, the TCP layer, the program's environment and command line,
   and whether it holds the terminal's foreground, to the child over an inherited pipe.
   A refused clone fails the start with 125, naming the settings that refuse an unprivileged user namespace.
6. **`lo`.**
   The child brings `lo` up,
   and lists its namespace's interfaces through netlink, refusing the start unless `lo` is the only one.
   A refused bring-up fails with 125 and the same settings.
7. **Capability drop.**
   The child clears every capability, its ambient set included, on a locked thread and from it runs its own binary again,
   under a second hidden role, keeping its pid, so it stays the namespace's init.
   An exec by a uid other than 0 grants the new image only its ambient and inheritable sets, which are empty,
   so it holds no capability on any thread;
   under uid 0 the child first sets the securebits that keep an exec from granting capabilities.
   The new image inherits the pipes, marks its status pipe close-on-exec, makes itself undumpable
   and reads what the parent wrote.
8. **`RestrictWithTCPFence`**:
   1. It closes every open descriptor above standard error that is not close-on-exec.
      Go opens its own descriptors close-on-exec, so these are the ones the child inherited;
      none of them reaches the program.
   2. It sets `no_new_privs`, which `landlock_restrict_self` requires.
   3. It creates a Landlock ruleset that handles every ABI 9 filesystem right,
      with the abstract unix socket and signal scopes, and adds each rule.
      Under `local_tcp: deny` the ruleset also handles binding and connecting TCP sockets and grants neither;
      under `allow` it handles no network right.
   4. It applies the ruleset with `LANDLOCK_RESTRICT_SELF_TSYNC`, so the kernel restricts every thread of the process.
      The kernel synchronises the threads because Go's `syscall.AllThreadsSyscall` refuses in a binary built with cgo.
   5. It installs the seccomp filter with `SECCOMP_FILTER_FLAG_TSYNC`, again on every thread.
      The filter refuses with `ENOSYS` every system call of a foreign ABI, such as x32 on amd64,
      and `clone3`, so glibc and Go fall back to `clone`.
      It allows every other call.
9. **Program start.**
   The child starts the program in a process group of its own with the environment `env.keep` keeps,
   and stays as the PID namespace's init.
   The init holds the caller's whole environment and is undumpable,
   so the program cannot read the init's `/proc` environ or mem files or trace it,
   and the program's own exec makes the program dumpable again.
   It reaps every process of the namespace, relays each forwarded signal to the program's group,
   and exits with the program's exit status, or 128 plus the number of the signal that ended it.
   The program cannot be the init itself, since a namespace's init ignores every signal it installs no handler for.

The child reports on the status pipe, one line each:
a failure before the program starts, with the exit status it chose and the line the parent prints;
the program's start; and each stop of the program.
The parent forwards SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGUSR1, SIGUSR2, SIGWINCH, SIGCONT and SIGTSTP to the child
until the child exits, and then exits with the child's status, or 128 plus the number of the signal that ended it.
It holds a signal that arrives before the program starts until the program has started.
When tenter held the terminal's foreground, the program's group takes it at the start;
at a stop the parent takes it back and stops itself.
A continue of the stopped program that finds tenter in the foreground has the child hand the foreground back to it;
one in the background continues the program without it.
When tenter started in the background, the program never takes the foreground:
a program that reads the terminal stops alone and stays stopped until tenter is killed with SIGKILL.

When the child exits, the kernel kills every process left in its PID namespace.
When the parent dies, `Pdeathsig` kills the child, and so the namespace's processes.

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
After the descriptor close in step 8, the ones left to the program are standard input, output and error.

**Pathname unix sockets** are reachable only through a grant with the `connect` access, on the socket or its directory.

**Abstract unix sockets and signals** are scoped to the restriction's domain:
a restricted process connects to no abstract socket and signals no process outside its domain or a domain nested below it.

**The network is closed under `access: none`.**
The program's network namespace holds `lo` alone, so it reaches no host, the machine's loopback services included.
Under `local_tcp: deny` the Landlock TCP layer also refuses every TCP bind and connect, on `lo` included;
under `allow` the program may bind and connect TCP ports on its own `lo`, and the namespace is the only fence.

**The environment** holds the variables `env.keep` names, with the values tenter's caller gave them, and nothing else.

**Processes** live in a PID namespace of their own and end with the child.
No mount namespace comes in, so `/proc` stays the host's, with the host's pids.

**The caller's terminal** stays open to the program through its standard descriptors,
or through a grant on `/dev/tty`.
The terminal check closes TIOCSTI;
[the README](../README.md#what-the-restriction-leaves-open) lists the uses that stay open.

`ContractOf` states a list of rules and a network policy in these terms for a reader who knows no Landlock.

## Kernel and platform

The restriction needs Landlock ABI 9 or later, which Linux 7.1 brings, on amd64 or arm64.
The TCP layer rests on rights Landlock ABI 4 brought, so it needs no check of its own.
The seccomp filter names the native system call ABI of those two architectures.
The start needs unprivileged user namespaces; the README's requirements name the settings that allow them.
On any other platform `LandlockABI`, `Restrict` and `RestrictWithTCPFence` answer `errors.ErrUnsupported`,
and `tenter run` refuses the start.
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
A confined program that must report what it sees from inside is the test binary again,
whose first argument names the probe it runs.

| File | Covers | Needs a restriction |
| --- | --- | --- |
| `tenter/tenter_test.go` | `Version` is a semantic version without a leading `v`. | no |
| `tenter/facade_test.go` | Names every export of the public package, so a dropped export fails the build. | no |
| `internal/landlock/kernel_test.go` | `CheckKernel` and `CheckLegacyTIOCSTI` judging the kernel's answers. | no |
| `internal/landlock/restrict_linux_test.go` | A descriptor inherited without close-on-exec is closed by `Restrict`. | yes |
| `internal/grants/grants_test.go` | Loading a grants file with its `env` and `network` sections and each refusal, the environment `env.keep` keeps, `GrantsOf` picking one kind in name order, `~` expansion, and the rules a resolved list yields, with patterns, links, missing paths and single files. | no |
| `internal/contract/contract_test.go` | `ContractOf` listing each rule under the widest access it grants, and stating the network reach of each `local_tcp` value. | no |
| `internal/beneath/openbeneath_linux_test.go` | `OpenBeneath` and `OpenRegularBeneath` refusing links, escapes from the root, a fifo and a directory. | no |
| `internal/landlocktest/landlocktest_test.go` | `Decide` running, skipping or failing on a check's answer and `TENTER_REQUIRE_LANDLOCK`. | no |
| `cmd/tenter/main_test.go` | `tenter run`'s usage errors, and its failures before the program starts, a refused restriction of the child included, each with its exit status and one line. | the failures only |
| `cmd/tenter/supervise_linux_test.go` | A namespace start the kernel refuses exiting 125 with one line naming the settings, through an injected failure, and the refusal of a namespace holding more than `lo`. | no |
| `cmd/tenter/confinement_linux_test.go` | A program's namespace holding `lo` alone and up, outside and loopback TCP under `deny` and `allow`, its empty capabilities and those of every thread of the namespace's init, a caller's variable the grants do not keep gone, the exit status of a signal, a signal sent to tenter reaching the program, and no process of the program outliving a killed tenter. | yes |
| `cmd/tenter/programs_test.go` | `sh`, `cat`, `ls`, `git` and `go` under fixture grants with a closed network, each reaching what its grants allow and refused beyond, from child processes too; connecting to a granted unix socket and not to an ungranted one. | yes |

`programs_test.go` skips a program that is not on `PATH`.

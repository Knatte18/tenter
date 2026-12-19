// Package cli holds the start sequence of `tenter run`, the freeze of `tenter freeze` and `tenter approve`'s approval.
// It also holds `tenter init`, which writes a template into the config directory,
// and `tenter events`, which prints a proxy events file readably.
// It exports the `tenter` command as [Command].
// The command runs a program confined with Landlock and seccomp, in user, mount, network and PID namespaces of its own.
// It goes without a layer the machine lacks when the approval of the program's config directory shows it missing.
//
// Usage:
//
//	tenter run [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]
//
// A program name is required unless the host built the command with [WithDefaultProgram].
// --set gives a placeholder's value, once per name.
// --label gives the start a label, which each of its proxy events carries.
// A label is at most 256 bytes of UTF-8 without a control character, and a nested start takes none from its outer start.
// tenter finds the config directory: TENTER_CONFIG_DIR when set, else `_tenter` in the start root.
// The start root is the first directory up from the working directory that holds a `.git` entry.
// Without one up to `/`, it is the working directory.
// It reads the directory's regular files once and refuses a directory holding any other entry.
// It reports which layers the machine enforces: `landlock`, `namespaces`, `proc` and `terminal`.
// `landlock` stands for Landlock ABI 9, `proc` for a private /proc, and `terminal` for `dev.tty.legacy_tiocsti` at 0.
// Before it parses a file, it refuses a directory whose files are not approved,
// and a layer enforced at the approval and missing now.
// A standing approval passes changed files.
// Once the start is prepared, tenter logs the change beside the approval store.
// It then moves the approval to the files and prints one line.
// A start refused before then does none of these.
// Its grants file, grants.yaml, lists everything the program may reach, its environment and its network.
// A file with required: true refuses any missing layer, and one with network.local_tcp allow a missing `namespaces`.
// A file with a git_check section refuses a missing `landlock`:
// without it the program could leave its cgroup and stop or kill the git check's watcher.
// Otherwise tenter prints one `not enforced` line naming the missing layers and goes on without them.
// Before the approval check tenter decides whether the start is nested in another tenter start.
// A start is nested when the confinement probe finds a tenter restriction.
// /proc/self/uid_map must then show a user namespace below the initial one.
// A nested start counts `namespaces` and `proc` as provided by the outer start and prints one line saying it is nested.
// It starts the program as a start without `namespaces` does, under a Landlock domain and seccomp filter of its own,
// or the filter alone where `landlock` is missing, as its line then says.
// It creates no proxy file, serves no proxy, reads no credential and skips the /proc entry check.
// Under network.access proxy it takes the outer start's proxy port from HTTPS_PROXY, http://127.0.0.1:<port>.
// The program gets the outer proxy variables.
// Under network.local_tcp deny it connects to that port alone, unless `landlock` is missing.
// tenter fills the file's placeholders from --set or the start root and checks each value.
// It expands the `~` of an env.set value opening with `~/` or `file://~/` with the home directory.
// Under network.access proxy it opens the proxy's events file, and under a daily budget creates its state and lock files.
// It creates a missing parent directory of either with mode 0700.
// With network.proxy.unix_socket set it binds the proxy's unix listener there.
// It resolves the grants and the read-only paths, and prints a line for each read-only path missing: skip skips.
// A read-only path under missing: forbid that does not exist yields its element, the first name on its way missing.
// With namespaces the config directory is a read-only path of every start, whatever the grants say.
// It refuses a grants file whose own read-only path is named tenter-config.
// It refuses a config directory whose path holds `${` or has a `*` in its last element.
// It refuses one reached through a link in a directory a write or socket grant covers.
// With namespaces it refuses one whose path no longer leads where its files were read.
// It refuses a grant that lets the program write or remove the events file or the state file.
// It refuses one that lets the program write or remove a file holding a token a trusted route accepts.
// A read-only path over the events file or a token file lifts those two refusals.
// It refuses one that lets the program open a lock file or a trusted route's credential file at all.
// It refuses a write or socket grant over the approval store, or inside it.
// It refuses one over a config directory approved as standing, or inside one, that no read-only mount keeps.
// It refuses a grant on one entry under /dev/pts other than /dev/pts/ptmx.
// A start without `namespaces` that is not nested refuses a grant that reaches /dev/pts.
// Such a grant lies at, beneath or above /dev/pts with read-file, write-file or device ioctl rights.
// It reads each trusted route's credential, where the route has one and names no field;
// a credential with a field the proxy reads at each request.
// Under a private /proc and Landlock it then refuses a grant that resolves to a process's /proc entry, pid 1's excepted.
// It resolves the git_check entries, refusing one whose path does not exist or is no directory.
// It refuses one whose path passes through a link in a directory a write grant covers.
// With a git_check entry it refuses a nested start, which can start no child in a cgroup of its own.
// It also refuses a grant with any access at or below tenter's own cgroup.
// So does it refuse one with write at, above or below a cgroup v2 mount.
// Through either the program could leave its cgroup.
// It looks the program up in the absolute entries of PATH.
// Before it starts the child, it records the git places of each git_check tree and the paths their config files name.
// It refuses where it cannot list a tree's root, and where it cannot parse a config file or one is larger than 16 MiB.
// It also refuses an include chain that loops or is more than 10 includes deep.
// It refuses one git directory's includes that name more than 10000 files or hold more than 64 MiB.
// So does it refuse a `~<user>/` path naming an unknown user.
// It refuses a directory below a root it cannot read where the program can write it or a write grant lies below it.
// It refuses a link leading where the program can write: outside every tree, under a .git or into a renamed directory.
// It records the gitlink entries of each recorded repository's index.
// It refuses an index holding the split-index or sparse-index extension, and one of a version other than 2, 3 or 4.
// It refuses one larger than 256 MiB, and one it cannot parse.
// It watches the directories of the read-only paths and the pins above them,
// and the directory of each forbidden element that a write or socket grant covers.
// It follows no link to such a directory.
// A refusal from the git check's record to the child's start renames aside each forbidden element that exists.
// Under a git_check entry it also creates the start's cgroup below tenter's own.
// It then starts the git check's watcher, a process of its own, before the child.
// It registers the start in a directory under the user's runtime directory, the registration file locked until the check.
// The watcher judges each git place and redirect path the program writes or changes during the start.
// On a finding it kills the start's cgroup and only then renames what it found.
// It judges no event while a hold of `tenter freeze` is live or its hold service still works on the record.
// A timed-out hold thaws the start while its check runs on.
// The events of that time it judges once the check has ended.
// Events that overflow the inotify queue meanwhile are lost events, which end the start.
// A hold asked for in that time waits for the first of those events to be judged, and the ones read after it are dropped.
// It then starts itself again as a child in new user, mount, network and PID namespaces, whose network holds lo alone.
// Under a git_check entry clone3 starts the child inside the start's cgroup,
// so every process of the program is born there, and the child's seccomp filter refuses io_uring_setup.
// Under network.access proxy the child listens on the proxy's port on lo and hands the listener to tenter.
// tenter serves the proxy on it, and on the unix listener, from outside the child's restriction until the child exits.
// The child makes every mount read-only but clones of the write and socket grants on directories and regular files.
// So the program changes no file's metadata outside them, and a refused write there answers EROFS.
// The child mounts a /proc of its PID namespace.
// It lists the processes of that namespace alone: the child and the program's.
// Without `proc` it keeps the host's /proc.
// The child pins the directories above the read-only paths and each forbidden element's nearest existing ancestor.
// It mounts the read-only paths read-only.
// It refuses the start where a watched directory is no longer the one the watch holds.
// Under a private section it mounts each private place, /tmp or the home, as an empty tmpfs, bounded by its size.
// It binds into the place what the grants and read-only paths name beneath it, and makes the links on the way.
// Under `landlock` each place adds a rule with its access; without `namespaces`, or nested, no place is mounted.
// For private.tmp a nested start makes a new directory under /tmp and adds a rule on it with the place's access.
// It names the directory in TMPDIR and removes it once the program has ended.
// A nested tenter that is killed with SIGKILL leaves the directory in place.
// Under `landlock`, where a grant reaches /dev/pts, it then mounts a new devpts instance there.
// It binds that instance's ptmx over /dev/ptmx, so the program reaches only the pseudo-terminals it opens itself.
// It restricts itself to the rules the grants give and to reading the config directory and the approval store.
// It starts the program with the environment the file gives.
// A host process that replaces a read-only path or pin ends the start, and so does a forbidden element that appears.
// Under a git_check entry every end of the start kills its cgroup.
// Once the start has ended, tenter kills that cgroup and waits up to 2 seconds for it to empty, and then for the watcher.
// The wait for the watcher counts only time in which no hold is live, and a last stop follows it.
// Only a watcher that answers neither the stop nor the last stop is killed.
// A cgroup still holding a process then leaves the start unsettled, with a line, and stays.
// Otherwise the cgroup's directory is removed once the watcher has ended.
// tenter then renames aside each forbidden element that exists, with a line for each.
// It then walks each git_check tree again, and renames aside each git place and redirect path the program changed.
// It reads each recorded index again, and renames the git place a gitlink entry the index gained leads to.
// Where it cannot rename that place, it renames the index where the program can write it.
// The line of that index names every such entry.
// It also renames aside a directory it cannot read where the program can write it, and a link such as the start refuses.
// It prints a line for each of them too, and one for includes the program grew past those bounds.
// The program and every process it starts stay inside the grants, and none outlives the child.
// Without `namespaces` the child runs in the caller's namespaces.
// It makes no mount read-only and mounts neither /proc nor a read-only path then, the config directory included,
// and keeps the refusals of the config directory.
// The proxy then listens on the host's loopback.
// The child kills what is left of the program's group when the program ends.
// A process that leaves the group can outlive tenter, and a killed child leaves the whole program running.
// A start with a git_check section is the exception, since tenter kills its cgroup once the child exits.
// tenter's own end of a start, on a host replace or a forbidden path appearing, reaches the program's group too:
// it signals the child through a pidfd, and the child kills the group.
// Without `landlock` the child installs the seccomp filter alone, and the grants confine nothing.
// tenter stays as the child's parent: it forwards signals to the child and exits with the program's exit status.
// After SIGHUP, SIGINT or SIGTERM the child kills the program's group once a grace period has passed.
// Under a git_check entry tenter times that grace itself and kills the start's cgroup once it has passed.
// While the child runs, the death of tenter's parent counts as a SIGTERM to tenter.
// tenter's death reaches a child without namespaces as a SIGTERM.
// A failure of tenter's own prints a line on standard error that opens with the command's name, `tenter:` standalone.
// A git check's findings, forbidden paths and a refused freeze can print several.
// Its exit status is 125 for a usage error, a refused start, or a start a host replace of a read-only path ends.
// It is 125 as well for a start a forbidden element ends, and for one after which a forbidden element is renamed aside.
// So is a start after which a forbidden element cannot be checked or renamed.
// So is a start whose git_check entry is refused, or whose git check cannot record a tree.
// So is one after which the git check renames a path aside, or cannot settle one.
// So is one the git check's watch ends on a finding.
// So is a watch refused at an inotify limit before or during the start, and a lost event of the watch.
// So is a watcher that stopped during the start and one that failed to start.
// So is a git_check start refused for its cgroup or a grant that reaches one, and one its cgroup's kill left unsettled.
// So is one whose registration directory or file cannot be made, and one with a grant over the registration directory.
// A refused start includes one not approved and one whose approval had a layer now missing.
// It also includes one whose standing approval's change cannot be recorded.
// So is a start whose approval was revoked or replaced since it was checked.
// It also includes one missing a layer under required: true, and network.local_tcp allow without `namespaces`.
// So is a start with a git_check section without `landlock`.
// So is a nested start under network.access proxy whose HTTPS_PROXY is missing or of another shape.
// So is a start refused for a grant on /dev/pts, and one whose private devpts mount fails.
// A --set for a placeholder the grants file does not declare is a usage error.
// It is 127 for a program that does not exist or is not found in PATH's absolute entries.
// It is 126 for a program that cannot be run.
// A program that a signal ends makes tenter's exit status 128 plus the signal's number.
//
// `tenter approve` approves a config directory, which a run needs:
//
//	tenter approve [--standing | --revoke-standing]
//
// It refuses when it runs inside a tenter confinement or cannot tell, and without a controlling terminal.
// It finds the config directory as a run does and refuses one whose grants file does not load.
// On /dev/tty it shows the diff of the files against the approved copy.
// It also shows the commits since that approval that touch the directory, and which layers the machine enforces.
// It writes the approval on the answer yes alone.
// --standing writes a standing approval, and shows before the question what that lets through.
// --revoke-standing turns a standing approval into an ordinary one over its files, showing and asking nothing;
// it refuses a directory without a standing approval.
// A plain approve ends a standing approval too.
// Its exit status is 125 for each refusal, any other answer and a failed write included, and it then writes nothing.
//
// `tenter init` writes a grants file from a template:
//
//	tenter init [--template <name or file>]
//
// --template names a template the binary carries, minimal by default, or a file by a path holding `/`.
// It writes the template's bytes unchanged as grants.yaml in the config directory a run would find.
// It creates that directory where it is missing.
// It refuses an unknown template, one that does not load as a grants file and an existing grants file.
// Each refusal exits 125 and writes nothing.
// It prints the file it wrote and the steps that follow: edit, commit, `tenter approve`, `tenter run`.
//
// `tenter freeze` runs a command with every registered git_check start that can write what it reads frozen and checked:
//
//	tenter freeze [-C <dir>] [--] <command> [<args>]
//
// It holds each matching start frozen and runs the command in <dir> outside every start.
// It releases the holds when the command exits.
// Its exit status is 125 for each refusal, which runs no command, 127 and 126 as for `run`, else the command's.
// It is 128 plus the signal's number for a command a signal ends.
//
// `tenter events` prints a proxy events file readably:
//
//	tenter events [--kind <kind>]... [--host <host>]... [--from <time>] [--to <time>] [--summary] <file>
//
// It prints one line per event in file order, with its time, start, kind and own fields.
// --kind, --host, --from and --to filter the events, and each one given must pass an event.
// A host is exact or *.<suffix>, and passes every event of the same start that shares the conn of an event naming it.
// --summary prints one row per host of the events that pass: connections, bytes up and down, and refusals.
// Without --summary, a line that is no JSON event is printed when no filter is given,
// and an event of an unknown kind that passes the filters is printed marked so.
// The output ends with a count of both, and neither is fatal.
// Its exit status is 125 for a usage error and for an events file it cannot read.
//
// A host mounts the command by adding [Command] to a command of its own with AddCommand.
// The host must:
//
//   - exit with the status of an [*ExitError] from the subtree and print nothing more,
//     in every process the subtree runs in, the hidden roles included;
//   - exit only from its own main, once the command returns;
//   - keep its package initialisers and the main code before and after Execute out of the tenter subtree,
//     which runs in the role processes before the restriction;
//   - keep its cobra.OnInitialize and cobra.OnFinalize functions out of that subtree too,
//     and under cobra.EnableTraverseRunHooks its persistent hooks;
//   - hand its arguments to Execute unchanged, since a role takes the arguments after its name unparsed;
//   - declare root persistent flags that act on their own, such as lym's --json, on its own commands instead of its root,
//     or accept what they do in the tenter subtree;
//   - for lym, leave `lym tenter` unwrapped by its outermost wrap.
//
// [ExitStatus] answers 125 for an error that is no [*ExitError], such as one a host's own code returns.
package cli

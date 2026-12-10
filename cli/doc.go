// Package cli holds the start sequence of `tenter run` and exports the `tenter` command as [Command].
// The command runs a program confined with Landlock, in user, mount, network and PID namespaces of its own.
//
// Usage:
//
//	tenter run [--set <name>=<value>]... [--] [<program> [<args>]]
//
// A program name is required unless the host built the command with [WithDefaultProgram].
// --set gives a placeholder's value, once per name.
// tenter checks the kernel and its terminal input setting.
// It finds the config directory: TENTER_CONFIG_DIR when set, else `_tenter` in the start root.
// The start root is the first directory up from the working directory that holds a `.git` entry.
// Without one up to `/`, it is the working directory.
// It reads the directory's regular files once and refuses a directory holding any other entry.
// Its grants file, grants.yaml, lists everything the program may reach, its environment and its network.
// tenter fills the file's placeholders from --set or the start root and checks each value.
// It expands the `~/` opening an env.set value with the home directory.
// Under network.access proxy it opens the proxy's events file, and under a daily budget creates its state and lock files.
// It creates a missing parent directory of either with mode 0700.
// With network.proxy.unix_socket set it binds the proxy's unix listener there.
// It resolves the grants and the read-only paths, and prints a line for each read-only path it skips.
// It refuses one that lets the program write or remove the grants file, the events file or the state file.
// It refuses one that lets the program write or remove a file holding a token a trusted route accepts.
// A read-only path over the grants file, the events file or a token file lifts those two refusals.
// It refuses one that lets the program open a lock file or a trusted route's credential file at all.
// It refuses a write or socket grant over the approval store, or inside it.
// It reads each trusted route's credential, where the route has one, and looks the program up on PATH.
// It watches the directories of the read-only paths and the pins above them.
// It then starts itself again as a child in new user, mount, network and PID namespaces, whose network holds lo alone.
// Under network.access proxy the child listens on the proxy's port on lo and hands the listener to tenter.
// tenter serves the proxy on it, and on the unix listener, from outside the namespace until the child exits.
// The child pins the directories above the read-only paths and mounts the read-only paths read-only.
// It restricts itself to the rules the grants give and starts the program with the environment the file gives.
// A host process that replaces a read-only path or pin ends the start.
// The program and every process it starts stay inside the grants, and none outlives the child.
// tenter stays as the child's parent: it forwards signals to the child and exits with the program's exit status.
// A failure of tenter's own prints one line on standard error that opens with the command's name, `tenter:` standalone.
// Its exit status is 125 for a usage error, a refused start, or a start a host replace of a read-only path ends.
// A --set for a placeholder the grants file does not declare is a usage error.
// It is 127 for a program that does not exist or is not found on PATH, and 126 for a program that cannot be run.
// A program that a signal ends makes tenter's exit status 128 plus the signal's number.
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

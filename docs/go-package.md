# Go package

Go code imports `github.com/Knatte18/tenter/tenter`, the module's public package for checking a policy,
beside `github.com/Knatte18/tenter/cli`, its public package for [mounting the command](#mounting-the-command).
`github.com/Knatte18/tenter/templates` carries the [templates](config-directory.md#templates) `tenter init` writes:
`Names` lists them, and `Lookup` answers a template's bytes by its name.
[overview.md](overview.md) maps the packages behind these.

## Checking a policy

A Go caller can check a policy before it starts tenter.

Loading and filling:

- `LoadPolicy` loads and checks a grants file, `ParsePolicy` checks the content of one the caller has read,
  and `CheckEnv` and `CheckNetwork` check sections the caller builds itself.
- `FillPlaceholders` answers the values of a policy's [placeholders](grants-file.md#placeholders) for one start
  from the values the caller gives and a start root, and refuses a value `tenter run` refuses;
  a value for an undeclared placeholder fails with an error that matches `ErrUndeclaredPlaceholder`.
- `Placeholder` is the type of a declaration, with the kinds `PlaceholderKindDir` and `PlaceholderKindFile`
  and the default `PlaceholderDefaultStartRoot`.
- `ExpandEnvSet` expands the `~` of a policy's [`env.set`](grants-file.md#environment) values
  opening with `~/` or `file://~/`.

Protected files and read-only paths:

- `ProtectedFiles` lists the files of a policy the program must not write or remove, such as the events file,
  or must not open at all, such as a lock file or a credential file;
  `CheckProtectedFiles` refuses a grant that reaches one.
- `ResolveReadOnlyPaths` resolves a policy's [read-only paths](grants-file.md#read-only-paths)
  into the mounts and pins a start makes.
- `CheckProtectedFilesUnderReadOnlyPaths` is the protected-file check of a start that mounts them:
  a read-only path over a write-protected file lifts its `write` and `socket` refusal,
  where [Refusals](grants-file.md#refusals) says.
  It holds only for a start that mounts the paths, as `tenter run` does;
  `CheckProtectedFiles` takes no read-only path and lifts no refusal.
- The grants file is no protected file:
  `tenter run` keeps the [config directory](config-directory.md#the-config-directory) read-only by a mount
  and binds it by its approval.

Approval and terminals:

- `ApprovalStorePath` answers the [approval store](config-directory.md#the-approval-store)'s directory,
  and `CheckApprovalStore` refuses a resolved grant that reaches the approval record: with `write` or `socket`
  over the store or inside it, over its change log or through a link on either path,
  and with any access over its lock file.
- `CheckDevptsWithoutNamespaces` refuses a resolved grant that reaches `/dev/pts`.
  It is for a process restricted without namespaces, where no private devpts instance can be shown.
- `CheckApproval` answers the approval check a start from a working directory makes, and writes nothing:
  its refusal matches `ErrNotApproved` for a config not approved,
  and `ErrLayerDropped` for a layer enforced at the approval and missing now.
  A standing approval passes changed files, and the check neither logs the change nor moves the approval.
  Inside another start it counts `namespaces` and `proc` as provided by the outer start,
  as `tenter run` does for a [nested start](nested-starts.md).

Confinement probe:

- `Confined` reports whether the calling process already runs under a restriction,
  one `Restrict` applied included; an error is never to be read as unconfined.
- `Confined` and `CheckApproval` run the caller's own binary again as a probe,
  so both take the command path of the mounted command:
  the names from the host root's child down to the `tenter` command,
  empty for a binary whose root is that command and `[tenter]` under `lym tenter`.
  tenter does not check the path; one that reaches no probe makes `Confined` answer an error
  and counts the `namespaces` and `proc` layers as missing.
- Under a restriction that does not let the caller execute its own binary, `Confined` answers an error, not true,
  so a caller restricted by `Restrict` grants `exec` on its binary.

Credentials, budgets and restricting:

- `ReadCredential` reads the credential file of a trusted route without `field`, once, as tenter does at the start.
  The proxy reads a credential with `field` from its JSON file at each request,
  as [a login renewed outside the start](network.md#a-login-renewed-outside-the-start) describes.
- `NewBudgetCounter` and `NewDailyCounter` count a proxy's uploads against the [budgets](network.md#budgets).
- `Restrict` and `RestrictWithTCPFence` restrict the calling process, but `Restrict` confines no network,
  `RestrictWithTCPFence` confines TCP alone, and neither keeps a read-only path read-only.
  The namespaces and the mounts come only from a confined child's start:
  a Go host starts one only by executing `cli.Command`, and no lower-level start is exported.
- `ContractOf` states the network reach of the policy it is given,
  which holds only for a start through `tenter run` that enforces every layer.
  It reads the rules alone, so it lists a path under a read-only path under `Write` when a rule grants write there.
  Its JSON lists a path the process may write and execute under both `write` and `execute`,
  and under `ioctl` each path whose devices it may make ioctl calls on.
  Its JSON names a directory the process may list and nothing more under `list`,
  such as the directory of a grant with `except`, whose reachable children it names by their access.
  The right to list such a directory reaches every directory beneath it too.

## Mounting the command

`cli.Command` answers a fresh `tenter` command, which a host mounts with Cobra's `AddCommand`,
as lym mounts it as `lym tenter`.
The command's verbs and roles return a `*cli.ExitError` for every exit status other than 0.
`cli.Command` takes options:
`cli.WithDefaultProgram` names the program `tenter run` runs when its command line names none.
`cli.ExitStatus` answers the status of an error the command returned,
and 125 for one that is no `*cli.ExitError`, such as one a host's own code returns
or one Cobra returns itself, as for a completion request with no argument.

A host must:

- exit with the status of a `*cli.ExitError` from the subtree and print nothing more,
  in every process the subtree runs in, the hidden roles included;
- exit only from its own `main`, once the command returns;
- keep its package initialisers and the `main` code before and after `Execute` out of the tenter subtree,
  which runs in the role processes before the restriction;
- keep its `cobra.OnInitialize` and `cobra.OnFinalize` functions out of that subtree too,
  and under `cobra.EnableTraverseRunHooks` its persistent hooks;
- hand its arguments to `Execute` unchanged, since a role takes the arguments after its name unparsed;
- declare root persistent flags that act on their own, such as lym's `--json`,
  on its own commands instead of its root, or accept what they do in the tenter subtree;
- for lym, leave `lym tenter` unwrapped by its outermost wrap.

## Releases

`tenter.Version` names the version a build is.
On main it holds the next release's version with `-dev`, such as `0.2.0-dev`.
A release commit sets it to the release's version without the leading `v`, such as `0.2.0`,
and the tag `v0.2.0` is set on that commit.
The commit after it sets the next `-dev` version.

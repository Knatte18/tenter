# Config directories and approval

## The config directory

A start reads its policy from one config directory:
the directory `TENTER_CONFIG_DIR` names when it is set and not empty, else `_tenter/` in the start root.
`TENTER_CONFIG_DIR` must be an absolute path to an existing directory.
The start root is the first directory up from the working directory that holds a `.git` entry, a directory or a file,
or the working directory when none up to `/` does.
tenter runs no git to find it.
One directory applies, and a `_tenter/` elsewhere is ignored.

The directory holds [`grants.yaml`](grants-file.md#format), and may hold other regular files, such as notes.
A subdirectory, a symbolic link or another entry that is no regular file refuses the start.
tenter reads each file once, at the start.
A missing directory or grants file refuses the start with a line that names the path it looked at,
`TENTER_CONFIG_DIR` and `tenter init`.

Inside a start the config directory is readable and read-only.
With `namespaces`, tenter mounts it read-only as a [`read_only`](grants-file.md#read-only-paths) entry
named `tenter-config` with `missing: refuse`, whatever the grants say;
a grants file that names an entry `tenter-config` refuses the start, with `namespaces` or without.
So does a directory whose path holds `${` or has a `*` in its last element,
and one reached through a link that lies in a directory a `write` or `socket` grant covers,
since the program could point the link at another approved directory.
With `namespaces`, a start also refuses a directory whose path no longer resolves to the path its files were read at,
as when a link on the way is repointed while the start is prepared.
A directory or a parent made again in place is no such change,
and neither is a repointed link when a `read_only` entry of the grants file mounts the directory the files were read in.
Every start's rules let the program read the directory and the [approval store](#the-approval-store).
A `write` grant over the directory, such as a template's on its work directory, therefore writes nothing in it,
and a `tenter run` nested in the program reads both.
Without `namespaces` nothing is mounted, and the directory stays as writable as the grants leave it;
a change the program makes there changes the directory's files, so the next start refuses until you approve it,
as long as `landlock` keeps the store out of the program's reach.
A program that can write the directory's parent can instead put a link to another approved directory in its place,
and the next start follows it unless that directory's grants write the link's directory.
A directory approved as [standing](#standing-approvals) refuses every such grant that no mount keeps off it.

git inside tenter cannot write `_tenter/` either.
A `git checkout` that changes `_tenter/` prints `unable to unlink old`, exits 0, switches the branch
and leaves the directory's old content in the work tree, which `git status` shows modified;
a later `git commit -a` inside tenter commits that old content onto the new branch.
Change the directory in this order: edit it outside tenter, commit it, run `tenter approve`, then start tenter again.

## Writing a config directory

```sh
tenter init [--template <name or file>]
```

`tenter init` writes a grants file from a template into the [config directory](#the-config-directory)
a start would find, the one `TENTER_CONFIG_DIR` names included, and creates that directory when it is missing.
`--template` takes the name of a template tenter carries, `minimal` by default,
or a path holding a `/` to a file of your own.
It writes the template's bytes unchanged and fills no path:
the templates name the work directory through the placeholder `workdir`, which a start fills with its start root,
so a committed `_tenter/` holds on every clone.
It refuses with 125, writing nothing, when the directory already holds `grants.yaml`,
and when the template is unknown, cannot be read or does not load as a grants file.
It prints the file it wrote and the order that follows:
edit the file, commit it, run [`tenter approve`](#approving-a-config-directory), then `tenter run`.
It writes no approval, so no start runs on a new file before `tenter approve`.

## Templates

The templates live in [`templates/`](../templates/), each a commented grants file that the binary embeds.
Each declares `workdir` as `kind: dir` with `default: start-root`,
grants the system directories for executing and reading, `${workdir}` for writing and `/dev/null`,
and keeps `PATH`, `HOME`, `TERM` and `LANG`.
Each lists the work directory's own git paths under `read_only` with `missing: forbid`:
`${workdir}/.git` with `type: file`, and `.git/hooks`, `.git/config`, `.git/commondir`, `.git/config.worktree`,
`.git/worktrees` and `.git/modules` beneath it, and `${workdir}/HEAD`;
[the templates' git entries](limits.md#the-templates-git-entries) says what they keep and what they leave open.
Each also names `${workdir}` under [`git_check`](git-check.md#the-git_check-section),
so a start on any of them needs the `landlock` layer and a cgroup of its own, and cannot be nested.

| Template | For | Adds |
| --- | --- | --- |
| `minimal` | any program, with no network | nothing more: `network.access: none` |
| `claude-code` | Claude Code's native install, on a subscription login | executing `~/.local/share/claude` and `~/.local/bin`, writing `~/.claude`, reading `/proc` and `/dev/urandom`, and `/dev/tty` with `ioctl`; `~/.claude/.credentials.json` read-only, `~/.claude/settings.json` read-only with `missing: forbid`, and `${workdir}/.claude` read-only with `missing: skip`; `env.set` of `CLAUDE_CONFIG_DIR`, `ANTHROPIC_BASE_URL` on the route, `DISABLE_AUTOUPDATER` and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`; the trusted route `anthropic` to `api.anthropic.com` |
| `codex` | Codex's standalone install, on a ChatGPT login | executing `~/.codex/packages` and `~/.local/bin`, writing `~/.codex`, and the `/proc`, `/dev/urandom` and `/dev/tty` grants of `claude-code`; `~/.codex/auth.json` and `~/.codex/packages` read-only, and `~/.codex/config.toml` read-only with `missing: forbid`; the trusted route `chatgpt` to `chatgpt.com` |

`claude-code` and `codex` reach the network through the [proxy](network.md#the-proxy) on port 3128,
and keep its events and daily state under `~/.local/state/tenter/`, which none of their grants covers.
Their untrusted mode is `log` with every budget set: watch the events, set the figures, then switch to `enforce`.
Neither uses an API key.
Each route has no `credential` and forwards the program's own `Authorization`,
pinned by `authorization_tokens` to the access token of the program's login file, which stays read-only.
A session therefore lasts until that token expires:
the program then refreshes it in memory, and the route refuses the new token, which the file does not hold,
or it sends the expired one, which the upstream refuses.
Refresh the login by running the program once outside tenter, then restart the confined program.
That run outside tenter runs what a confined session could write under `~/.claude` or `~/.codex`,
such as hooks and scripts there, as [the caller's duties](limits.md#the-callers-duties) say.
Without the `namespaces` layer no read-only path is mounted, so both refuse to start:
their `write` grant covers the login file the route pins.

Start Codex with its model requests on the route and its own sandbox off,
since that sandbox cannot start inside tenter:

```sh
tenter run -- codex --sandbox danger-full-access -c openai_base_url=http://127.0.0.1:3128/chatgpt/backend-api/codex
```

Codex opens its model requests on a websocket first, which the route refuses with 403.
It retries the handshake `stream_max_retries` times, 5 by default,
and then sends the session's model requests over HTTP, so a session's first model request waits through those retries.
Codex's other ChatGPT calls, which `chatgpt_base_url` steers, stay untrusted tunnels to `chatgpt.com`
under the untrusted budgets.
Each template's comments state the rest.

## Approving a config directory

```sh
tenter approve [--standing | --revoke-standing]
```

A start runs only an approved config directory, and `tenter approve` is how a person approves one.
It takes no argument and at most one of the flags of [standing approvals](#standing-approvals),
and `lym tenter approve`, or any other host's mount, is the same command.
It writes nothing when it refuses:

- It refuses to run inside a tenter confinement, and when it cannot tell whether it does.
- It needs the controlling terminal, `/dev/tty`, and refuses without one.
- It finds the [config directory](#the-config-directory) as `tenter run` does, reads its files directly,
  never through git, and loads the grants file.

It writes to the terminal:

- the unified diff of every file against the approved copy, or against nothing on a first approval;
  an approval that cannot be read is named and counts as none;
- the commits from the approved commit to `HEAD` that touch the directory, when both exist;
- what the machine enforces now, one line per [layer](running.md#layers-and-requirements),
  with the step that clears the [approval store](#the-approval-store) for a missing `landlock` or `terminal`;
- under `--standing`, that the approval is standing and what it lets through,
  and otherwise, where the stored approval is standing, that this approval replaces it with an ordinary one.

It then discards the input typed so far, asks `Type yes to approve: ` and writes the approval on `yes` alone.

A file that holds a NUL byte or is not valid UTF-8 shows as the hashes of its two sides.
In the files' lines and names, the directory's path and the commit lines,
control characters, Unicode format characters and invalid bytes show as `\xNN`, and a backslash as `\\`;
the tabs and line breaks of the files' lines and commit lines pass through.

The commit list comes from `git --no-pager --no-lazy-fetch log --oneline --no-show-signature --no-color`,
with `log.showSignature` and `core.fsmonitor` off.
These close three ways a repository's config makes that `git log` run a command:
signature display, fsmonitor and lazy fetch.
git still reads the repository's config, which a program with a `write` grant on `.git` can change.
Neither that `git log` nor the `git rev-parse` that reads `HEAD` gets `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`,
`GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY` or `GIT_NAMESPACE`, so no variable points either at another repository.
When git fails, as under a git without `--no-lazy-fetch`, the list of an approval that recorded a commit is left out
and a line says why:
the approval covers the directory's files, not its history.

The approval holds only while the `landlock` and `terminal` layers hold;
see [the approval store](#the-approval-store).

## Standing approvals

`tenter approve --standing` approves the config directory as `tenter approve` does, with every refusal of it,
and records the approval as standing.
Before the question the terminal says that the approval is standing and what it lets through.

A start of a directory whose approval is standing passes files that differ from the approved copy,
where an ordinary approval refuses them with 125.
Everything else still holds: the grants file loads and passes every refusal,
and a layer the approval shows enforced that is missing now refuses the start.
A start records the change it finds once the grants file has loaded and the start has passed the refusals of preparing it.
A start refused before then leaves the log and the approved copy as they were;
a later refusal, such as of a program that is not found, leaves the change recorded.
Recording appends one JSON line to `standing-changes.jsonl` beside the approval store,
`.local/state/tenter/standing-changes.jsonl` under the home directory.
The line holds `time`, `dir`, `old_hash` and `new_hash`,
and the names of the files the change adds, removes and modifies in `added`, `removed` and `modified`.
The start prints one `tenter:` line naming the directory and the log,
and moves the approved copy to the new files, so the next start compares against them and logs only a newer change;
the approval keeps its report, commit and time.
A log that cannot be written, or an approval store that cannot be locked, refuses the start with 125,
as in a start nested in another tenter start whose grants leave them out of reach.
So does an approval revoked or replaced since the start checked it, and the start then records nothing.
A start refused because its approval cannot be moved has logged the change, and the next start logs it again.

`tenter approve --revoke-standing` turns the standing approval into an ordinary one over the files approved last.
It shows nothing and asks nothing, but keeps the refusals of running confined and of no `/dev/tty`;
it refuses a directory with no approval or no standing one.
A plain `tenter approve` writes an ordinary approval, which ends a standing one too.
The two flags exclude each other.

A config directory approved as standing joins the protected paths, as the approval store does:
a `write` or `socket` grant that covers the directory or lies inside it refuses the start with 125,
unless a [`read_only`](grants-file.md#read-only-paths) entry at the directory or above it keeps it read-only.
A start without `namespaces` mounts no read-only path, and neither does a nested start,
so there every such grant refuses.
Without the rule, a program with a `write` grant on the directory could rewrite its own grants file
and have the next start accept it unasked.
The rule holds for every directory the store holds as standing, not for the start's own alone:
each start reads the record of every entry in the store, and refuses with 125 when one cannot be read.

A start checks the rule only when it begins:
before you approve a directory as standing, end every running start with a `write` or `socket` grant over it.

## The approval store

The approval store is a directory per machine, `.local/state/tenter/approved/` under the home directory
the password database gives the user, not the one `$HOME` names.
A start joins it to the protected paths:
a `write` or `socket` grant that covers the store or lies at or inside it refuses the start with 125,
whether or not the store exists yet.
The program could otherwise rewrite an approval.

The rest of the approval record joins it, all beside the store in `.local/state/tenter/`:

- a `write` or `socket` grant that covers the [change log](#standing-approvals) `standing-changes.jsonl`,
  or lies inside a directory named `approved.new-...` that a writer builds an entry in, refuses the start;
- any grant that covers the writers' lock file `approved.lock` refuses the start, one that only reads included,
  since a process that opens the file can hold its lock and block every approval,
  so a grant of `read` on the home directory is refused;
- a `write` or `socket` grant on a directory that holds a link on the store's or the change log's path refuses the start,
  since the program could point the path at a store of its own.

Every start's rules let the program read the store, so a confined program reads every entry:
the approved copies, reports and directory paths of every config directory approved on the machine.
A config directory's files are therefore readable to every program tenter confines on that machine.

[`tenter approve`](#approving-a-config-directory) writes the store.
Every start checks the store before it parses the grants file.
It refuses with 125 a config directory with no approval,
or whose files differ from an approval that is not [standing](#standing-approvals),
and a [layer](running.md#layers-and-requirements) the approval shows enforced that is missing now.

A start without `landlock` lets the program rewrite the store,
and one without `terminal` lets it type an approval into your shell.
Once every process of such a start has ended, remove the store and approve each config directory again:
a process left running could write it again.

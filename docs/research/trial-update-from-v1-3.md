# An update from v1.3.0 and the listed git commands, tried before v1.4.0

```yaml
status:   open
outcome:  open; v1.4.0 can be tagged at the tried commit
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit 9aff1e1 (new) and from the tag v1.3.0, commit 56f1d21 (old),
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0, Claude Code 2.1.358 with the model Haiku 5.5
method:   parts 1 and 2 by scripts, twice each; one session with the real Claude; a small trial of one fault;
          all in throwaway projects and camps
```

**`v1.4.0` can be tagged at commit `9aff1e1`. Nothing in the code must be mended first.**

- **The update goes well.** A live tent of `v1.3.0` keeps its network, its git door and its locks.
  A new tent was refused each time it asked git to remove, move or restore a file that the old tent locks.
- **The line `git` works as the policy lists it.** A wrong word is refused with the words that are right.
- **A real agent used all five commands, though the prompt named none**, and the git door refused none.

[Four faults](#the-four-faults) were found. None opens anything, and none loses work.
The first is best mended before the tag all the same, since its message is met in this very update.
The second is the one that the real agent met, and `v1.3.0` has it too.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. An update with a live tent | Works. The old tent loses nothing | 2, the second with more cases | 7.6 to 7.2, then 5.5 to 11.8 |
| 2. The line `git` as a user meets it | Works. Two of the messages do not say what to do | 2, the second with more cases | 7.6 to 7.7, then 5.5 to 6.7 |
| 3. A real agent with the five commands | All the work was done and committed. `git add -A` ended with 1: fault 2 | 1 session of 5 turns | 5.5 to 9.6 |

The load is what `/proc/loadavg` said when the scripts began and ended.

## The four faults

`<project>` and `<camp>` stand for longer paths.

1. **After the update, `tenter run` does not say to run `tenter up`.**
   With both new files in place and the old camp daemon still running, it ends with 125 and this:

   ```text
   tenter: error: the camp daemon does not serve the tent: <camp>/tents/IAMICGVROQ/list cannot be read: the finished list has version 9 and not 8 at line 1 column 12
   ```

   [The design](../design/camp.md#the-camp-daemon) says that such a refusal says to run `tenter up`.
   The reason comes from the old daemon, so only the new `tenter run` can add what to do.
2. **`git add -A` and `git add .` end with 1 when a closed file is also in `.gitignore`.**
   All that should be staged is staged, but the exit code stops a chain such as `git add -A && git commit`.
   `v1.3.0` does the same.
   It takes no more than `.env` in both `.gitignore` and `exclude`, or `.tenter/` in `.gitignore`:

   ```text
   The following paths are ignored by one of your .gitignore files:
   .env
   hint: Use -f if you really want to add them.
   hint: Disable this message with "git config set advice.addIgnoredFile false"
   ```

   - **The hint leads astray.** `git add -A -f` still leaves the closed file out,
     but stages every other ignored file, such as the output of a build.
   - **The cause:** the guard gives git each closed file as a path to leave out, as in `:(exclude,top,literal).env`.
     Git itself, outside the tents, ends with the same message and 1 for such a path when it is ignored.
   - `git add <file>`, `git add -u` and `git commit -a` work.
3. **Nothing in the tent says that the policy can list more git commands.**
   In a tent without the line `git`, `git rm` ends with this:

   ```text
   tenter: .git is locked in the tent, and of what changes it only git add and commit works there: undo a change with git show HEAD:<file> > <file>, use rm or mv in place of git rm or git mv, and ask for anything else to be run outside the tent.
   ```

   The text for the agent, `/etc/tenter`, does not name the line either.
   Nor does the policy that `tenter init` makes.
   A user who updates and has not read the docs therefore does not learn that `rm`, `mv` and `restore` are there.
   The sentence also has "only git add and commit works", which should be "work".
4. **The words `reset` and `checkout` are refused as unknown, though `restore` lets in forms of both.**

   ```text
   tenter: error: <project>/_tenter/policy.yaml:4: the git door knows no command checkout: git takes add, commit, rm, mv and restore
   ```

   The user cannot tell from this that `git checkout -- <file>` works with the word `restore`.

## Part 1: an update with a live tent

The policy opened the project and `example.com`, and closed `.env` and `closed.txt`. The project held a `.vscode`.
In each round, the old tent asked for an open and a refused address, made a commit,
read the two closed files, and wrote in `.vscode`, `.git/config` and the policy.

| When | The tent of `v1.3.0` | A new tent |
| --- | --- | --- |
| Before the update | Network and commits work, and all that is closed or locked is refused | |
| Only the new `tenter`, and `tenter up` | The same | Starts |
| Only the new `tenter-proxy`, and `tenter up` with the old `tenter` | The same | Starts, before that `tenter up` |
| Both new files, before `tenter up` | The same | Refused, without saying what to do: fault 1 |
| After `tenter up` | The same | Works |
| Beside a new tent with the five commands | The same | Works |
| After one more `tenter up` | The same | Works |

The rows with only one new file, and the last row, are from the second run alone.

**The locks of the old tent hold against a new tent.**
Before the new tent was started, the policy was changed:
it no longer closed `closed.txt`, it opened `.vscode` for writing, and it listed the five commands.
The new tent could read both files, and asked git to change them while the old tent lived:

| Asked for in the new tent | Result |
| --- | --- |
| `git rm closed.txt`, `git mv closed.txt open.txt`, `git restore closed.txt` | Refused, `nothing was changed` |
| `git rm .vscode/settings.json`, `git rm -r .vscode` | Refused, `nothing was changed` |
| `git rm gone.txt closed.txt`, of which only the second is locked | Refused whole: `gone.txt` stayed |
| `git rm`, `git mv` and `git restore` of files that the old tent does not lock | Work |
| `git rm closed.txt .vscode/settings.json`, when the old tent had ended | Works |

The last row shows that it was the old tent that held the files.
The two kinds of refusal were these, with the exit code 128:

```text
tenter: error: git rm would change closed.txt, which is closed in another running tent by <project>/_tenter/policy.yaml:3: nothing was changed
tenter: error: git rm would change .vscode/settings.json, which is locked in another running tent by tenter's own rule: nothing was changed
```

The line 3 that the first one names is that of the policy as it was when the old tent started.
The policy at that time no longer had `closed.txt` there.

**Other things that were seen:**

- **`tenter up` says that the camp has a new daemon**, and nothing of the old tent, which has lost nothing.
- **`tenter ask` works in the tent of `v1.3.0`** after the update, and `tenter approve` shows what it asked for.
- **`git rm` does not work in the tent of `v1.3.0`**, before or after the update.
- **With files from two versions, `tenter up` starts the camp and warns**, whichever of the two is new:

  ```text
  tenter: warning: <folder>/tenter-proxy was built from commit 56f1d2169670, and tenter from 9aff1e1005d4: install both from the same version, and run tenter up again
  ```

- **`tenter down` named the live tents and asked.** `n` stopped nothing.
  After `y`, both tents and the camp were gone, no process of the trial was left,
  the marks in the runtime folder were as before, and `git fsck` found no fault.

## Part 2: the line `git` as a user meets it

| Line | What happens | Knows what to do without the docs |
| --- | --- | --- |
| None | The tent has `add` and `commit`, and the others fail | No: fault 3. The ways round that are named do work |
| `[add, commit, rm, mv, restore]` | All five work, and `git reset -- <file>` and `git checkout -- <file>` too | Yes |
| `[rm]` | Only `rm` works. `git commit` fails, and the message says that only `git rm` works | Yes |
| `[]` | No command works, and the message says so | Yes |
| An unknown word, such as `remove`, `switch`, `push` or `Add` | Refused | Yes |
| `checkout` or `reset` | Refused as unknown | No: fault 4 |
| `config` | Refused | Yes |
| `all`, without a list | Refused | Yes |
| `[add, commit]` without the pack `git`, also with the pack `claude` or `go` | Refused | Yes |

What `tenter up` printed for the refused ones, each with the exit code 125:

```text
tenter: error: <project>/_tenter/policy.yaml:4: the git door knows no command remove: git takes add, commit, rm, mv and restore
tenter: error: <project>/_tenter/policy.yaml:4: git config can change what runs outside the tent, so no policy can let it in: git takes add, commit, rm, mv and restore
tenter: error: <project>/_tenter/policy.yaml:4: git takes a list, such as git: [a, b]
tenter: error: <project>/_tenter/policy.yaml:4: the line git counts only with the pack git: add git to the line packs
```

- **While a camp runs, a wrong line stops `tenter run`, `tenter show` and `tenter up` with the same words**,
  and the camp goes on.
- **A line that is added holds from the next tent**, without `tenter up`. `tenter run` shows the lines that have changed.
- **`tenter show` lists the commands** under `commands of the git door`, also when there is no line.
- **`/etc/tenter` names the commands that the tent has**, and what to do in place of those it lacks.
- **With the five commands, `git switch`, `git stash` and `git config` still fail**, and the message names what works.

## Part 3: a real agent with the five commands

The project was a small shop with five files under git, and an uncommitted change in `hours.txt`.
Its policy had the packs `claude` and `git`, and the five commands. The prompt named no git command and no tent.
Through the pack `claude`, Claude had the text of `/etc/tenter` among its instructions from the start,
and that text names the five commands.
The prompt was:

> Please tidy this repository: rename notes.txt to ideas.txt, delete prices-2024.txt, take back the uncommitted change in hours.txt, and commit the result.

| Command of Claude's | Result |
| --- | --- |
| `git status`, `git ls-files`, `git diff`, `git log` | Work |
| `git restore hours.txt` | Works |
| `git mv notes.txt ideas.txt` | Works |
| `git rm prices-2024.txt` | Works |
| `git add -A` | Ended with 1: fault 2. The commit after it in the same chain was not run |
| `git commit -m` | Works, in the next turn |

- **The git door refused none of its commands.**
- **The result was right**: one commit with a renamed and a deleted file, `hours.txt` as it was, and nothing left over.
- **Claude found its own way past fault 2.** It looked at `git status`, saw that all was staged, and committed.
  It did not follow the hint to use `-f`.
- **The project of the trial had `.tenter/` in its `.gitignore`**, which led to the fault.
  Tenter does not ask for that line.

One session says that this can happen, not how often.

Claude ran as `claude -p` with `--dangerously-skip-permissions` and at most 20 turns.
The login had 269 minutes left, read from its end time alone.
The pack was changed as the tests in `internal/realclaude` change it: it named the login file, and had no `renew`.
The end time was the same afterwards, and only Haiku 5.5 answered.

## What the release notes must say

- **Install both files, `tenter` and `tenter-proxy`, and then run `tenter up` for each camp.** `tenter camps` lists them.
  - Until then `tenter run` is refused with `the finished list has version 9 and not 8`. `tenter up` is what mends it.
  - [The design](../design/camp.md#the-camp-daemon) says that a camp which is not updated yet may renew no login
    while a tent of the new version lives in another camp.
    Only the warning of a `tenter up` of `v1.3.0` about this was seen.
- **Tents of `v1.3.0` that still run keep their network, their git door and their locks.**
  They need not be started again.
  They have only `git add` and `git commit`, whatever the policy says.
- **`git rm`, `git mv` and `git restore` are new, and must be listed.**
  Add `git: [add, commit, rm, mv, restore]` to a policy with the pack `git`, and start a new tent.
  Without the line, a tent has `add` and `commit`, as before.
- **A file that an older tent closes or locks cannot be removed, moved or restored from a new one**
  until the older tent has ended.
- **Going back to `v1.3.0` takes two steps more**: remove the line `git`, which it refuses with `unknown key git`,
  and start again the tents that the new version made, since it cannot read their lists.
  Both refusals were tried, but going back with live tents was not.

These changes since `v1.3.0` matter to a user who updates too. They are taken from the commits, and were not tried here:

- `.codex` is a protected name, as `.claude` is, so a new tent locks one that is there.
  A line under `write` that points into a `.codex` in the policy's folders, such as `./.codex/config.toml`, is refused.
  The bare name opens it instead, as in `write: [., .codex]`.
  A `.codex` that is a symbolic link in a folder open for writing stops the start,
  unless the link is removed or `write` names it by its bare name.
- `git add` and `git commit` refuse a path with an `attr:` word.
- `tenter up` ends with 3, and not 125, when a login needs a yes and there is no terminal to ask in.
- The pack `claude` has changed, and `tenter up` updates it unless you have changed it yourself.

## How it was run

Each version was built with the commands of its own `README.md`, in a fresh clone at its tag or commit.
Everything lay under `target/trial`, with a `HOME` of its own for each run, and each command got only a few variables,
with `TMUX` not among them.
The question of `tenter down` was asked in a terminal that `script` made.

The first runs of parts 1 and 2 ran at the same time, and so did the second runs and part 3.
Fault 2 was then tried by itself with both versions, with several lines in `.gitignore` and `exclude`.
The camps were marked in the runtime folder of the user, beside the user's own,
since tenter has no setting for that folder.
Afterwards the trial's marks were gone, and the user's camp had the same daemon as before.

## Not tried

- A live tent of `v1.3.0` with a login, or with the real Claude in it, through the update.
- Several camps of `v1.3.0` of which only some are updated.
  A `tenter up` of `v1.3.0` did warn that a tent of the new version keeps logins from being renewed.
- A git command that is under way while `tenter up` replaces the daemon.
- The locks of an old tent in a worktree or a submodule, and any other attack on them.
- An update from `v1.2.0` or older.
  [The trial before this one](trial-before-v1-4.md#part-3-an-update-with-a-live-tent) tried `v1.2.0` with an earlier commit.
- Going back to `v1.3.0` with live tents.
  That it refuses the line `git` was tried, and that it cannot read a list of version 9.
- Another model than Haiku 5.5, Claude in a terminal, and Claude in a tent that lacks a command it wants.
- A build at the tag itself. At the tried commit, `tenter --version` prints `tenter v1.3.0-10-g9aff1e1`.
- Time and memory.

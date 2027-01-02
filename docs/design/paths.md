# Paths

Part of [the design](README.md).

A file or folder that no line opens does not exist in the tent. Four lists say what is opened:

- `write`: the agent can read it and change it.
- `read`: the agent can read it, but not change it.
- `sockets`: a folder that the agent can read, and where it can use [the sockets](packs.md#a-program-outside-the-tent)
  of programs outside. The other lists open no socket.
- `exclude`: closed, though it lies in an opened folder.
  The agent sees the name, and gets "Permission denied" when it opens it.

A pack can also have [`cache`](packs.md#caches), for folders with what a tool fetched or built,
and [`lock-files`](packs.md#lock-files), for the lock files beside them.
What is said of `write` here holds for both too, but for the search for [protected names](#names-tenter-protects)
and for [what is made when it is missing](#folders-that-are-missing).

## How a line is written

| Form | Example | What it covers |
| --- | --- | --- |
| Relative | `.`, `./docs` | A place under the policy's `path` |
| Worktree | `"${worktree}"`, `"${worktree}/docs"` | [The worktree the tent is started in](#the-tents-own-worktree), or a place in it. Only in a policy, under `write`, `read` and `exclude` |
| Full | `~/Code/shared-lib`, `/usr/lib/dotnet` | That place |
| Bare name | `.env` | Every file and folder of that name in the folders the policy itself opens, and such a folder itself. Only under `exclude` |

In every form a `*` stands for a part of one name, as in `"*.pem"`.
Unlike in a shell, it also covers names that start with a dot.
A `*` alone does not open a [protected name](#names-tenter-protects) for writing:
the policy must list the bare name too.
A line that starts with `*` needs the quotes, since `*` has a meaning of its own first in a YAML word.
A bare name closes nothing inside a `.git`, since git would break,
and what was committed can be read from the history anyway.
It does reach into a git folder of any other name, such as `webshop.git`, since an agent can make a folder look like one.
A bare name does not reach the folders only a pack opens, since `*.pem` would close the certificates of the system.
To close something there, write its full path.
To open the folder `docs`, write `./docs`. A bare `docs` under `write`, `read` or `sockets` is refused.
The one exception is a [protected name](#names-tenter-protects), which the policy opens by its bare name.

`path` is where relative lines start, and is itself a full path or relative to the `_tenter` folder.
It opens nothing by itself.
The policy then works on every machine, wherever the project lies.

**A line covers what exists when the tent starts.**
A new file in an opened folder is open like the rest of that folder.
A new `.env` is therefore not closed, and [limits.md](limits.md) says what that means.

### Paths from variables

```yaml
path:  ${env:WEBSHOP_PATH:-..}                  # the variable, or else ".."
read:  ["${env:SHARED_DATA:-~/shared}/prices"]
write: ["${env:WEBSHOP_OUT}"]                   # no default: must be set
```

- What stands after `:-` is used when the variable is missing or empty.
  Without it, a missing variable stops the start: `${env:SHARED_DATA}/prices` would otherwise become `/prices`.
- The variable holds a full path.
- Tenter reads it from where `tenter run` is started, and never from a `.env` file, which an agent might change.
  For `path`, it reads the variable where `tenter up` is started.
- It works only in paths, so the file in git always shows which programs and addresses are open.
- It does not bring the variable into the tent. [`env`](packs.md#environment-variables) does that.

`${folder-as-name}` is the folder `tenter run` is started in, written as one name:
the full path, with a `-` for every character that is not a letter from a to z, small or capital, or a digit.
`~/Code/webshop` becomes `-home-me-Code-webshop`.
Some programs, such as Claude, name their folders that way. It works in paths and in the values under `env`.

### The tent's own worktree

```yaml
write: ["${worktree}"]   # only the worktree the tent is started in
read:  [.]               # the rest of the project can be read
```

`${worktree}` is the top folder of the git worktree that `tenter run` is started in,
also when it is started in a folder deeper in it.
It stands first in the line, alone or with more behind it, as in `"${worktree}/docs"`.
The line needs the quotes, since `{` has a meaning of its own in YAML.

- A repository's main checkout and a submodule count as worktrees too, when [tenter knows them](git.md#worktrees).
  `${repository}` in [the files of a pack](packs.md#files-a-pack-puts-in-the-tent) is another folder:
  in a worktree it names the main checkout.
- **Outside git it is the folder `tenter run` is started in.**
  A tent started at the top of a folder that holds the worktrees can therefore change all of them.
- It opens nothing outside the policy's `path`.
  When the top of the worktree lies above that folder, `${worktree}` stands for the folder that `path` names.
- A worktree that lies inside another one is a part of it for a tent that is started in the outer one.
- No tent is made in a worktree that lies under a [protected name](#names-tenter-protects) in the project,
  such as `.claude/worktrees/fix`, unless the policy lists that name bare under `write`.
- [`--write`](camp.md#fewer-folders-for-one-run) narrows it further.
- `tenter show` shows the folder that it stands for, seen from the folder you run it in.

## Which line wins

The most precise line wins, whichever list it stands in:

```yaml
write:   [./webshop]          # can be changed
read:    [.]                  # the rest can only be read
exclude: [./webshop/private]  # closed
```

A bare name, or a line with `*`, is as precise as the file it matches,
so `.env` under `exclude` wins over the folder around it.
Between two equally precise lines, the strictest wins.
So `exclude: [lib]` also closes the folder that `write: [~/lib]` opens.
There is one exception: when `${worktree}` under `write` stands for the very folder that `path` names,
as in a project that is one repository, it wins over `read: [.]`.
Any other folder named under `read` stays so for a tent that is started in it:
with `read: [., ./library]` no tent changes `library`.
When bare names close all that a line opens, `tenter run` names that line.
`sockets` wins over an equally precise `write` or `read`, and `exclude` over all three.
An equally precise `write` wins over `cache`, so the folder is searched.
A `read` line inside a folder under `sockets` changes nothing: the sockets there stay open.
A `write` line there covers the sockets that lie in it at the start.
A `sockets` line that names a [folder tenter locks](#names-tenter-protects) is skipped,
unless a `sockets` folder around that one opens it.
A folder that a line opens inside a closed one is therefore open, also when the line has a `*`:
`read: ["./*/doc"]` opens `private/doc`, though `exclude: [./private]` closes the folder around it.
The closed folder around it still cannot be listed, but another name in it then gives "No such file".
A folder under `scripts` or `commands` is opened for reading, but such a line never takes away what `write` opens.
Lines from the policy and from its packs are weighed together.

### What a closed folder costs

What no line opens is not in the tent, and needs no line under `exclude`.
Such a line costs time at each `tenter up`, `tenter run`, `tenter show` and `tenter approve`,
since tenter looks for [a second name](camp.md#the-check-before-the-start) by which a file in the closed folder is open:

- It always reads the closed folder itself.
- It stops looking in closed folders once it has gone through all that is open,
  when no file there has a name that it has not found.
- When an open file has a name that it does not find, such as one in the store of a package manager,
  it goes through every closed folder in full.
- It also goes through them in full on a machine where a mount shows a file or folder at a second path,
  such as a folder mounted a second time with `mount --bind`.

## Folders that are missing

- A missing folder under `write` or `cache` is made. A bare name there, such as `.vscode`, is skipped.
- A missing file under [`lock-files`](packs.md#lock-files) is made as an empty file, and never as a folder.
  A file that is there is left as it is.
- A missing path under `read`, `sockets` or `exclude` is skipped,
  unless a `write` or `cache` line makes a folder there or below it, or a `lock-files` line makes a file there.
  The line then holds for it.
  A line under `exclude` that covers a [held folder](#protected-folders-that-are-missing) closes it and is not skipped.
- A line under `exclude` that ends in `/` names a folder. When it is missing in a folder the agent can write in,
  it is made, empty, so that there is something to close.
  With a `*`, as in `./*/private/`, it is made in every folder that the part before it matches
  and that the agent can write in.
  The others, such as `_tenter`, are passed over without a warning when the line covers something else.
  A bare name, such as `private/`, makes nothing.
- A bare name under `exclude` that matches nothing is skipped [without a warning](camp.md#the-check-before-the-start).
  One that covers a [held folder](#protected-folders-that-are-missing) closes it and is not skipped.
- A line under `exclude` whose path lies in a folder of another user's that is closed to you is skipped:
  no program in the tent can open it either.

## Links

A symbolic link is a file that points to another place.

- Tenter follows a link in a path, and opens what it points to.
  The link is made in the tent too, so the path works there as you wrote it.
- When the link lies in a folder the policy or a pack opens for writing, tenter makes no tent,
  and names the line and the link.
  An agent could have made it, to open something else.
  This holds also when `--write` leaves that folder out, since an agent in another tent may have made the link.
  With `${worktree}` under `write`, a tent can be started in any folder of the project,
  so a link in a folder of the project that is not closed or locked counts as one that an agent could have made.
- A link under `exclude` never stops the start, whether a line names it or a bare name matches it.
  What it leads to is closed when it is open in the tent, and tenter names the link and what it closed.
  List that place itself too: an agent that can remove the link opens the place in the next tent.
- Three kinds of target are left as they are, and tenter says so:
  one of [the places no line can name](#places-no-line-can-name),
  one outside the folders the policy itself opens, when a bare name matched the link,
  and one that cannot be looked up, such as a file in a folder of yours that you have no right to search.
- A link put into the path while tenter makes the tent is not followed.
  Before the program starts, tenter checks that every folder and lock landed where it should, and stops when one did not.

### Links that lead out

A link in a folder that the agent can write in can lead to a place that the policy does not open.
The agent gains nothing by it in the tent.
But a program outside that later writes by the link's name changes what it leads to, with your rights.

- **A link leads out unless its target, with every link on the way followed, lies in a place that the tent opens**,
  for reading or for writing. The target need not be there.
- A target that the policy closes, or that is [locked](#names-tenter-protects), counts as outside.
- So does one in `/tmp`, `/dev` or `/proc`, unless a line opens a place there,
  since outside the tent it is another folder or file than in it.
- A target that goes through a path below `/proc` or `/dev` and then up with `..` counts as outside,
  since where it goes on depends on who asks.
- `tenter run` names the links that lead out when a tent starts, and when it ends those that are new or changed since then.
  It names at most ten, and says how many more there are.
- It looks in the folders that the tent can write in, but not in [the caches of the packs](packs.md#caches)
  or in a git folder. It passes over a link that a line of the policy names.
- **It changes and removes no link**, since you may have made it on purpose, as to share a folder between checkouts.
- [The git door](git.md#links-that-lead-out) stores and makes no such link.

## Places no line can name

Tenter makes some places for every tent. A line in any list that leads to one of them is refused, also through a link or a `*`:

- `/`, `/etc`, `/run`, `/run/user`, `/run/user/<number>` and `/tmp`. Folders below them can be opened.
- `/proc`, `/dev`, `/run/tenter` and `/run/user/<number>/tenter`, with all that is in them.
- `/etc/passwd`, `/etc/group`, `/etc/hosts`, `/etc/gitconfig` and `/etc/tenter`.

The exception is a line under `exclude` that reaches such a place only through [a link](#links).

## Names tenter protects

Some files run by themselves when you use the project outside the tent.
Git runs what lies in `.git/hooks`, and an editor may run a task from `.vscode`.
Tenter therefore locks these names in every folder the policy opens,
so that the agent can read them but not change them:

`.git`, `.claude`, `.codex`, `.vscode`, `.idea`, `.envrc`, `.mcp.json`, `.husky`, `.githooks`

- The list lies in tenter itself, so an edit of a pack cannot lose a name.
- The policy opens a name by listing it bare, as in `write: [., .vscode]`. A pack cannot open one.
- **Nothing opens `.git` for writing.** Commits go through [the git door](git.md#the-git-door).
- Every other line under `write` that names or points into a protected name in these folders,
  such as `./.vscode/tasks.json`, is refused.
- **A repository that a worktree in the project belongs to is locked too**, whatever its folder is called,
  such as `webshop.git` beside the worktrees. [git.md](git.md#worktrees) says how tenter knows it.
  So is a git folder in the opened folders that any other `.git` file, or a `.git` that is a link, leads to,
  and a `.git` file in them that such a link leads to.
  A line under `write` that points into such a repository, or into a git folder that any `.git` file or link leads to,
  is refused, but one that names a worktree lying in it is not.
- The same name outside these folders, such as `~/.claude` in your home folder, is not protected.
  A line can open it, or something in it.
  `.git` is the exception: a line under `write` that names one, or points into one, is refused wherever it lies.
- The agent cannot rename or move a folder that holds a locked file.
- In the folders only a pack opens, only `.git` is locked.
  Some packages hold a `.vscode`, and could not be replaced otherwise.
- In [a cache](packs.md#caches), such as the package folders, nothing is locked but what the policy opens there,
  and what a pack opens there under `write` or `read`.
- A name that is missing when the tent starts is locked only where
  [an empty folder holds its place](#protected-folders-that-are-missing).
  When the agent makes one elsewhere, tenter names it [when the tent ends](camp.md#a-tent), and the next tent locks it.

### Protected folders that are missing

A lock needs something to lie on. Where one of the protected folders is missing,
`tenter run` therefore makes an empty one before the tent, and locks it as it locks one that was there:

`.claude`, `.codex`, `.vscode`, `.idea`, `.husky`, `.githooks`

- **It does so at the top of each checkout that the policy itself opens for writing**:
  a repository, a worktree or a submodule that [tenter knows](git.md#worktrees).
  What `--write` leaves out, what only a pack opens and what no program of yours can write in is passed over.
  In a deeper folder, or in one that is no checkout, a missing name is not held.
- **`.envrc` and `.mcp.json` are not held**, since they are files.
  Git would show an empty one as new, and refuse to switch to a commit that has the real one.
  Git does not show an empty folder, and puts files in one without a word.
- **What you or git put in a held folder outside shows up in the tent at once**, and is locked from the start.
- A name that the policy lists bare under `write` is not held.
  One that a line under `exclude` closes, by the bare name or by its path, is held closed.
- **Every checkout around the start folder is held.** Of the others, there are limits, which keep the start fast:
  - At most 20 get folders: those with the fewest names in their path first, and then by path.
    A checkout that lacks none of the folders does not count.
  - None gets folders from the first one on that would give the list more than 1000 places.
    The folders made around the start folder do not count.

  When a limit leaves a checkout out, `tenter run` says so once.
- **The sticky bit marks a folder that tenter made.** It has the rights `drwxr-xr-t`, less what your umask takes away.
  An empty folder of yours with one of the six names, at the top of a checkout and with that bit, counts as missing.
  One that is there at the start, as when another tent holds it, is held whatever the limits say.
  An empty folder without the bit is your own: it is locked like any other, and never removed.
- **The last tent that can reach the folder removes it**, [when it ends](camp.md#a-tent).
  A folder with something in it stays, and only loses the bit.
- When a folder cannot be made, no tent starts. The refusal names the folder, and says why.
  Where the checkout is your own and you have no right to write in it, it gives the `chmod u+w` that helps.
- `tenter show` names the folders and makes none.

[limits.md](limits.md#what-runs-outside-later) says what can take such a lock away.

### Tenter's own folders

These rules hold wherever the folders lie, and no line changes them but the one named here.
The exception is [a cache](packs.md#caches), where they hold for the camp's own `_tenter` and `.tenter`,
and for those in what the policy, or a pack under `write` or `read`, opens there:

- Every `_tenter` can be read but not changed. The camp's own is always in the tent, also when no line opens it,
  so the agent knows what is open and [what to ask for](packs.md#when-an-agent-needs-more).
  `exclude: [_tenter]` closes it.
  One that arrives while a tent runs, such as in a new worktree, is locked from the next tent.
- Every `.tenter`, where tenter keeps its log, is closed.
- `/run/user/<your number>/tenter` is closed, but for the tent's own sockets.

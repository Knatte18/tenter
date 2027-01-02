# Trial: links in place of copies for the packages of uv

The pack `python` makes `uv` copy every package into each `.venv`.
Is `UV_LINK_MODE=symlink` a better choice, where the files lie once, in `~/.cache/uv-tents`, and each `.venv` points there?

```yaml
status:   open
outcome:  open; right after the install symlink saves about 95 % of a large .venv and 89 % of a small one (36.1 to 4.0 MB), and it works in every ordinary use that was tried, but an agent that edits its own .venv then changes every other project, cleaning the cache breaks every .venv without uv noticing, and a tent starts slower. Advice, keep copy and tell in the docs how a user chooses symlink
date:     2027-01-02
machine:  Ubuntu 26.04 LTS, kernel 7.3.0-1007-oem, 12 processors, 30 GB of memory, ext4
tools:    tenter and tenter-proxy built from commit e489f1c (v1.8.0-10-ge489f1c), uv 0.13.9, the system's Python 3.14.4
method:   real tents in throwaway camps, each with a HOME and a cache of its own, on a machine that was busy with other work (load 24 to 46); the pack python was used with UV_LINK_MODE taken out and the mode set in the policy, except where the ways to choose the mode were tried
```

## Recommendation

**Keep `copy`, and tell in the docs how a user chooses `symlink`.**

- `symlink` solves the problem of space: 14 worktrees with the large project below come to about 1.8 GB in place of 16.7 GB, the cache included.
  Those are the sizes right after the install;
  with the 44 MB of compiled files in each `.venv` (see [Space](#space)), they come to about 2.4 GB and 17.3 GB.
- It should not be the default, since it takes away what keeps projects apart.
  With `copy`, a changed package reaches another project only at its next install.
  With `symlink` it is there at once, also in what the user runs outside,
  and an agent does it by an ordinary edit of a file in its own `.venv`.
- The makers of `uv` discourage the mode.
- For many worktrees of one project, where all agents are trusted alike, the saving can be worth it.
  [How to choose it](#how-a-user-chooses-symlink) says which line to change.

## Space

Sizes on disk in MB, by `du`, right after `uv sync`.
The small project has 18 packages, such as `httpx`, `pytest` and `ruff`.
The large one has `numpy`, `scipy`, `pandas`, `pyarrow`, `polars`, `scikit-learn`, `matplotlib`, `pyqt6`, `opencv-python-headless` and what they need.

| | Small, `copy` | Small, `symlink` | Large, `copy` | Large, `symlink` |
| --- | --- | --- | --- | --- |
| The cache | 36.2 | 36.2 | 1141.6 | 1141.6 |
| The first `.venv` | 36.1 | 4.0 | 1141.5 | 50.9 |
| Each one after it | 36.1 | 4.0 | 1141.5 | 50.9 |

- A link is not free: it takes about 4 kB here. The large `.venv` has 11 660 of them.
- Python writes its compiled files in the `.venv` in both modes, and none in the cache.
  They took 44 MB in each large `.venv` once the packages had been imported.
- With `copy`, the first project takes its size twice.

## Time

Milliseconds for `uv sync`, measured inside the tent, so without the start and end of the tent.
`copy` and `symlink` ran by turns.

| | `copy` | `symlink` |
| --- | --- | --- |
| Small, empty cache, 3 rounds | 664, 662, 1034 | 560, 449, 392 |
| Small, full cache, 6 installs | 65 to 79 | 37 to 63 |
| Large, empty cache, 2 rounds | 6783, 6639 | 6166, 6330 |
| Large, full cache, 4 installs | 432 to 814 | 84 to 116 |
| Four tents at once, small, empty cache, 2 rounds | 430 to 476 | 347 to 369 |
| Four tents at once, small, full cache, 2 rounds | 56 to 108 | 33 to 55 |
| Four tents at once, large, empty cache, 2 rounds | 8652 to 10 788 | 6214 to 7097 |
| Four tents at once, large, full cache, 2 rounds | 3170 to 7963 | 90 to 244 |

- No install failed, also not with four tents that filled the same empty cache.
- With an empty cache most of the time goes to the download, so those figures say little of the mode.
- Importing the large packages took as long in both modes: 2.5 to 2.7 s against 2.3 to 2.7.

For four tents at once, the milliseconds from their start until all had ended, in rounds 1 and 2:

| | `copy` | `symlink` |
| --- | --- | --- |
| Small, empty cache | 647, 657 | 1532, 1529 |
| Small, full cache | 266, 295 | 1222, 1339 |
| Large, empty cache | 9936, 11 110 | 7721, 8091 |
| Large, full cache | 3661, 8154 | 1793, 1208 |

As a whole, `symlink` was slower for the small project and faster for the large one.
The likely cause of the slower one is that [a tent starts slower](#a-tent-starts-slower):
when the small project ran, the camps still held the three large `.venv` folders
from the timing of single installs of the large project.
This was not measured by itself.

### A tent starts slower

The start of a tent that runs `true`, with large `.venv` folders in the project. Medians of seven starts, in milliseconds:

| Large `.venv` folders in the camp | `copy` | `symlink` |
| --- | --- | --- |
| None | 56 | 54 |
| 1 | 73 | 334 |
| 4 | 124 | 1092 |

In this table, each large `.venv` of links adds about a quarter of a second to every start in the camp,
against less than 20 ms with copies.
When one camp covers 14 such worktrees, that would be some 3.5 s for each start, by the same slope; this was not tried.
The times run from the start of `tenter run` to its end.
Tenter looks through the project for links that lead out both before and after the tent, and that is the likely cause.
It was not measured by itself.
By the table, for a single `uv sync` of the large project from a full cache, in a camp that holds one large `.venv`,
this takes back about half of the time that the links save.

A second measurement gave other figures.
It took five starts of each mode by turns, with one large `.venv` whose packages had been imported,
and with an import run between the starts.
The starts took 243 to 536 ms with `copy` (median 447) and 571 to 794 ms with `symlink` (median 627).
The difference between the modes was then about 180 ms,
and both were far slower than in the table.
The cause was not found.

Since the trial, the search for links that lead out looks only once at each folder that the links lead through,
which makes the start faster.
It was timed by turns with the code before, with folders of 11 660 links each in place of a real `.venv`.
The medians of 15 starts on a busy machine were 220 ms in place of 312 with one folder, and 707 in place of 1140 with four.
Each link is still read by itself, and so is what it leads to, so links still cost more than copies.

## Whether it works

| What was tried | `copy` | `symlink` |
| --- | --- | --- |
| `pytest` and `ruff`, by `uv run` and from `.venv/bin` | Works | Works |
| Compiled parts: each large package above was imported and used | Works | Works |
| The project itself, installed so that its source can be edited | A change shows at once | The same |
| `uv sync` after a change of version, up and back again | Works | Works |
| A `.venv` made in a tent, used outside, where `uv` has its usual cache | Works | Works, as long as `~/.cache/uv-tents` is there |
| `uv sync` outside to a new version in such a `.venv`, then used in a tent | Works | Works |
| A `.venv` made outside in the usual way, used in a tent | Works | Works |
| One made outside with the same mode set, in the usual cache `~/.cache/uv` | Works | **Broken in the tent**, which does not open that cache |
| One made outside with the same mode and `UV_CACHE_DIR=~/.cache/uv-tents` | Works | Works |

In the broken case tenter warns at the start that links lead out, and lists ten of the 871.
Programs then fail as under [What breaks it](#what-breaks-it), and `uv sync` finds nothing to do.
`uv sync --reinstall` in the tent mends it.

`uv` links only files, makes the folders anew, and copies `RECORD`
(its source for [the copy of `RECORD`](https://raw.githubusercontent.com/astral-sh/uv/main/crates/uv-install-wheel/src/linker.rs)
and for [the links and folders](https://raw.githubusercontent.com/astral-sh/uv/main/crates/uv-fs/src/link.rs)).
The small start scripts, such as `pytest`, are written for each `.venv`. A program such as `ruff` is a link.

A package that finds its other files by following its own link to the end looks in the cache, where the other packages are not beside it.
No package here failed for this, but [an open report](https://github.com/astral-sh/uv/issues/23072) tells of `mlx` on macOS.

## What breaks it

With `copy`, none of these commands did anything to a `.venv`. With `symlink`:

| Command | What it did to the `.venv` of another project |
| --- | --- |
| `uv cache prune`, when every package is as it was fetched | Nothing |
| `uv cache prune`, after a package built from a local folder was built anew for another project | That package is gone |
| `uv cache prune --ci` | All packages are gone |
| `uv cache clean httpx` | `httpx` is gone |
| `uv cache clean` | All packages are gone |

**What the user sees** does not name the cache:

```text
ImportError: cannot import name '_console_main' from '_pytest.config' (unknown location)
bash: line 1: .venv/bin/ruff: No such file or directory
AttributeError: module 'httpx' has no attr...
```

The folders are still there, and Python takes an empty one for a package without content.

**`uv` does not notice.** `uv sync` says `Checked 18 packages` and mends nothing, and `uv run` starts the broken program.
The exception was the package built from a local folder, which `uv sync` installed again, since its source had changed.

**It is mended** in each project by `uv sync --reinstall`, or by removing `.venv` and running `uv sync`. Both worked each time.

An agent can run all of these in a tent, since the cache is open for writing.
Our docs also say to remove `~/.cache/uv-tents` when in doubt about it. With `symlink`, that breaks every project at once.

## Safety

Three projects shared a cache: the agent's, one that was installed already, and one installed later.

| What the agent did in its tent | The project installed already, in a tent and outside | The one installed later |
| --- | --- | --- |
| Changed `httpx` in the cache, `copy` | Not changed | **Changed** |
| Changed `httpx` in the cache, `symlink` | **Changed at once in both** | **Changed** |
| Changed `markupsafe` in its own `.venv`, `copy` | Not changed (seen outside) | Not tried |
| Changed `markupsafe` in its own `.venv`, `symlink` | **Changed at once** (seen outside) | Not tried |
| Wrote another program to its own `.venv/bin/ruff`, `copy` | Not changed (seen outside) | Not tried |
| Wrote another program to its own `.venv/bin/ruff`, `symlink` | **The user's `ruff` in the other project was the agent's program** | Not tried |

- **The last four rows are the real difference.** With `symlink` no ill will is needed:
  an agent that puts a `print` in an installed package to find a fault changes that package for all.
- `uv` did not notice in either mode. `uv sync` found nothing to do,
  and `uv sync --reinstall` put the changed `httpx` back from the cache.
  `uv cache clean` and then `uv sync --reinstall` gave clean packages again.
  With `symlink`, every other project must then be reinstalled too.

### The cache only for reading

A pack of the trial listed `~/.cache/uv-tents` under `read`, which wins over `cache`.
One tent was started with `--without` that pack and filled the cache. In the other tents:

| | With the cache only for reading |
| --- | --- |
| `.venv/bin/pytest`, `.venv/bin/ruff` | Work, in both modes |
| A change of a package through the `.venv`, `symlink` | Refused: `Read-only file system` |
| `uv run`, also with `--no-sync`, `uv sync`, `uv lock`, `uv add` | **All stop**, in both modes, also when nothing has to be fetched: `error: Could not acquire lock` |

So the cache cannot be read-only in most tents as `uv` is today, unless the agents there never call `uv`.
[An open report](https://github.com/astral-sh/uv/issues/15934) by one of uv's makers asks for it:
"Currently, uv fails if a populated cache is read-only."

A second cache, for writing, gets round it.
With `UV_CACHE_DIR` set to a folder in the project, `uv run`, `uv sync` and `uv add` worked,
and the `.venv` still pointed into the shared cache for what was there.
But a new `.venv` then fetches everything into the second cache, which is the copy we wanted to avoid.
Tenter also warns of a new `.git` that `uv` makes in such a cache.

## What the makers of uv say

- [The settings](https://docs.astral.sh/uv/reference/settings/):
  "The use of symlink link mode is discouraged, as they create tight coupling between the cache and the target environment."
  They name `uv cache clean`, which "will break all installed packages by way of removing the underlying source files."
- One of them [says](https://github.com/astral-sh/uv/issues/15104) that it is not safe to prune or clear the cache
  while other `uv` commands are running.
  Otherwise, cleaning and pruning is safe for what is installed,
  "with the notable exception of `UV_LINK_MODE=symlink`".
  The condition holds for `copy` too, and it matters for tents that share a cache.
- [The page on the cache](https://docs.astral.sh/uv/concepts/cache/) says that it is "*never* safe to modify the cache directly".
  A link in each `.venv` makes that easy to do by mistake.

## How a user chooses `symlink`

This section tells how it was at the time of the trial.
A value under `env` in the policy has since come to win over that of a pack,
so [one line in the policy](../design/packs.md#links-in-place-of-copies-for-uv) is now enough.

- **Change `UV_LINK_MODE=copy` to `UV_LINK_MODE=symlink` in `_tenter/packs/python.yaml`.**
  The pack with this value was not itself tried.
  The trial took `UV_LINK_MODE` out of its copy of the pack and set `UV_LINK_MODE=symlink` under `env` in the policy,
  which gives the tent the same variable and gave links.
  `tenter up` keeps such a changed pack and says so,
  and it is then no longer updated with tenter.
- **A line `env` in the policy does not work while the pack sets the variable.**
  Tenter refuses two values for one variable, and makes no tent.
- **`link-mode` under `[tool.uv]` in `pyproject.toml` does not work either**, since the variable from the pack wins.
- Remove each `.venv` from before, and run `uv sync`.

The docs should say with it: what an agent changes in its `.venv` reaches every project with the same cache,
`uv cache clean` breaks them all until `uv sync --reinstall`, and a tent starts slower.
[limits.md](../design/limits.md#what-runs-outside-later) needs a word for this mode in two places.
It says of a `.venv` that "One made in a tent has files of its own", which is not so with `symlink`.
It also advises removing `~/.cache/uv-tents` when in doubt,
which then breaks every `.venv` until `uv sync --reinstall`.
A cache of its own for one group of worktrees, by another folder in the lines `cache` and `env` of the pack,
would keep other projects out of it. This was not tried.

## pnpm

Only read about, not tried.

- **The same switch does not exist.** [`packageImportMethod`](https://pnpm.io/settings/node-modules) has
  `auto`, `hardlink`, `copy`, `clone` and `clone-or-copy`. On Linux, `auto` tries hard links first.
- **[The global virtual store](https://pnpm.io/global-virtual-store) is the same idea.**
  Each `node_modules` "contains only symlinks pointing into this shared location".
  It is off by default for projects and "marked as experimental".
- [Its page on worktrees](https://pnpm.io/git-worktrees) recommends it for them, and warns:
  "Do not use one writable pnpm store for mutually untrusted agents or users."
- It is ahead of `uv` in two things. [`pnpm store prune`](https://pnpm.io/cli/store) looks through the projects it knows
  and keeps what they use, and [`frozenStore`](https://pnpm.io/settings/store) installs from a store that is only for reading,
  when all that is needed lies there.

So it fits `pnpm` better than `uv`, but with the same risk while the store is open for writing.

## Other ways to store the files once

- **`clone`, also called reflink**: the files share their blocks on the disk until one of them is changed.
  It saves the space and keeps the projects apart, so it is the best way where it exists, such as on btrfs and on XFS made with it.
  ext4 has none. uv [names `clone` as its default](https://docs.astral.sh/uv/reference/settings/) on Linux, but the pack sets `copy`.
- **`hardlink`**: saves as much as links do, and survives a cleaned cache, since a file stays while a name for it is left.
  But a change reaches every project at once, as with `symlink`.
  [limits.md](../design/limits.md#what-runs-outside-later) tells of this for a `.venv` made outside.
  In a tent, the cache and the project are mounts of their own, and Linux makes no hard link from one mount to another.
  This was not tried.

## What was not tried

- A quiet machine, other file systems, and a Python that `uv` has installed.
- Packages that start with GPU libraries, such as `torch`.
- `uv cache clean` at the same moment as an install in another tent.
- More than four tents at once, and more than four large `.venv` folders in one camp.

Nothing of the trial is left: all camps were stopped, no process of it ran afterwards, and its folder is removed.

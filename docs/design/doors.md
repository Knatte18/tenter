# Doors

Part of [the v3 design](OVERVIEW.md).

A door is a [pack](packs.md) with a `type`.
The agent asks for something, and the work is done outside the tent.
It gives no address and has no login, and nothing goes through the [proxy](proxy.md).

| Class | Who checks what the agent asks for | Type |
| --- | --- | --- |
| **Command door** | Tenter, which knows the program, checks the command and runs it outside | `git`, and later perhaps `gh` |
| **Socket door** | The program at the other end. Tenter only opens the way to it | `socket`, such as to lym |

Each type is its own small package in tenter's code.
There is no door that runs any command outside.

## `git`

```yaml
# git.yaml
type:  git
allow: [add, commit, status, diff, log, show]
```

`git` in the tent is a shim that sends the command out, where it is checked and run.
The real git is not in the tent.

Everything is closed until it is opened:

- A command that `allow` does not list, such as `init` or `config`, is refused everywhere.
- An option that the pack does not open is refused too, on every command.
  `git diff --output=<file>` would otherwise write outside the tent, and `git diff --no-index` would read any file.

Where git works follows from [the paths](paths.md), so there is no list of repositories:

| The folder is under | What the door allows |
| --- | --- |
| `write` | everything in `allow` |
| `read` | only what changes nothing, such as `status` and `log` |
| `exclude`, or not listed | nothing |

- For a worktree, the rule holds for both its own folder and the one with the repository's `.git` folder.
  The door checks at each command, so a new worktree works at once.
- The door knows which room is asking.
  In [a room with less](OVERVIEW.md#a-room-with-less), the worktree's own folder must be one the room can change.
  The repository's `.git` folder is then weighed by the policy alone, since commits are stored there.
- It trusts a `.git` it finds because the agent cannot make or change one.
  Where the policy puts `.git` under `write`, the door refuses.
- It refuses to add a repository inside the repository.
- It runs no code from the project, so git hooks are skipped, and the answer to the agent says so.
- It refuses a file that git would send through a filter, such as one in Git LFS.
  A filter is a program the project chooses, and without it the wrong content would be committed.
- A commit gets your own name and address, and `git add` leaves out what your own ignore file names.
  The door reads both outside the tent.
- It runs outside, so files hidden in the tent do not look deleted to it.
- It refuses a command that would add or show an excluded file, such as `git add .env` or `git show HEAD:.env`.
  It can read such a file itself, so the agent would otherwise get the content through it.
- `push`, with a filter on branches, and `fetch` come later.
  Git then runs outside with the user's own login, and finds the address in `.git/config`.
  `pull` comes last, since its merge changes files and can conflict.

### A tent with free git

A repository where the agent may do anything with git gets a policy of its own, with the real git and no door:

```yaml
# playground.yaml
path:    ~/Code/playground
write:   [., .git]
read:    []
exclude: []
packs:
  - claude
  - dotnet
  - commands: [git]
```

- It is a tent of its own because `.git` under `write` opens every `.git` the policy covers.
- The agent can leave something in `.git` that runs when you use git there outside the tent.
  It therefore suits repositories for trials.
- Tests that run `git init` get such a policy too, apart from the agent's.

## `socket`

A unix socket is a file that programs on the same machine talk through.
This door puts the folder with a program's socket into the tent:

```yaml
# lym.yaml
type:   socket
folder: ${env:LYM_SOCKET_DIR}
```

- The program must itself check what it agrees to. Tenter knows nothing about it, and copies no messages.
- The program can ask Linux which process is calling, as it can without tenter.
- It is the folder and not the file, since a program that starts again often makes a new socket file.
  The folder should hold the socket and nothing else.
- Such a pack lies in the project or with the program, and does not come with tenter.

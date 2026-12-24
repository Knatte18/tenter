# Paths

Part of [the v3 design](OVERVIEW.md).

- `write`: can be read and changed.
- `read`: can be seen but not changed.
- `exclude`: the content is not available, as if not listed. Needed only inside an opened folder.

Each lists files and folders.
A policy always has all three, in that order, also when one is empty, as in `read: []`.

A line has one of three forms:

- `.` or `./docs` is relative to the policy's `path`.
  Where the tent is started never matters.
- `~/...` or `/...` is a full path.
  It may hold a `*` for a part of one name, as in `~/.claude-account*/projects`, which covers what exists when the tent is made.
- A bare name, such as `.env`, matches every file and folder of that name in the tent, also ones made later.

There are no other patterns.

## Where `path` starts

`path` is a full path, or relative to the folder the policy file lies in, so the policy works on every machine.
It gives no access by itself.

| The policy file | `path` |
| --- | --- |
| `webshop/_tenter/webshopT.yaml` | `..` |
| `webshop-hub/_bolt/_tenter/webshopT.yaml` | `../..` |

`tenter show` prints the full path.

## Environment variables

A file or folder can come from a variable, in a policy or a pack:

```yaml
path:  ${env:WEBSHOP_PATH:-..}                  # the variable, or else ".."
write: ["${env:WEBSHOP_OUT}"]                   # no default: must be set
read:  ["${env:SHARED_DATA:-~/shared}/prices"]
```

- What stands after `:-` is the default, used when the variable is missing or empty. It follows the ordinary path rules.
- When a variable is missing or empty and has no default, no tent is made, and tenter names the variable.
  `${env:SHARED_DATA}/prices` would otherwise become `/prices`.
- The variable itself must hold a full path.
- Tenter reads it outside the tent, when the tent is made, from the environment it is started in.
  It reads no `.env` file, since the agent might be able to change one.
- It works only in paths, and is refused in `commands`, `network`, `env` and `allow`.
  The file in git then always shows what the agent may do.
- It does not bring the variable into the tent. The [`env` pack](packs.md#environment-variables) does that.

Lym writes variables in the same way, and its code for it, `internal/yamlengine/resolve.go`, can be copied.
Two things must differ: lym lets an empty variable without a default through, and it expands every value.

## Which line wins

The most precise line wins, whichever its list:

```yaml
write:   [./webshop]          # can be changed
read:    [.]                  # the rest of the hub can only be read
exclude: [./webshop/private]  # does not exist for the agent
```

A name is as deep as the entry it matches, so `.git` under `read` wins over a writable folder above it.
When the very same entry is in several lists, the last of them wins, which is the strictest.
Lines from the policy and from its packs are weighed together.

## Names tenter protects by itself

- **`.git`** is under `read`, so search and build tools can read it.
  A policy that lists `.git` itself replaces this, as in [a tent with free git](doors.md#a-tent-with-free-git).
- **`_tenter`** is under `exclude`, and no policy can change that.
  The policy can therefore lie inside a folder the agent works in, and the agent can neither read it nor make a new one.
- **`.vscode`, `.idea`, `.envrc`, `.mcp.json`, `.husky` and `.githooks`** are under `read`.
  An editor, a shell, git or an agent outside the tent can run what they say, just because you open the project.
  A policy that lists one of them itself replaces this, such as `write: [., .vscode]`.

A refusal says which line caused it, since a hidden folder otherwise looks like a fault.

## How the names are enforced

AppArmor enforces the names.
`sudo tenter add` loads them, once per machine and again when the list of names changes.
A trial on 2026-12-22 passed every case for `.git` and `_tenter`:
the agent could not make, change, move or delete one, also in a worktree made while the tent ran.
The other names, and hiding one such as `_tenter` or `.env`, are not yet tried.

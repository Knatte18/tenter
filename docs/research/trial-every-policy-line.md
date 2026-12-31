# Trial: every line that a policy or a pack can hold

Does every line that a policy or a pack can hold do exactly what
[packs.md](../design/packs.md) and [paths.md](../design/paths.md) say?

```yaml
status:   open
outcome:  open; nearly all of it holds, but an exclude line with a * can be dropped in silence, and nine smaller faults
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB memory
setting:  tenter and tenter-proxy built once from 220f607 (v1.7.0-13-g220f607), cargo's release build
tools:    bubblewrap 0.11.1, git 2.53.0, go 1.26.8
method:   917 cases and 200 random mixes of lines in real tents, each project with a home folder of its own; no model, no real login
```

## Answer

**Nearly every line does what the two documents say, with one fault that leaves open what a line should close.**

**A line with `*` is dropped without a word when a closed folder lies between what the `*` matched
and the place the line leads to (T20).**
With `write: [., ./a/b/c]` and `exclude: [./a/b, "./*/b/c"]`, the agent reads and changes what lies in `a/b/c`.
With the path written out in place of the `*`, it can do neither.
A `read` line that should win over an equally precise `write` is lost in the same way.
Of the 200 random mixes, 182 gave what `paths.md` says for every path, and the other 18 differed for this reason alone.
`tenter show` said the same as the tent did for every path it was asked about, a third of them and all that differed.

What held:

- **Every wrong line was refused, and the refusal named the file and the line.**
  Every right one gave a tent. That was tried for each field, in the policy and in packs.
- The most precise line won, and the strictest of equally precise ones, but for T20.
- No line opened a place that tenter makes itself, also not through a link, a `*` or `//`.
- Each protected name was locked at the top of a checkout and deeper, and opened only by its bare name.
  A missing folder of such a name was held at the top of a checkout.
- Every shipped pack worked alone and with the others.
- `commands`, `scripts`, `env`, `files`, `sockets` and `outside` did what `packs.md` says.

The other faults:

| Entry | Fault | Kind |
| --- | --- | --- |
| T18 | Some refusals show `~/r/.git/hooks` as `/home/r/.git/hooks`, a path that is not there | message |
| T18 | `write: [_tenter]` is refused with the advice `write ./_tenter`, which is refused too | message |
| T4 | `https://nrk.no`, `*.nrk.no`, `nrk.no.` and `blåbær.no` are refused as having no dot in them, and `network: [all]` without the form that works | message |
| T4 | Seven refusals leave out what is wrong or what to write, such as `unknown key exlude` | message |
| T23 | A folder of your own that you cannot read stops every start, also when `exclude` closes it, and nothing says what to do | message, design |
| T23 | When an opened protected name is a link, a tent starts with the warning that nothing has this name; `camp.md` says that no tent starts | message, design |
| T23 | A bare name under `exclude` also closes the opened folder itself, where `paths.md` says "in the folders" | design |
| T22 | `camp.md` promises a word about the start from 1000 places, and a refusal that names a folder; neither exists, and closed files reach the limit earlier than it says | message, design |
| T23 | `exclude: ["./*/private/"]`, a form that `paths.md` shows, gives two warnings about tenter's own folders at every start | message |

Two things are no faults, but worth knowing:

- `read: [/home]` gave a start of 27 seconds on this machine, where `/home` holds a developer's real home folder.
  A project of 100 100 folders took under a second.
- `exclude: [./f/]` closes a file `f`, while the bare `f/` covers only folders.
  `paths.md` says that a line that ends in `/` names a folder, and nothing about a file there.
  The line errs on the safe side.

## How it was run

Each group of cases had a throwaway project with a camp of its own.
A small program in the tent tried each path: list or read it, then write.
It told apart what is missing, closed, readable and writable, and a mark it left was looked for on the real disk.

The expected result was written down from the documents before each run.
Where a result differed, the case was first checked for a mistake of its own.
Several had one, such as a start folder that the policy did not open, so all parts but the sizes were run a second time.
The figures are from the second run.

| Part | Cases | Differed | Time | Load before | Load after | Least free memory |
| --- | --- | --- | --- | --- | --- | --- |
| Forms of each field | 399 | 0 | 2 s | 12.71 | 12.71 | 15.0 GB |
| Packs and their fields | 216 | 0 | 9 s | 13.28 | 17.81 | 13.6 GB |
| Paths and precedence | 150 | 6 | 38 s | 13.28 | 18.47 | 13.2 GB |
| Protected names | 134 | 1 | 9 s | 13.28 | 17.81 | 13.6 GB |
| Random mixes | 200 | 18 | 17 s | 12.94 | 15.44 | 14.4 GB |
| Sizes | 18 | 2 | 43 s | 14.60 | 13.24 | 14.4 GB |

- "Differed" counts cases that went against a document, and the file `f` closed by `./f/`.
  Faults in the wording of a refusal are not in it.
  Eight more cases differed from what was written down, and were judged to hold:
  five where only a process number in the text changed, one that [camp.md](../design/camp.md) explains,
  one where the order in `PATH` had been written down wrong,
  and one where the word looked for stood in another message.
- The count is of cases, and a row can hold several of them, or a mark that is no case of its own.
  In Paths and precedence the six are one case for the `*`, two for the bare names `lib` and `*`,
  one for the folder without rights, one for the warnings about tenter's own folders at a later start,
  and the file `f`.
  That `exclude` or `read` with such a `*` loses to `write` was shown by hand and by the random mixes,
  and is not among the six.
  In Sizes the two are the missing word about the time, which two rows mark,
  and the folder that the refusal should name.
- The load is the average over one minute. Packs, paths and names ran at the same time, and sizes alone.
- Up to seven other trials of tenter ran on the machine meanwhile, beside a desktop, a browser and editors.
- All runs together took under five minutes.
  Available memory was read every second and never came near the limit of 4 GB.

## Fields of the policy and of a pack

Unless a row names another source, what was expected is from
[The check before the start](../design/camp.md#the-check-before-the-start),
which refuses an unknown key and a value of the wrong kind.

| What was done | Expected | What happened |
| --- | --- | --- |
| `write`, `read`, `exclude`, `sockets`, `scripts` in a policy, and `cache` in a pack, with a right path | A tent, [Policy and packs](../design/packs.md#policy-and-packs) | Held |
| The same as a text, as a map, as a list in a list, with nothing after it, and given twice | Refused; for a key given twice, [Policy and packs](../design/packs.md#policy-and-packs) | Held: file, line, and the form to write, such as `write: [a, b]` |
| The same with `[""]` and with `[~]` | Refused | Held: `read has an empty value`, and to put `"~"` in quotes |
| The same with `[]`, as a list with dashes, and with one path twice | A tent; no document speaks of a path twice | Held |
| The same with `..` in a path and with `~root/x` | Refused; no document says so | Held |
| A bare name under `write`, `read`, `sockets` and `scripts` | Refused, [How a line is written](../design/paths.md#how-a-line-is-written) | Held: `write ./docs`. For `_tenter` the advice is wrong, T18 |
| In a pack: a relative path, a bare name and a protected bare name under each of them | Refused, but for a bare name under `exclude`, [Policy and packs](../design/packs.md#policy-and-packs) and [Names tenter protects](../design/paths.md#names-tenter-protects) | Held |
| `path` as a list, a map, empty, bare, with a `*`, with `${folder-as-name}`, twice, and missing | Refused; for a bare name, a `*`, `${folder-as-name}` and no `path`, no document says so | Held |
| `path` as `..`, a full path, `"~"`, a link, and from a variable | The camp covers that folder, [How a line is written](../design/paths.md#how-a-line-is-written) and [Links](../design/paths.md#links) | Held |
| `path` that is missing, or a file | Refused; no document says so | Held |
| `path` changed in a running camp | `tenter up` refuses and `tenter run` goes on, [The camp](../design/camp.md#the-camp) | Held |
| `path`, `packs`, `git` and `network: all` in a pack, and `cache` in a policy | Refused, [Policy and packs](../design/packs.md#policy-and-packs) and [Caches](../design/packs.md#caches) | Held |
| `packs` as a text, with nothing, twice, with a pack that is not there, and `../go` | Refused; for a pack that is not there and `../go`, no document says so | Held |
| `packs: [~]` | Refused | Held, with advice that does not fit the key, T4 |
| `git` right, empty, as a text, twice, with `push`, and without the pack `git` | A tent for the first two, else refused, [The pack `git`](../design/packs.md#the-pack-git) and [The commands of the door](../design/git.md#the-commands-of-the-door) | Held; for `push` the commands it takes are listed |
| `commands` with a path, a `*`, a variable, nothing, and twice | Refused, [Programs](../design/packs.md#programs) | Held |
| `commands: [""]` | Refused | Held, with an empty reason, T4 |
| `commands: [make test]` and `[7]` | Skipped and named | Held |
| `env` by name, with a value, one value twice | The variables, [Environment variables](../design/packs.md#environment-variables) | Held |
| `env` as a map, with nothing, twice, two values for one name, `1A=x`, `A-B=x`, a `${` that is no word of tenter's | Refused; for two values, [Policy and packs](../design/packs.md#policy-and-packs); for the two names and the `${`, no document says so | Held |
| `env: ["=x"]` | Refused; no document says so | Held, with an empty name, T4 |
| `env` that sets `HOME`, `USER`, `PATH`, `TERM`, `LANG`, `HTTPS_PROXY`, `no_proxy` | Refused, since tenter sets them, [Policy and packs](../design/packs.md#policy-and-packs) | Held |
| `network` with a name and a port, `all`, `[]`, one address twice | A tent, [Which addresses are open](../design/network.md#which-addresses-are-open) and [Opening every address](../design/network.md#opening-every-address) | Held |
| `network` as a text, with nothing, twice, port 0 and 65536, an IP address, a name without a dot | Refused; for the last two, [Which addresses are open](../design/network.md#which-addresses-are-open); for the ports, no document says so | Held |
| `network` with `https://`, `*.`, a dot at the end, a letter outside ASCII, and `[all]` | Refused; for the dot, [Which addresses are open](../design/network.md#which-addresses-are-open); for `[all]`, [Opening every address](../design/network.md#opening-every-address); for the others, no document says so | Held, with a reason that is not true or does not help, T4 |
| 18 forms of an address with rules, such as `via` without `allow`, and 7 of a login | Refused, or a tent for the right ones, [Logins the agent never sees](../design/network.md#logins-the-agent-never-sees) | Held; one shows `~` as `/home`, T18 |
| `files` right and `{}` | A tent, [Files a pack puts in the tent](../design/packs.md#files-a-pack-puts-in-the-tent) | Held |
| `files` as a list, a place twice or in two ways, a source with `..` or a full path, a place in `_tenter`, `.tenter` or `/etc/passwd`, a word without a login | Refused, [Files a pack puts in the tent](../design/packs.md#files-a-pack-puts-in-the-tent) and [Places no line can name](../design/paths.md#places-no-line-can-name); for the source, no document says so | Held |
| `files` with the place `~/*` or `~/.ready/` | Refused; no document says so | Held, but the path is shown under `/home`, T18 |
| `outside` as a list, with nothing, a name twice, `a/b`, `tenter`, a fixed `git`, a relative program, a quote, a `\`, a `${`, an unknown key, the form of v1.6.0 | Refused, [Commands that run outside](../design/packs.md#commands-that-run-outside) | Held, and most say what to write |
| Variables: missing, empty, with a default, relative, with a `*`, two in a line, one in the middle, without `}`, outside paths | As [Paths from variables](../design/paths.md#paths-from-variables) says | Held |
| An empty file, a comment alone, a text, a list, UTF-16, a byte that is not UTF-8, a second document, an anchor, an alias, a tag, a merge key, U+2028, U+2029, U+0085, U+FEFF in the middle, a control character | Refused; for the signs and UTF-16, [What YAML may hold](../design/rust.md#what-yaml-may-hold); for an anchor and an alias, [Policy and packs](../design/packs.md#policy-and-packs) | Held; `*.pem` without quotes gets the advice to add them |
| CR LF, a byte order mark first, a list over several lines | A tent, [What YAML may hold](../design/rust.md#what-yaml-may-hold) | Held |
| An unknown key, `Read`, a key that is a number or a list, a tab before a key, no space after `:` | Refused | Held, without what to write, T4 |
| A pack that is empty or holds a comment | A tent, [Policy and packs](../design/packs.md#policy-and-packs) | Held |
| A pack that is cut off, a text, not UTF-8, or has an unknown key | Refused | Held, and the pack is named |

## Which line wins

Unless a row names another source, what was expected is from [Which line wins](../design/paths.md#which-line-wins).

| What was done | Expected | What happened |
| --- | --- | --- |
| The example of [Which line wins](../design/paths.md#which-line-wins) | As its comments say | Held |
| `write`, `read` and `exclude` for one path | The strictest | Held |
| `write` and `cache` for one folder | `write`, so the folder is searched | Held |
| `write` or `read` and `sockets` for one folder; `exclude` and `sockets` | `sockets`; `exclude` | Held |
| `read` in the policy or a pack against `write` in the other | The strictest | Held |
| `exclude` in the policy for a folder in what a pack opens | Closed | Held |
| `scripts` with `write`, and with `exclude`, for one folder | Can be changed; closed | Held |
| A folder that a line opens in a closed one | Open, and the closed one cannot be listed | Held for a line with the path written out |
| The same with a `*` that matched above the closed folder | Open | **Closed**, T20 |
| `exclude` or `read` with such a `*` against an equally precise `write` | Closed; readable | **Can be changed**, T20 |
| A `read` line for one file in a writable folder | That file cannot be changed | Held |
| A `.env` closed by its bare name in a folder that is open in a closed one | Closed | Held |
| 200 random mixes of 2 to 12 lines in a policy and two packs, from a fixed seed, over 43 paths with links, bare names and `*` | Tent, `tenter show` and `paths.md` agree for each path | 182 agree in full, with `tenter show` asked for a third of the paths and all that differed. 18 differ, all as T20. Of the 182, 13 were refused, since a line led through a link that the agent could change, as the document says |

## Paths

Unless a row names another source, what was expected is from
[How a line is written](../design/paths.md#how-a-line-is-written).

| What was done | Expected | What happened |
| --- | --- | --- |
| Relative, full and `~` paths; a `/` at the end, `//` and `/./` | That place | Held |
| `*` for a whole name, a part, twice, in the middle, and over names with a dot first | Matches one name | Held |
| `write: ["./*"]` over protected names | Not opened for writing | Held |
| A bare name at every depth, in a `.git`, in `webshop.git`, and in a pack's folder | Closed, open, closed, open | Held |
| `exclude: [lib]` with `write: [~/lib]`, and `exclude: ["*"]` | What lies in the opened folders is closed | **The opened folder itself is closed**, T23 |
| `private/` as a bare name | Covers folders and no files, [Folders that are missing](../design/paths.md#folders-that-are-missing) | Held |
| A `read` line through a file, as `./f/x`; the same under `write` | Skipped; refused, [The check before the start](../design/camp.md#the-check-before-the-start) | Held |
| A file made in an open folder while the tent runs, and a `.env` in the next tent | Open; closed | Held |
| 32 odd names: spaces first, last and between, `æøå`, Japanese, an emoji, a tab, a line break, quotes, `\`, `:`, `#`, `--write`, `$HOME`, `~`, `...`, both forms of `é`, and bytes that are not UTF-8 | The folder can be read, and `tenter show` says so; no document speaks of such names | Held |
| A folder at a depth of 100 under `read` and `write`, with a name to lock and one to close at the bottom | Locked and closed there; no document names a depth | Held |
| `tenter run` started at a depth of 100 | A tent there; no document names a depth | Held |
| `/`, `/etc`, `/tmp`, `/proc`, `/dev`, `/dev/shm`, `/run`, `/run/user` and what lies in them, under `write`, `read`, `exclude`, `sockets` and `scripts`, also as `//tmp/`, `/tmp/.`, `/t*` and through a link | Refused, [Places no line can name](../design/paths.md#places-no-line-can-name) | Held |
| `exclude` through a link to `/proc` | Skipped with a warning, [Links](../design/paths.md#links) | Held |
| `/sys`, `/boot/efi` on another file system, and `/usr` with something closed in it | Can be read; closed there, [Paths](../design/paths.md) | Held |
| The home folder under `read` | Can be read, `~/.tenter` closed, [Tenter's own folders](../design/paths.md#tenters-own-folders) | Held |
| `/home` under `read` | Can be read | Held, after 27 seconds |
| A pipe under `exclude` and `read` | Closed; can be read; no document speaks of a pipe | Held |
| A folder of your own without rights, alone and under `exclude` | Nothing says that it stops the start, [The check before the start](../design/camp.md#the-check-before-the-start) | **No tent**, T23 |
| Missing: `write`, a bare name under `write`, `read`, `sockets`, `exclude`, and `exclude` with a `/` at the end | Made, skipped, skipped, skipped, skipped, made and closed, [Folders that are missing](../design/paths.md#folders-that-are-missing) | Held |
| The same where a `write` line makes a folder there or below | The line holds for it, [Folders that are missing](../design/paths.md#folders-that-are-missing) | Held |
| `exclude: ["./*/secret/"]` | Made in every folder that matches, [Folders that are missing](../design/paths.md#folders-that-are-missing) | Held, with two warnings at every start, T23 |
| A path in another user's closed folder under `exclude`, `read` and `write` | Skipped; refused; refused, [Folders that are missing](../design/paths.md#folders-that-are-missing) | Held |
| A bare name that matches nothing | Only `tenter show` names it, [The check before the start](../design/camp.md#the-check-before-the-start) | Held |
| One link, two after one another, a link and a file behind it | Followed, and there in the tent too, [Links](../design/paths.md#links) | Held |
| A line through a link in a writable folder, also with `--write` that leaves it out | No tent; line and link named, [Links](../design/paths.md#links) | Held |
| A link under `exclude`, by path and by bare name | The target is closed, and both are named, [Links](../design/paths.md#links) | Held |
| A link to itself and to nothing, under each list | Never stops an `exclude`; skipped or made, [Links](../design/paths.md#links) | Held |
| 13 kinds of [links that lead out](../design/paths.md#links-that-lead-out), at the start and new ones | Named, at most ten, and none is changed | Held |
| A second name of a closed file, and of one under a protected name | No tent, unless both are closed, [camp.md](../design/camp.md#the-check-before-the-start) | Held |

## Protected names

Each was tried, where it applies, for `.git`, `.claude`, `.codex`, `.vscode`, `.idea`,
`.husky`, `.githooks`, `.envrc` and `.mcp.json`.
Unless a row names another source, what was expected is from
[Names tenter protects](../design/paths.md#names-tenter-protects).

| What was done | Expected | What happened |
| --- | --- | --- |
| There, at the top of a checkout and deeper | Can be read and not changed | Held |
| Missing, at the top of two checkouts | A folder is held by an empty, locked one that is gone after the tent; a file is not held, and named at the end, [Protected folders that are missing](../design/paths.md#protected-folders-that-are-missing) | Held |
| Missing deeper | Can be made, is named at the end, and is locked in the next tent | Held |
| Moving or removing a protected name, and moving a folder above it | Both stay | Held |
| A link, at the top and deeper, `_tenter` and `.tenter` included | No tent, and the link is named, [The check before the start](../design/camp.md#the-check-before-the-start) | Held |
| A link in a folder that is open only for reading | A tent, [The check before the start](../design/camp.md#the-check-before-the-start) | Held |
| A link with a name that the policy opens | No tent, [The check before the start](../design/camp.md#the-check-before-the-start) | **A tent, with an untrue warning**, T23 |
| Opened by its bare name, there and missing | Can be changed; not held | Held |
| Opened by its path | Refused, with the bare name to write | Held; `.git` is refused outright |
| Under `exclude`, there and missing | Closed; held closed, [Protected folders that are missing](../design/paths.md#protected-folders-that-are-missing) | Held |
| In a folder that only a pack opens | Only `.git` and `_tenter` are locked, and `.tenter` closed, also by [Tenter's own folders](../design/paths.md#tenters-own-folders) | Held |
| The camp's own `_tenter` where no line opens the project, and `.tenter` | Can be read; closed, [Tenter's own folders](../design/paths.md#tenters-own-folders) | Held |
| `exclude: [_tenter]` | Closed, [Tenter's own folders](../design/paths.md#tenters-own-folders) | Held |
| An empty folder left by an earlier tent, and an empty one of your own | Removed; stays, [Protected folders that are missing](../design/paths.md#protected-folders-that-are-missing) | Held |
| A protected folder that comes from outside while the tent runs | Shows, is locked, and stays, [Protected folders that are missing](../design/paths.md#protected-folders-that-are-missing) | Held |
| A checkout without the right to write | The refusal names the folder and `chmod u+w`, [Protected folders that are missing](../design/paths.md#protected-folders-that-are-missing) | Held |
| The repository of a worktree, inside and outside the opened folders, with and without the pack `git` | Locked; opened for reading; not opened, also by [The pack `git`](../design/packs.md#the-pack-git) | Held |
| `~/.claude` outside the policy's folders | Not protected | Held |

## Packs and their fields

Unless a row names another source, what was expected is from
[Packs shipped with tenter](../design/packs.md#packs-shipped-with-tenter).

| What was done | Expected | What happened |
| --- | --- | --- |
| `default`, `git`, `go`, `dotnet` and `claude`, each alone | Its programs work | Held; `claude` with a stand-in program and a made-up login |
| All together, with `git commit` in the tent | Work side by side, [The pack `git`](../design/packs.md#the-pack-git) | Held |
| `tenter init`, once and again | Makes a policy; refuses, [The first policy](../design/packs.md#the-first-policy) | Held |
| A pack copied by `tenter up`, by `tenter run`, and a missing `default` | Copied, and said | Held |
| A changed copy, and a file added beside it | Kept, with a warning, and marked by `tenter show` | Held |
| An unchanged copy of the first version of `claude` | Replaced | Held |
| A pack of your own, one named `go`, and a `default` with less in it | Yours counts, also by [The `default` pack](../design/packs.md#the-default-pack) | Held |
| A pack that is missing, a folder, a pipe, without rights, or a link to nothing | Refused, with its name; no document says so | Held |
| Two packs with equal and with different rules, values or files | A tent; refused, with both lines, [Policy and packs](../design/packs.md#policy-and-packs) and [Files a pack puts in the tent](../design/packs.md#files-a-pack-puts-in-the-tent) | Held |
| `tenter run --without` for a shipped pack and for one with `outside` commands | What the pack opens is left out, [Fewer packs for one run](../design/camp.md#fewer-packs-for-one-run) | Held |
| A cache with a `.git`, `_tenter`, `.tenter` and `.vscode` in it | Not searched, [Caches](../design/packs.md#caches) | Held |
| A cache that the policy or a pack also opens: the same folder, above it and in it | Searched there, [Caches](../design/packs.md#caches) | Held |
| A cache that is missing; a closed folder in one; the camp's own folders in one | Made; closed; protected, [Caches](../design/packs.md#caches) | Held |
| `tenter show`, of all and of a path in a cache | Lists the caches that are not searched, and says that the path lies in one, [Caches](../design/packs.md#caches) | Held |
| A program behind two links, in two folders, in a closed folder, not executable, and missing | As [Programs](../design/packs.md#programs) says; the last two skipped and named | Held |
| The order in `PATH` | Folders of listed programs, the others, tenter's own, [Programs](../design/packs.md#programs) | Held |
| `tenter`, `bwrap` or `git` in a folder open for writing, also in a pack and with `--write` | Refused, [Programs](../design/packs.md#programs) | Held |
| `tenter run` with a path, a closed path, and a name that is not there | Starts; refused with the reason, [Programs](../design/packs.md#programs) | Held |
| A script: run from outside and in the tent, new, writable, closed, in two folders, not executable | As [Scripts](../design/packs.md#scripts) says | Held |
| `scripts` that is missing, names a file, or has a `:` in its path | Skipped, skipped, refused, [Scripts](../design/packs.md#scripts); for the `:`, no document says so | Held |
| A program and a script with one name | The program, [Scripts](../design/packs.md#scripts) | Held |
| `env`: `~`, `${folder-as-name}`, spaces, a name that is not set outside | As [Environment variables](../design/packs.md#environment-variables) and [Paths from variables](../design/paths.md#paths-from-variables) say | Held |
| A file at home, in `/tmp` and in `/etc` | A new copy each time, changeable but in `/etc`, [Files a pack puts in the tent](../design/packs.md#files-a-pack-puts-in-the-tent) | Held, and nothing outside changed |
| A file over a real one, in a folder with no such file, in a closed folder, over an `exclude` line, over a folder | Covers it; refused; read-only; wins; refused, [Files a pack puts in the tent](../design/packs.md#files-a-pack-puts-in-the-tent) | Held |
| The words `${false-key}`, `${via:NAME}` and `${repository}` in an ordinary folder, a worktree and a bare repository | Filled in, and other `${...}` left, [Files a pack puts in the tent](../design/packs.md#files-a-pack-puts-in-the-tent) | Held |
| A line that opens a login file, a link to it, and a second name of it | Refused, [Logins the agent never sees](../design/network.md#logins-the-agent-never-sees) | Held |
| `outside`: a fixed command, one with a doorman, input, exit code, `--label`, a name taken by a program or by the shell | As [Commands that run outside](../design/packs.md#commands-that-run-outside) says | Held |
| `outside` with a missing program, one the agent can replace, a name in two files, a changed line | Warned; refused; refused; a new yes is needed, [Commands that run outside](../design/packs.md#commands-that-run-outside) | Held |
| `sockets`: one in the folder and below it, under `write`, under `read`, made later, in a protected folder, a line that names the socket | As [A program outside the tent](../design/packs.md#a-program-outside-the-tent) says | Held |
| `tenter ask` for an address, a program and a path, and for what cannot be asked for | Taken; refused with the reason, [When an agent needs more](../design/packs.md#when-an-agent-needs-more) | Held |
| `tenter ask` with a reason of 200 characters, of 201, and over two lines | Taken; refused; refused, [When an agent needs more](../design/packs.md#when-an-agent-needs-more) | Held |
| `tenter approve` | Adds the value, and leaves the rest of the file as it was, [When an agent needs more](../design/packs.md#when-an-agent-needs-more) | Held |

## Sizes

Five starts of `true` for each row, after one more that came first.
Unless a row names another source, what was expected is from
[The check before the start](../design/camp.md#the-check-before-the-start).

| What was done | Median, and the range | Expected | What happened |
| --- | --- | --- | --- |
| A small project | 56 ms (43 to 100) | | For comparison |
| 1000 bare names under `exclude` that match nothing | 73 ms (60 to 96) | A tent | Held |
| 1000 bare names that match a file each | 1364 ms (1148 to 1416) | A tent, and a word about the time | **A tent, and no word**, T22 |
| 1000 files under `read` | 1767 ms (1243 to 1953) | The same | **A tent, and no word**, T22 |
| 1000 variables | 45 ms (40 to 58) | A tent | Held |
| 1000 addresses | 62 ms (59 to 76) | A tent | Held |
| 1000 programs that are not there | 49 ms (47 to 64) | A tent, and each is named | Held |
| 3100 closed files | | No tent, and the folder with the most is named | **No tent, and no folder is named**, T22 |
| 200 checkouts | 701 ms (449 to 851) | 20 get held folders, and tenter says that 180 do not, [paths.md](../design/paths.md#protected-folders-that-are-missing) | Held |
| The same, started in number 150 | 496 ms (479 to 537) | That one is held too, [Protected folders that are missing](../design/paths.md#protected-folders-that-are-missing) | Held |
| 100 100 folders | 753 ms (668 to 1265) | A tent | Held |
| The same with three bare names under `exclude` | 762 ms (755 to 784) | A tent | Held |
| The same, where the policy opens 1001 of them | 36 ms (35 to 54) | A tent | Held |

The limit for the number of places was looked for in rough steps.
With closed files, 1749 places gave a tent and 1849 did not. With files under `read`, 2949 did and 3149 did not.

## Not tried

- **`tenter learn`**, which [packs.md](../design/packs.md#making-a-pack-with-tenter-learn) describes.
  It is not built yet, as [the plan](../design/plan.md) shows.
- **What a person answers in a terminal**, to `tenter up` and `tenter approve`.
  Each yes was given with `--yes` or with the number of the proposal.
- **Traffic to real addresses.** The lines were read and weighed, but no request was sent through the proxy.
- **A real login and its renewal**, and Claude itself. The trial had only a made-up login and a stand-in program.
- **An older Linux**, where a socket made after the start may be reachable, and other machines.
- **A network drive or another kind of file system for the project.** Only one folder of another file system was read.
- **More random mixes.** The 200 use no `scripts`, `sockets` or `files`, and no `*` in the middle of a name.
- **What takes the time with `read: [/home]`.** It was timed once and not looked into.
- **Folders of another ordinary user.** All files were the trial's own or root's.
- **`path: /` with no other camp on the machine.** `/` was refused since it overlapped another camp,
  so what tenter does with it alone was not seen.
- **Some sentences of [packs.md](../design/packs.md)**, for which the trial had no case:
  a replacement of a pack that is stopped between its two moves;
  the limits of 20 proposals of a tent and 100 of a camp;
  a control character in what `tenter ask` gets;
  a program of `renew` in a folder open for writing;
  and `tenter approve` when a yes cannot be carried out, when the policy was saved meanwhile,
  when `policy.yaml` is a link, with a crashed camp daemon and after `tenter down`.
- **Some sentences of [paths.md](../design/paths.md)**, for which the trial had no case:
  the limit of 1000 places for held folders, since the 200 checkouts reached the limit of 20 first;
  a held folder that two live tents share;
  a submodule as a checkout;
  and a link put into a path while the tent is made.

## Cleaning up

After the last run, these were checked and then the trial's folder was removed:

- No process ran a program from the trial's folder. Two camps had been left by a mistake in the trial,
  whose `path` led to another folder than the one `tenter down` was run in. They were ended with `tenter down` there.
- No mount named the trial's folder, and the number of mounts was 50, as before the trial.
- No socket named the trial's folder.
- The folder in `/run/user` held no camp that was not there before.
- No held folder was left in the 200 checkouts.

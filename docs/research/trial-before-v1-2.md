# An update from v1.1.0, tried before v1.2.0

```yaml
status:   open
outcome:  open; v1.2.0 can be tagged at the tried commit, and some messages can be better
date:     2026-12-29
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-tent built from commit 2fb0a06, the installed files of v1.1.0, Go 1.26.8, Rust 1.100.1,
          bubblewrap 0.11.1, git 2.53.0, Claude Code 2.1.358
method:   parts 1 to 3 by scripts, twice each, in throwaway projects and camps;
          the tests of internal/realclaude, once
```

**`v1.2.0` can be tagged at commit `2fb0a06`. Nothing must be mended first.**

The new version takes over from `v1.1.0` with live tents, and opens the same for the same policy,
but for the changes that were meant.
No wrong setup that was tried opened anything by mistake: most are refused,
a misspelled program is skipped with a warning,
and a folder that cannot be entered stops the tent only when it holds something that tenter must look at.
Four messages do not say all that the user needs, and one of them says less than in `v1.1.0`.
Another asks for more than is needed, as [Seen on the way](#seen-on-the-way) says.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. An update with a live tent, with one camp and with two | Works, once `tenter up` is run for each camp | 2 | 2.4 to 2.9, then 2.0 |
| 2. The same policy gives the same tent | Yes. Each difference comes from the new key `cache` | 2, the first with a difference that the trial itself made | 2.9, then 2.0 to 2.6 |
| 3. What the user meets when something is wrong | Nothing is opened by mistake. Four messages fall short | 2, the second with more cases | 2.9, then 2.6 to 2.7 |
| 4. The real Claude in a tent | Works: 11 tests passed, none failed or was skipped | 1 | 3.2 before, 4.7 after |

The load is what `/proc/loadavg` said when a script or the tests began and ended.

## The four messages

None of them stops the tag. The third is the one a user is most likely to meet, by updating only one of the two files.

1. **A line of the policy that leads into a folder that cannot be entered: the path is no longer named.**
   This is worse than in `v1.1.0`:

   ```text
   v1.1.0: <project>/_tenter/policy.yaml:3: the path cannot be looked up: lstat <project>/listed/named: permission denied
   new:    <project>/_tenter/policy.yaml:3: the path cannot be looked up: Permission denied (os error 13)
   ```

   With several paths on the line, the user cannot tell which one it is.
2. **A folder that can be listed and not entered: the message does not say what to do.**
   With a closed `.env` in the folder, it is only `<project>/listed/.env: Permission denied (os error 13)`.
   It does not say that the folder around it lacks the right `x`, or that `chmod u+x` gives it back.
   The text of `v1.1.0` was as short.
3. **A `tenter-tent` of `v1.1.0` beside the new `tenter`: the message ends in a usage line of the wrong program.**

   ```text
   tenter: error: <folder>/tenter-tent, which must be from the same version as tenter, failed: usage: tenter-tent make <list>
   ```

   The cause stands there, but not that both files must be installed again.
4. **A commit while `tenter-tent` is missing: the git guard gives the raw error.**
   The agent gets `the git guard could not run git: fork/exec <folder>/tenter-tent: no such file or directory`,
   without what to do.
   The other commands say it well: `there is no such file: install it from the same version as tenter`.

## How it was run

**The old version** was a copy of the two installed files.
The build information in `tenter` says `v1.1.0`.
`tenter-tent` holds no version, so it was built again from the tag `v1.1.0`, and the two files were the same to the byte.

**The new version** was built as `README.md` says, in the working folder and not in a fresh clone.

Everything lay under `target/trial`, with a `HOME` of the trial's own, and each command got only a few variables,
with neither `TMUX` nor `CLAUDE_CONFIG_DIR` among them.
No command had a terminal.
The camps were marked in `/run/user/<number>/tenter`, beside those of the user, since tenter has no setting for that folder.
Afterwards the trial's marks and processes were gone, and the user's camp had the same daemon as before.

An update replaced both files with `install`, in the folder that `PATH` led to, while the camps ran.

In the commands below, `<folder>` is that folder, which came first in `PATH`,
and `<old>` and `<new>` are the folders with the two files of each version.
Each project was a new repository with a committed `notes.txt`, a `.env`, a copy of `tent.sh` and a folder `signals/`.

### Part 1

The script held open in a tent is the `tent.sh` under [Part 2 of the earlier trial](tenter-two-files-trial.md#part-2),
apart from its time limits.
It also ends when a file `signals/stop-<name>` is there, and then makes `made-in-<name>/.git`.
`touch signals/go-<name>-<round>` starts a round, and each command waited for the round or the tent before it.

With one camp:

```sh
install <old>/tenter-tent <folder>/tenter-tent
install <old>/tenter <folder>/tenter
tenter up
tenter run bash tent.sh A        # held open
touch signals/go-A-1
tenter list
install <new>/tenter-tent <folder>/tenter-tent
install <new>/tenter <folder>/tenter
touch signals/go-A-2
tenter run true
tenter list
tenter log
tenter show notes.txt
tenter up
touch signals/go-A-3
tenter run bash tent.sh B        # held open beside A
touch signals/go-B-1
touch signals/go-A-4
tenter list
tenter camps
tenter log
tenter show
tenter show .env
touch signals/stop-A
touch signals/go-B-2
tenter down
tenter down --yes
tenter list
tenter log
git log --oneline
git status --short
git fsck
```

With two camps, in the projects `updated`, `still-old` and `stopped`:

```sh
install <old>/tenter-tent <folder>/tenter-tent
install <old>/tenter <folder>/tenter
cd updated
tenter up
cd ../still-old
tenter up
cd ../updated
tenter run bash tent.sh A        # held open
cd ../still-old
tenter run bash tent.sh C        # held open
tenter run bash tent.sh E        # held open
touch ../updated/signals/go-A-1
touch signals/go-C-1
install <new>/tenter-tent <folder>/tenter-tent
install <new>/tenter <folder>/tenter
cd ../updated
tenter up
touch signals/go-A-2
tenter run bash tent.sh B        # held open
touch signals/go-B-1
cd ../still-old
touch signals/go-C-2
tenter run true
tenter list
tenter log
tenter show notes.txt
tenter camps
touch signals/stop-E
tenter up
touch signals/go-C-3
tenter run bash tent.sh D        # held open
touch signals/go-D-1
tenter list
tenter down --yes
cd ../updated
touch signals/go-B-2
tenter down --yes
# then, in updated and in still-old:
tenter list
tenter log
git log --oneline
git status --short
git fsck

install <old>/tenter-tent <folder>/tenter-tent
install <old>/tenter <folder>/tenter
cd ../stopped
tenter up
tenter run bash tent.sh A        # held open
touch signals/go-A-1
install <new>/tenter-tent <folder>/tenter-tent
install <new>/tenter <folder>/tenter
tenter down --yes
tenter list
tenter log
git log --oneline
git status --short
git fsck
```

### Part 2

`<home>` is the `HOME` of the trial. The project also had a link `link` to `.env`.
Before the first command, `<home>` got these, beside a `.gitconfig` with a name:

```sh
mkdir -p <home>/go/pkg/mod/x.org/one/.git <home>/.cache/go-build <home>/.nuget/packages \
  <home>/.local/share/NuGet <home>/.claude/skills/one
echo 'package one' > <home>/go/pkg/mod/x.org/one/a.go
echo '{}' > <home>/.claude/settings.json
echo '{}' > <home>/.claude.json
echo 'a skill' > <home>/.claude/skills/one/SKILL.md
# a made-up login, which no program is asked to use
echo '{"claudeAiOauth": {"accessToken": "made-up", "expiresAt": 4102444800000}}' > <home>/.claude/.credentials.json
chmod 600 <home>/.claude/.credentials.json
```

For the policy that `tenter init` writes, the project got it this way:

```sh
tenter init                      # with the old files
install <new>/tenter-tent <folder>/tenter-tent
install <new>/tenter <folder>/tenter
tenter init                      # in an empty folder, to compare the two policies
```

The second policy was that of part 1 with `packs: [claude, dotnet, git, go]`.
For the third, the policy and packs of a project in use were copied into the project.
Then, for each policy, with `<version>` as `<old>` and then as `<new>`:

```sh
install <version>/tenter-tent <folder>/tenter-tent
install <version>/tenter <folder>/tenter
rm -rf <home>/.claude/projects
tenter up --yes
tenter show
for path in notes.txt .env link _tenter/policy.yaml .git .tenter missing <home> \
  <home>/go/pkg/mod/x.org/one/a.go <home>/go/pkg/mod/x.org/one/.git <home>/.claude/.credentials.json \
  <home>/.claude/settings.json /usr/bin/curl /usr/bin/git /etc/passwd; do
  tenter show "$path"
done
tenter run bash -c 'env | sort; ls -lA ~ /etc . ; ls /usr/bin | sort; cat /etc/tenter'
tenter down --yes
```

What the two versions printed was compared with `diff`.

### Part 3

Each block started from new files and the policy of part 1.

A fault in the policy:

```sh
for fault in 's/^exclude/exlude/' 's/\[git\]/[gti]/' 's/\[example.com\]/[example,com/' \
  's/^write: \[/write: [scr, /' 's/\[curl\]/[crul]/'; do
  # the policy of part 1, changed by sed "$fault"
  tenter up
done
tenter run crul example.com
tenter show
tenter down --yes
# the policy of part 1 again
tenter up
# exlude for exclude, with the camp running
tenter up
tenter run true
tenter show
tenter show notes.txt
tenter list
tenter log
tenter camps
tenter down --yes
```

A missing `tenter-tent`, and then one of `v1.1.0`:

```sh
rm <folder>/tenter-tent          # or: install <old>/tenter-tent <folder>/tenter-tent
tenter up
tenter run true
install <new>/tenter-tent <folder>/tenter-tent
install <new>/tenter <folder>/tenter
tenter up
tenter run bash tent.sh A        # held open
rm <folder>/tenter-tent          # or: install <old>/tenter-tent <folder>/tenter-tent
tenter up
tenter run true
tenter show
tenter show notes.txt
tenter list
tenter log
tenter camps
touch signals/go-A-1
# wait for the round to end
touch signals/stop-A
tenter down --yes
```

A folder that cannot be entered:

```sh
for holds in file .env .git/HEAD _tenter/policy.yaml named; do
  for version in <old> <new>; do
    rm -rf listed
    mkdir -p "$(dirname "listed/$holds")"
    echo inside > "listed/$holds"
    # the policy of part 1; for named, with exclude: [.env, ./listed/named]
    install "$version/tenter-tent" <folder>/tenter-tent
    install "$version/tenter" <folder>/tenter
    tenter up
    chmod 444 listed
    tenter show listed
    tenter show "listed/$holds"
    tenter run bash -c 'ls -A listed; cat listed/file listed/.env listed/named; chmod 755 listed; cat listed/file listed/.env listed/named'
    chmod 444 listed
    tenter up
    chmod 755 listed
    tenter down --yes
  done
done
rm -rf listed
# the policy of part 1
for version in <old> <new>; do
  install "$version/tenter-tent" <folder>/tenter-tent
  install "$version/tenter" <folder>/tenter
  tenter up
  tenter run bash -c 'mkdir -p made/.git; chmod 444 made'
  tenter run true
  chmod 755 made
  rm -r made
  tenter run bash -c 'mkdir -p made/in/.git; chmod 444 made'
  tenter run true
  chmod 755 made
  rm -r made
  tenter down --yes
done
```

## Part 1: an update with a live tent

The policy had `write: [.]`, `exclude: [.env]`, the pack `git`, `curl` and `example.com`.
In each round, a script in the tent asked for `example.com` and for an address that is not listed, and made a commit.

| When | Network | Commit | A new tent | `tenter list`, `log`, `show` |
| --- | --- | --- | --- | --- |
| All of `v1.1.0` | Works | Works | Works | `list` works; the others were not tried |
| New files, before `tenter up` | Works | Refused, says to run `tenter up` | Refused, says to run `tenter up` | Work |
| After the new `tenter up`, in the old tent | Works | Works | | |
| After the new `tenter up`, in a new tent beside it | Works | Works | Works | Work |

In every round the address that is not listed was refused.

- **Between the new files and `tenter up`, the agent in a live tent cannot commit.**
  The refusal is right, and `docs/design/camp.md` says that `tenter up` must be run for every camp.
  What was refused can be committed after `tenter up`, in the same tent.
- **A camp that was still on `v1.1.0`** behaved like the second row while the camp beside it was updated and used.
  `tenter camps` showed both. The camp worked again after its own `tenter up`.
- **A tent of `v1.1.0` that ends under the new files** still names the `.git` that was made in it,
  both before and after `tenter up`.
- **`tenter down`** without a terminal named the live tent, stopped nothing, and said to run `tenter down --yes`,
  which ended the tents, the old and the new.
  `tenter down --yes` also stopped a camp of `v1.1.0` that was never updated.
  No daemon, tent or mark was left, and `git fsck` found no fault.

## Part 2: the same policy gives the same tent

Each policy was started with the old version and then with the new one, in the same project and `HOME`.
Compared were `tenter show`, `tenter show <path>` for 15 paths,
and what a program in the tent saw of its variables, `/etc`, `/usr/bin`, its home folder and the project.

| Policy | Differences |
| --- | --- |
| The one `tenter init` writes, which is the same in both versions | A new heading for caches in `tenter show`, with nothing under it |
| One with `claude`, `dotnet`, `git` and `go` | The caches of `go` and `dotnet` are listed, and a `.git` in the Go cache is no longer locked |
| A copy of the policy and packs of a project in use | The new heading, with nothing under it |

All of it comes from commit `2fb0a06`, which gave packs the key `cache`.
[Caches](../design/packs.md#caches) says that a `.git` there is not locked,
and the message of the commit says that this is accepted.
`tenter up` replaced the packs `go` and `dotnet` and said so, and the first `tenter run` after it printed the changed lines.

In the first run, `tenter show` of the new version also listed two folders fewer to make before the tent.
A `tenter run` of the old version had made them just before.
In the second run they were removed in between, and the difference was gone.

`HOME` held a made-up login that no program used, so `tenter show` could print the login line of the pack `claude`.

## Part 3: what the user meets when something is wrong

| What is wrong | What the new version says | Enough? |
| --- | --- | --- |
| `exlude` for `exclude` | `policy.yaml:3: unknown key exlude` | Yes |
| A pack `gti` | `policy.yaml:4: the pack gti is not shipped with tenter, and there is no .../packs/gti.yaml` | Yes |
| A `]` that is missing | `policy.yaml:6: not valid YAML: while parsing a flow sequence, expected ',' or ']'` | Yes |
| `scr` under `write` | `policy.yaml:2: scr is a bare name, which write does not take: write ./scr` | Yes |
| A program `crul` | `tenter up` says nothing. `tenter run` warns, with the line, that no folder in `PATH` has it | Yes |
| No `tenter-tent` | `tenter makes tents with ..., and there is no such file: install it from the same version as tenter` | Yes, but not for a commit: message 4 |
| `tenter-tent` of `v1.1.0` | See message 3. A commit in a live tent is refused, and says to install both files | Not quite |
| A folder that can be listed and not entered | See the next table | Not quite |

With a policy that cannot be read, such as one with `exlude`, or a wrong `tenter-tent`,
`tenter up`, `run` and `show` ended with 125 and left the running camp as it was.
`list`, `log`, `camps` and `down` worked.

The folder had the rights `0444`, lay in the project, and belonged to the user:

| What lies in the folder | `v1.1.0` | New |
| --- | --- | --- |
| An ordinary file | Makes the tent | The same |
| `.env`, closed by name | Refuses the tent, and names the file | The same: message 2 |
| `.git` or `_tenter` | Refuses the tent, and names it | The same: message 2 |
| A file that `exclude` names by its path | Refuses the tent, with the line and the path | Refuses it, with the line alone: message 1 |
| Any other folder, also an empty one | Makes the tent, and says nothing | Refuses the tent, and names the folder: message 2 |

**The last row is a change that a user can meet after the update**: a project that got a tent before is refused.
Any folder inside such a folder now stops the tent, whether or not a `.git` lies in it.
The scripts tried this with `made/in/.git`; an empty `made/in` was tried once after them, with the same result.
It was made on purpose in commit `b428380`, and it is safer.
`v1.1.0` passed over such a folder in its search, so it could not lock a `.git` that might lie there,
and an agent can give itself the right to enter. That attack was not tried.
When a tent made `made/in/.git` and gave `made` the rights `0444`, the new version also named `made/in` as the tent ended.
`v1.1.0` said nothing.
The draft of the release notes in commit `2fb0a06` tells of the change.
It should also give the way out, `chmod u+x`, and not promise that the refusal always names the folder: see message 1.

When the policy gives no tent for such a reason, `tenter up` warns and still starts the camp, in both versions.

## Part 4: the real Claude

The login had more than four hours left, read from its end time alone, and no renewal was started.
A test runner that adds `-trimpath` ran the tests. By hand they are:

```sh
go test -tags realclaude -timeout 20m ./internal/realclaude
```

## Seen on the way

The first is a fault in the wording, which does not stop the tag.
The second is as [the camp daemon](../design/camp.md#the-camp-daemon) says:
`tenter up` names the tents that keep logins from being renewed.

- **The refused commit before `tenter up` asks for more than is needed.**
  It says to install both files, run `tenter up` and start the tent again, but `tenter up` alone was enough.
- **`tenter up` warns that no login is renewed while an old tent lives**, also when neither the camp nor the tent uses one.

## Not tried

- The renewal of a login, which now runs in `tenter-tent`, and what a camp of `v1.1.0` does about one meanwhile.
- The real Claude in a tent that lives through the update.
- A request or a commit under way while `tenter up` replaces the daemon.
- An update from `v1.0.0` straight to the new version, and a step back to `v1.1.0`.
- The old `tenter` beside the new `tenter-tent`.
- A shipped pack that the user has changed.
- A person typing in an interactive shell in the tent. The commands came from scripts.
- The question of `tenter down`, answered in a terminal.
- Time and memory, which [the start time of a tent](tent-start-time-rust.md) has.

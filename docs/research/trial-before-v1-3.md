# An update from v1.2.0 and v1.1.0, tried before v1.3.0

```yaml
status:   open
outcome:  open; v1.3.0 can be tagged at the tried commit, once the draft of its release notes is corrected
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit 65bf317, tenter and tenter-tent built from the tags v1.2.0 and v1.1.0,
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0, Claude Code 2.1.358
method:   parts 1 to 4 by scripts, twice each, in throwaway projects and camps;
          the tests of internal/realclaude, once
```

**`v1.3.0` can be tagged at commit `65bf317`. Nothing in the code must be mended first.**

The new version takes over from both old ones once `tenter up` is run for each camp.
It opens the same for the same policy, and a program that calls it sees the same output and exit codes as with `v1.2.0`,
but for the changes that were meant.

**The draft of the release notes, in commit `58f9cf7`, must be corrected before it is used.**
It says that a live tent of `v1.2.0` loses its network and its git door. It keeps both.
[The release notes](#the-release-notes) has the rest.

[Five messages](#the-five-messages) fall short of telling the user what is wrong or what to do. None of them stops the tag.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. An update with a live tent, from each old version, with one camp and with several | Works. A live tent of `v1.1.0` loses its network and git door, and one of `v1.2.0` loses nothing | 2, the second with more cases | 14.9 to 14.1, then 20.7 to 19.6 |
| 2. The same policy gives the same tent as in `v1.2.0` | Yes, with no difference for three policies | 2 | 9.5 to 10.7, then 19.3 to 20.7 |
| 3. The same output and exit codes as in `v1.2.0` | Yes, but for the words of kernel errors and one warning that was taken away on purpose | 2, the second with more cases | As part 2, at the same time |
| 4. What the user meets when something is wrong | Nothing is opened by mistake. Three of the five messages are from here | 2, the second with more cases | 11.2 to 10.7, then 18.0 to 20.7 |
| 5. The real Claude in a tent | Works: 11 tests passed, none failed or was skipped | 1 | 10.7 before, 14.9 after |

The load is what `/proc/loadavg` said when the scripts or the tests began and ended.

## The five messages

1. **A `tenter-proxy` that speaks another version of the messages:
   `tenter up` stops a working camp, and does not say what to do.**

   ```text
   tenter: error: the camp has crashed, since its new daemon did not start: its helper tenter-proxy is not ready: it is of another version of tenter
   ```

   The old daemon is ended before the new one has shown that it can start, so live tents lose their network and commits.
   `tenter run` and `tenter list` then say to run `tenter up`, which fails in the same way.
   Nothing says that both files must be installed from the same version.
   With the right file back, `tenter up` starts the camp again, and the tents get their network and commits back.
   No commit so far has such a proxy, since the version of the messages is still 1.
   The trial built one from a copy of `65bf317` where that number was 2.
2. **A `tenter-proxy` from another commit, with the same version of the messages: nobody says anything.**
   Those of `3b41dbc`, `ad8f719` and `58f9cf7` were tried. The network and the commits worked with each.
   So a user who installs only the new `tenter`, beside a `tenter-proxy` that is already there, goes on with the old proxy,
   also when the new one mends a fault. `tenter --version` tells only of `tenter`.
3. **After an update from `v1.1.0`, three messages hold the words of a JSON parser.**

   ```text
   tenter: warning: <camp>/logins: expected value at line 1 column 1, so each login counts as new
   tenter: error: the settled logins cannot be read: <camp>/logins: expected value at line 1 column 1: run tenter up to look at it and settle it
   tenter: warning: tenter cannot look for new protected names, or say what to do about an error: expected value at line 1 column 1
   ```

   The first comes from the first `tenter up`, also in a camp without a login.
   The second comes from `tenter run` before that, when the policy has a login.
   The third comes when a tent of `v1.1.0` ends.
   None says that another version wrote the file,
   and the third does not say that the user must look for a new `.git` themselves.
   In the trial, such a tent had made one.
4. **`tenter up` says that a tent of `v1.1.0` has no network, and not that it cannot commit.**

   ```text
   tenter: warning: the tent of bash in <project>, which process <number> runs, was made by another version of tenter, so it has no network until you start it again
   ```

   What to do is right.
   But the agent in that tent is told, for the network and for `git add`, that someone outside must run `tenter up`,
   which does not help.
   Those words are in the files of `v1.1.0` that the tent holds, so only `tenter up` and the release notes can say better.
5. **`tenter show` of a file in a folder that cannot be entered does not give the way out.**
   It says only `<project>/listed/file: Permission denied (os error 13)`.
   The other refusals about such a folder that were met name it, and the command `chmod u+x` that gives the right back.
   `v1.2.0` said as little.

## The release notes

The draft is right about an update from `v1.1.0`. For one from `v1.2.0`, the claims in the table are wrong:

| The draft says | From `v1.1.0` | From `v1.2.0` |
| --- | --- | --- |
| `tenter up` asks about each login again | Yes | No. A login that was agreed to stays so |
| A tent that still runs has no network and no git door after `tenter up` | Yes | No. It keeps both |
| No login is renewed while such a tent lives | `tenter up` says so | `tenter up` says nothing of the kind |
| When such a tent ends, tenter cannot look for new names such as `.git` | Yes | No. It looks, and names them |

`README.md` tells everyone who had a file `tenter-tent` to start their tents again.
After `v1.2.0` that is not needed, and does no harm.
[The camp daemon](../design/camp.md#the-camp-daemon) has it right: it names `v1.1.0` and older versions.

The notes should also say:

- An agent in a tent of `v1.1.0` is told that `tenter up` must be run. What helps is to start the tent again.
- Install both files. With only the new `tenter`, `tenter up` and `tenter run` refuse, and name the missing `tenter-proxy`.

## How it was run

Each version was built with the commands of its own `README.md`, in a fresh clone at its tag or commit.

Everything lay under `target/trial`, with a `HOME` of its own for each script, and each command got only a few variables,
with neither `TMUX` nor `CLAUDE_CONFIG_DIR` among them. No command had a terminal.
The camps were marked in `/run/user/<number>/tenter`, beside those of the user, since tenter has no setting for that folder.
Afterwards the trial's marks and processes were gone, and the user's camp had the same daemon as before.

The scripts of a part ran at the same time.
In parts 2 to 4, all that used `v1.2.0` was done before anything used the new version,
so that a tent of an old version gave no warning in a camp that had nothing to do with it.
In part 1 such warnings came from the other scripts, and are left out here.

An update put the new files in the folder that `PATH` led to, while the camps ran, and left `tenter-tent` there.
Each project was a new repository with a committed `notes.txt`, a `.env`,
and the policy `write: [.]`, `exclude: [.env]`, `packs: [git]`, `commands: [curl]`, `network: [example.com]`.

The script in a tent waited for a signal file.
In each round it asked for `example.com` and for an address that is not listed, wrote a line in a file, and committed it.

## Part 1: an update with a live tent

| When | Tent of `v1.1.0` | Tent of `v1.2.0` | A new tent |
| --- | --- | --- | --- |
| New files, before `tenter up` | Network and commits work | Network and commits work | Refused, says to run `tenter up` |
| After the new `tenter up` | Neither works. The program goes on, and writes in its files | Both work | Both work |
| `tenter-tent` deleted, after `tenter up` | As before | Both work | Both work |
| The tent ends | Exit code as it should be; message 3 | Exit code as it should be; new names are named | The same |

In every round that had network, the address that is not listed was refused.

- **`tenter list`, `log`, `show` and `camps` worked** before and after `tenter up`, with tents of both versions in the list.
  `tenter log` also held what was logged by the old version.
- **`tenter up` named each live tent of `v1.1.0`** twice: that no login is renewed while it lives, and that it has no network.
  Both say to start it again. It named no tent of `v1.2.0`.
- **`tenter down`** without a terminal named the live tents, stopped nothing, and said to run `tenter down --yes`.
  That ended all tents, old and new, and the camp.
  It also stopped a camp of each old version that had never been updated.
  No daemon, tent or mark was left, and `git fsck` found no fault.
- **A second camp that was still on the old version** went on as before while the one beside it was updated and used.
  It worked with the new version after its own `tenter up`.
- **With only the new `tenter` put in**, `tenter up` and `tenter run` were refused, and named the missing `tenter-proxy`.
  The old camp went on.
- **Nothing missed `tenter-tent`** once it was deleted:
  neither `up`, `run`, a commit, `list`, `camps`, `log`, `show`, `down` nor `init`.
- **A made-up login that was agreed to with the old version** had to be agreed to again after `v1.1.0`,
  and not after `v1.2.0`.
  Until then the old daemon went on, and the live tent kept its network and commits.

The second run added the login, the update of `tenter` alone, and the deletion of `tenter-tent` while old tents lived.
What both runs tried gave the same.

## Part 2: the same policy gives the same tent

| Policy | Differences between `v1.2.0` and the new version |
| --- | --- |
| The one `tenter init` writes, which is the same in both versions | None |
| One with `claude`, `dotnet`, `git` and `go` | None |
| A copy of the policy and packs of a project in use | None |

Each policy was started with `v1.2.0` and then with the new version, in the same project and `HOME`.
Compared were `tenter show`, `tenter show <path>` for 15 paths,
and what a program in the tent saw of its variables, `/etc`, `/usr/bin`, its home folder and the project.
`HOME` held caches of Go and NuGet, a setup of Claude and a made-up login that no program used.
The shipped packs are the same files in both versions.

## Part 3: the same output and exit codes

Both versions ran the same commands in new folders with the same paths.
Compared were standard output, standard error and the exit code of each, but for times, process ids and commit ids.

| Command | When it succeeds | When it is refused |
| --- | --- | --- |
| `up` | A new camp, a started one, one that crashed, a login agreed to with `--yes` | No `_tenter`, a wrong `TENTER_CONFIG_DIR`, a misspelled key, another `path`, a camp around it, a login with nobody to ask |
| `run` | Exit codes 0, 1, 7, 125, 126, 127 and 255; ended by `TERM`, `KILL` and `SEGV`; input, 3 MB of output, a reader that ends; `--write` | No camp, a crashed camp, a misspelled key, a changed login, a program that is missing, not listed or not executable, a wrong `--write` |
| `down` | With and without tents | No camp, live tents and nobody to ask |
| `list`, `log`, `log --refused`, `show`, `show <path>` | With and without something to show, and in a crashed camp | No camp; for `log` and `show` also output that cannot be written |
| `camps --json` | Running, crashed, and no such camp | Output that cannot be written |

`up`, `run`, `down`, `list`, `log`, `show` and `camps --json` were also refused as root,
which was tried without `sudo`, as user 0 of a user namespace made with `unshare -Ur`.

**The exit codes were the same everywhere.**
A refusal gave 125 with nothing on standard output, and `run` gave the program's own code, also when that was 125.
What a program wrote came out on the stream it was written to.

These are all the differences, and each was meant:

- Kernel errors are in the words of Rust, such as `Permission denied (os error 13)` for `permission denied`.
  Output that cannot be written is told as `the output cannot be written`, where it was `write /dev/stdout`.
- `tenter run` no longer warns about a bare name under `exclude` that matches nothing, since commit `7bbdcdd`.
  `tenter show` still names it.

The second run added a name under `exclude` that matches nothing,
and `tenter show` of a file in a folder that cannot be entered.

## Part 4: what the user meets when something is wrong

| What is wrong | What the new version says | Enough? |
| --- | --- | --- |
| No `tenter-proxy` | `tenter carries the network traffic of tents with <folder>/tenter-proxy, and there is no such file: install it from the same version as tenter` | Yes |
| A `tenter-proxy` of another commit | Nothing | No: message 2 |
| A `tenter-proxy` with another version of the messages | That it is of another version | No: message 1 |
| `exlude` for `exclude` | `policy.yaml:3: unknown key exlude` | Yes |
| A pack `gti` | `policy.yaml:4: the pack gti is not shipped with tenter, and there is no .../packs/gti.yaml` | Yes |
| A `]` that is missing | `policy.yaml:6: not valid YAML: while parsing a flow sequence, expected ',' or ']'` | Yes |
| `scr` under `write` | `policy.yaml:2: scr is a bare name, which write does not take: write ./scr` | Yes |
| A program `crul` | `tenter up` says nothing. `tenter run` warns, with the line, that no folder in `PATH` has it | Yes |
| A folder that can be listed and not entered | `... the folder <project>/listed cannot be entered: give the right back with chmod u+x <project>/listed` | Yes, but for message 5 |

- **Without `tenter-proxy`**, `up` and `run` ended with 125, and a running camp went on with its network and commits.
  `show`, `list`, `log`, `camps` and `down` worked.
- **The closed folder** had the rights `0444`.
  It stopped the tent when it held `.env`, `.git`, `_tenter`, another folder, or a file that `exclude` names by its path,
  and each refusal named the path, the folder and the way out.
  A tent was made when it held only an ordinary file.
  The same words came when a tent had made such a folder itself.
  After `chmod 755` from outside, the next `tenter run` worked.

The four messages that [the trial before `v1.2.0`](trial-before-v1-2.md#the-four-messages) found wanting
no longer fall short here, where they still apply.

The second run added the `tenter-proxy` with another version of the messages, so message 1 was seen in one run.

## Part 5: the real Claude

The login had almost four hours left, read from its end time alone, and no renewal was started.
A test runner that adds `-trimpath` ran the tests. By hand they are:

```sh
go test -tags realclaude -timeout 20m ./internal/realclaude
```

## Not tried

- The renewal of a login, and what a camp of an old version does about one meanwhile.
- The real Claude in a tent that lives through the update.
- A request or a commit under way while `tenter up` replaces the daemon.
- An update from `v1.0.0` straight to the new version, and a step back to an old version.
- Deleting `tenter-tent` before `tenter up` has been run for a camp.
- An old `tenter` beside the new `tenter-proxy`.
- A shipped pack that the user has changed, through an update.
- A person typing in a terminal: an interactive shell in the tent, and the questions of `tenter up` and `tenter down`.
- A build at the tag itself, and so what `tenter --version` prints there.
  At the tried commit it prints `tenter v1.2.0-15-g65bf317`.
- Time and memory, which the message of commit `58f9cf7` has.

# An update from v1.4.0, --without and the remembered yes, tried before v1.5.0

```yaml
status:   open
outcome:  open; v1.5.0 can be tagged at the tried commit
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit e9c1bb7 (new) and from the tag v1.4.0, commit b4f486b (old),
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0; a script in place of Claude Code, and a made-up login
method:   three parts by scripts, twice each, in throwaway projects and camps
```

**`v1.5.0` can be tagged at commit `e9c1bb7`. Nothing must be mended first.**

- **The update goes well.** A live tent of `v1.4.0` keeps its network, its git door and its locks.
  New tents work even before `tenter up`.
- **`--without` does what it says**, and a name that the policy does not hold makes no tent.
- **A yes to a login lasts over a stand-in for a reboot**, until the lines change or `tenter down` is run.

[One small fault](#the-fault) was found, in a message. It opens nothing and loses no work.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. An update with a live tent | Works. The old tent loses nothing | 2, the second with more cases | 3.0 to 3.5, then 3.2 |
| 2. `tenter run --without <pack>` | Works. The refusals name the policy file | 2, the second with more cases | 3.0 to 4.3, then 3.2 to 3.0 |
| 3. The remembered yes to a login | Works. One message leaves something out | 2, the second with one more case | 3.0 to 4.3, then 3.2 |

The load is what `/proc/loadavg` said when the scripts began and ended. The three parts ran at the same time.
Below, `<project>` stands for a longer path.

## The fault

**After a reboot, `tenter down` does not say that the yes still counts.**
`tenter down` is the one way to take a yes back, but after a reboot there is no camp to stop.
It then ends with 125 and only this:

```text
tenter: error: no camp covers <project>
```

The next `tenter up` asks nothing.
[The design](../design/network.md#settling-a-login) says to run `tenter up` first and then `tenter down`, and that works.
Neither the message nor `tenter down --help` says so.

## Part 1: an update with a live tent

The policy opened the project and `example.com`, closed `.env`, and listed all five git commands.
The project held a `.vscode`.
In each round a tent asked for an open and a refused address, made a commit, and listed its own mounts of the project.
The new files were put in place with the last two commands of the `README.md`, while the old camp and its proxy ran.

| When | The tent of `v1.4.0` | A new tent |
| --- | --- | --- |
| Before the update | Network and commits work | |
| Both new files, before `tenter up` | The same | Works, also with `--without git` |
| After `tenter up` | The same | Works |
| Beside two new tents, one without `git` | The same | Works |
| After one more `tenter up` | The same | |
| Back to the files of `v1.4.0`, and `tenter up` | The same | Works |
| The new files again, and `tenter up` | Alive | Works |

The last two rows are from the second run alone.

**Before `tenter up`, `tenter run true` says nothing and ends with 0.**
So it does not name `tenter up`, and need not: the daemon of `v1.4.0` can read the lists of the new version.
The advice to run `tenter up`, which `tenter run` now adds when the old daemon cannot, is therefore not met in this update.
It was not tried here.

**The old tent keeps its locks.** Its mounts of the project were the same in every round.
In each run one `git rm` of a locked file was tried after the update, and ended with 128:

- In the first run, in the old tent:

  ```text
  tenter: error: git rm would change .vscode/settings.json, which is locked in this tent by tenter's own rule: nothing was changed
  ```

- In the second, in a new tent whose policy opened `.vscode` for writing, while the old tent lived:

  ```text
  tenter: error: git rm would change .vscode/settings.json, which is locked in another running tent by tenter's own rule: nothing was changed
  ```

**`tenter list` shows the old tent beside the new ones**, here with one that was started without `git`:

```text
PROGRAM  FOLDER  STARTED              PROCESS  WITHOUT
bash     shop    2026-12-30 16:12:32  674415   -
bash     shop    2026-12-30 16:12:34  676244   -
bash     shop    2026-12-30 16:12:34  676386   git
```

**`tenter down` ends all of it.** It named the three tents and asked.
Without a terminal it refused, and said to use `--yes`. `n` stopped nothing.
After `y` the tents and the camp were gone, no process of the run was left, and `git fsck` found no fault.

## Part 2: --without

The policy named the packs `claude`, `go` and `git`, listed `add`, `commit` and `rm` under `git`,
and opened `curl` and `example.com` itself.
The program `claude` was a script that only prints, and the login file was made up.
No request reached the address of the login: the tents without `claude` asked for it, and the proxy refused.

| Started with | The tent lacks | It still holds |
| --- | --- | --- |
| No option | Nothing | `claude` with a false login and its address, `jq`, `go`, `git` |
| `--without claude` | `claude`, `jq` and the other programs of the pack, `~/.claude`, the ready-made files, the address and the login | `go`, `git` with its three commands, `curl` |
| `--without go` | `go`, its caches and its two addresses | `claude`, `git` |
| `--without git` | Nothing | All, `git` and commits too, since the pack `claude` brings `git` |
| `--without claude --without git` | What `claude` brings, and `git` | `go`, `curl` |
| `--without claude --without go` | What both bring | `git`, `curl` |

- **`tenter show --without` agreed with the tent each time.**
  It leaves out the pack, its addresses, its login and its places, and names the pack `git` for what `claude` brought before.
  With `--without git` the one line that goes is that of the pack.
- **The next tent without the option has all of it again**, and prints nothing about changed lines.
- **A build works without `claude`.**
  `go get` fetched a module and the two that it needs, and `go build`, the built program, `go test`, `go vet` and `go run` worked.
- **`--without claude` also works while the login of `claude` is not settled**, when an ordinary `tenter run` is refused.
- **Together with `--write ./docs`** the tent could write in `docs` alone.

These were refused with the exit code 125, by `tenter run` and `tenter show` with the same reason:

```text
tenter: error: --without default cannot be used: that pack is in every tent
tenter: error: --without claud cannot be used: <project>/_tenter/policy.yaml names no such pack
tenter: error: --without needs a pack, as in tenter run --without claude bash
```

- The second also came for `Claude`, for `claude,go`, for `jq`, which is a program and no pack,
  and for the misspelt one of two names.
- It came for `git` too when the policy named only `claude`, though such a tent holds `git`.
  The message does not say that `claude` brings it.
- The third came when the name was empty or missing. `tenter show` has its own example there.

**What only the left-out pack closes is open**, as [the design](../design/camp.md#fewer-packs-for-one-run) says.
With `read: [~/.claude]` in the policy, `tenter run` was refused, since the line opens the login file.
With `--without claude` it started, and the program could read the made-up key.
With the login file under `exclude` in the policy, it could not.
That line does not help a tent with the pack:
the refusal says that no tent may hold the login file, also when another line closes it.

## Part 3: the remembered yes

The policy named the pack `claude`, with a made-up login file.
A reboot was played by removing the camp's folder in the runtime folder, after which the daemon ended by itself.
Except where it says otherwise, `tenter up` had no terminal.
There it ends with 3 when it must ask, and starts nothing.

| Step | `tenter up` |
| --- | --- |
| A new project | Asks: 3 |
| In a terminal, `n` and then `y` | Settles nothing, and then starts the camp |
| After a reboot | Asks nothing, starts the camp, and `tenter run` works |
| One more request under `allow` in the pack | Asks, and says that the login is changed: 3 |
| The same after a reboot | Asks: 3 |
| The lines as they were before | Asks nothing |
| After `tenter down` | Asks, and says that the login is new: 3 |
| After a yes, a reboot, `tenter up` and `tenter down` | Asks: 3 |

The made-up key was in none of the files that tenter kept.

**A camp that had its yes under `v1.4.0`:**

| What happens | `tenter up` of the new version |
| --- | --- |
| The new files, and `tenter up` while the camp runs | Asks nothing. The yes then lasts over a reboot |
| A reboot before the first `tenter up` of the new version | Asks once more: 3 |

A live tent with the login went on through the update, but sent no request with it.

**A `tenter down` of `v1.4.0` does not take back a yes that the new version has kept.**
After a yes to the new version, the files of `v1.4.0`, `tenter up` and `tenter down`,
the new version asked nothing. `v1.4.0` knows nothing of the kept yes.

## What the release notes must tell

- **Install both files, `tenter` and `tenter-proxy`, and then run `tenter up` for each camp.** `tenter camps` lists them.
  Until then new tents work, but with the daemon and the proxy of `v1.4.0`, and nothing reminds the user.
- **Tents of `v1.4.0` that still run keep their network, their git door and their locks.**
- **A yes to a login now lasts over a reboot**, until its lines change or `tenter down` is run.
  - A yes given under `v1.4.0` counts too, when `tenter up` of the new version is run before the next reboot.
    Otherwise it asks once more.
  - `tenter down` takes the yes back. After a reboot, run `tenter up` first.
  - The new folder `~/.tenter` holds checksums of what was agreed to, and no login.
- **`tenter run --without <pack>` and `tenter show --without <pack>` are new.**
  - The name must stand under `packs` in the policy. Give the option once for each pack.
  - What another pack brings stays: `--without git` leaves `git` and commits in a tent that has the pack `claude`.
  - What only the left-out pack closes is open. A policy that opens the folder of a login must list the login file
    under `exclude`, or the program can read the real login.
    Such a policy makes tents only with the pack left out:
    with the pack, `tenter run` refuses the line that opens the folder, also when `exclude` closes the file.
- **`tenter list` has a new last column, `WITHOUT`**, which a script that reads the output may meet.
- **Going back to `v1.4.0` works with live tents**, with its files and `tenter up`.
  Run `tenter down` with the new version first when the yes is to be taken back, since `v1.4.0` does not do that.

## How it was run

Each version was built with the commands of its own `README.md`, in a fresh clone at its tag or commit.
Everything lay under `target/trial`, with a `HOME` and a folder of programs for each run.
Each command got only a few variables, with `TMUX` not among them.
Questions were answered in a terminal that a small Go program made for each command.
The camps were marked in the runtime folder of the user, since tenter has no setting for that folder.
Afterwards the marks and processes of the trial were gone.

## Not tried

- A real reboot or logout, and a camp in the home folder itself.
- Claude Code itself, a real login, a request with a login, and the renewal of one.
- A `tenter run` that the old daemon refuses, with the advice to run `tenter up`.
- Only one of the two new files, and a git command under way while `tenter up` replaces the daemon.
- Attacks on the locks beyond the one `git rm` in each run, and on the kept yes.
  The closed `.env` was not read: that it stayed closed is told only by the mounts.
- `--without` with a pack of the user's own, with `dotnet`, and with a socket.
- The completion of `--without` in a shell.
- An update from `v1.3.0` or older.
- A build at the tag itself. At the tried commit, `tenter --version` prints `tenter v1.4.0-3-ge9c1bb7`.
- Time and memory.

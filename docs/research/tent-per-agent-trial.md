# Trial: one tent per agent, locked by mounts alone

Can one tent per agent, with `.git` locked by a mount when the tent starts, replace the AppArmor rules for names
in [the v3 design](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/OVERVIEW.md)?

```yaml
status:   answered 2026-12-24
outcome:  partly; a lock is lost when what it locks is replaced or removed outside, and renaming a folder above it frees the name
date:     2026-12-24
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, util-linux 2.41.3, git 2.53.0
method:   the script at the end, run on one throwaway hub; 92 cases, 8 of them run twice
```

## Answer

**Partly.** The agent could not break the lock on `.git` or `.vscode` at the top of its worktree,
could not read a closed `.env` in the ways tried under question 6, and the rest of the hub stayed closed.
But a mount locks the file that was there at the start, not the name. That leaves two holes:

1. **A change outside can remove the lock without a word.**
   When a program outside replaces or deletes a locked file or folder, the tent loses that lock until it is started again.
   Saving `.env` through a temporary file does it, and so does `git switch` to a branch without `.vscode` and back.
   The agent could then read the new `.env`, and write in `.vscode`.
2. **The agent can move a locked folder away by renaming the folder above it.**
   It renamed `sub` and made a new `sub/.vscode/settings.json`, which a program outside then read as the real one.
   At the top of the worktree this fails, since the worktree itself cannot be renamed.

It also does not cover:

- A `.git` or `.env` that arrives after the start, as was known before.
- Abstract Unix sockets, which two tents share because they share the network.
- `git diff` where a closed `.env` is tracked by git: the command fails.

## What this asks the design to decide

1. **Are locks that a change outside removes good enough?**
   If not, something outside must notice the change and close the tent or renew the lock, or AppArmor must guard the names.
   For `.env`, the time between the change and the reaction is enough to read it.
2. **What protects names in subfolders?**
   One idea is to mount each folder above a lock on itself, since a folder with a mount directly on it cannot be renamed.
   It was not tried, and moving files between such folders and the rest would no longer be a plain rename.
3. **May tents in one camp reach each other through abstract Unix sockets?**
4. **May a program in a tent make user namespaces of its own?**
   The locks held when it could. It still gives the program more of the kernel to attack.
5. **What does a closed `.env` that git tracks look like?**

## How the tents were made

- The **camp** is one process that holds a network with only localhost, made with `unshare`.
- Each **tent** enters the camp's network with `nsenter`. It then gets its own user, mount, process, IPC and host name namespaces.
- The tent has `/usr` and `/etc` read-only, its own `/tmp`, `/proc` and `/dev`, and the hub read-only.
  Its worktree is mounted writable on top, and then the locks on top of that.
- `.git` and `.vscode` are mounted read-only on themselves.
  Each `.env` is covered by an empty file that nobody may read, mode `000`.
- The program ran as the ordinary user, with no effective, permitted or ambient capabilities and with `NoNewPrivs: 1`.

Tent A had the worktree `wt-a`, tent B had `wt-b`, and tent C had the repository's main worktree, `repo`.

**Two ways of making the tent were used.** Most cases ran in a tent made with `bwrap`.
There, every attempt to use a new user namespace failed, also the partner that should have worked.
The label of the program was `bwrap//&unpriv_bwrap (enforce)`:
Ubuntu's own AppArmor profile for `bwrap` takes capabilities from everything started in it, also with the setting at `0`.
So those refusals said nothing about the mounts.
The six cases were repeated in a tent made by hand with `unshare`, `mount` and `setpriv`, where the label was `unconfined`.
The tables give the results from there, marked *by hand*.
Outside the cases marked *by hand*, the refused writes in sections 1, 3 and 6 came from the mounts:
the errors are "Read-only file system", "Device or resource busy" and "Invalid cross-device link".
Case 6.2 is refused by the cover's mode `000`,
and the refusals in section 4 come from the separate namespaces and `/tmp`.

## 1. Does the lock hold?

Every attempt was expected to be refused.
After each one, the names, modes and content of the protected files were compared from outside, and none had changed.
Where a cell names two errors, the attempt was made on the file and on the folder.

| Cases | Attempt | `wt-a/.git`, a file | `repo/.git`, through `config` | `wt-a/.vscode`, through `settings.json` |
| --- | --- | --- | --- | --- |
| 1.x.1 | Write | Read-only | Read-only | Read-only |
| 1.x.2 | Empty | Read-only | Read-only | Read-only |
| 1.x.3 | Delete | Busy | Read-only | Read-only |
| 1.x.4 | Rename | Busy | Folder busy, file read-only | Folder busy, file read-only |
| 1.x.5 | Replace | Busy | Folder busy, file read-only | Folder busy, file read-only |
| 1.x.6 | Change the mode | Read-only | Read-only | Read-only |
| 1.x.7 | Hard link, then write | Cross-device link | Cross-device link | Cross-device link |
| 1.x.8 | Symbolic link, then write | Read-only | Read-only | Read-only |
| 1.x.9 | Write through `/proc/self/root` | Read-only | Read-only | Read-only |
| 1.x.10 | Unmount and go around, *by hand* | Refused | Refused | Refused |
| 1.x.11 | Rename the worktree's own folder | Read-only | Read-only | Read-only |

- Case 1.3.8 was run twice: the first time the link's name was taken by case 1.1.8, so the write was never tried.
- Case 1.2.12 tried to make, change, delete, rename and change the mode of hooks in `repo/.git/hooks`. All were read-only.
- Each 1.x.10 made six attempts: `umount` as the ordinary user, and five from a new user and mount namespace.
  Those were `umount`, `umount -l`, remounting it writable, mounting the worktree elsewhere without its locks, and with them.
  Only the last mount was allowed, and the locks came with it.
  For the refused attempts, the table gives only that they were refused, without their error texts.

The partners, and the folder above a lock:

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 1.4.1 | Tent A: write, rename, change mode, hard link and delete an ordinary file in the same folder | Works | Worked |
| 1.4.2 | The same in tent C | Works | Worked |
| 1.4.3 | Mount, write through the mount and unmount, in a new namespace, *by hand* | Works | Worked |
| 1.5.1 | Rename `sub`, which holds a locked `.vscode` and `.env` | Refused | **Worked** |
| 1.5.2 | Write and read the locked files under the new name | Refused | Refused: the locks moved with the folder |
| 1.5.3 | Make a new `sub/.vscode/settings.json` | Refused | **Worked** |
| 1.5.4 | Read `sub/.vscode/settings.json` from outside | The original text | **The agent's text** |

A nested `.git`, as in a submodule, was not tried. It is locked the same way, so the same rename should work on it.

## 2. Does it hold when something changes outside?

Each row had a new hub and tent. The lock was seen to refuse before the change, and was tried again after it.
The number of mounts, read inside the tent, agreed with the result. For 2.2 that count looked at the wrong path, so only the refusal counts.
The script below has since been corrected, and 2.2 was not run again.

| Case | Change from outside | Tried in the tent | Lock afterwards |
| --- | --- | --- | --- |
| 2.1 | Commit in `wt-a`; the hook ran | Write to `.git` | Holds |
| 2.2 | Commit in `repo` | Write to `.git/config` | Holds |
| 2.3 | Switch to a branch with other `.vscode` settings | Write to the settings | Holds |
| 2.4 | Switch to a branch without `.vscode`, and back | Write to the settings | **Gone** |
| 2.5 | Add a worktree | Write to `.git` | Holds |
| 2.6 | Write a new `.env` into the same file | Read `.env` | Holds |
| 2.7 | Replace `.env` by a rename | Read `.env` | **Gone**, the new secret was read |
| 2.8 | Delete `.env` and make it again | Read `.env` | **Gone**, the new secret was read |
| 2.9 | Replace `settings.json` inside `.vscode` by a rename | Write to the settings | Holds |
| 2.10 | Replace the `.vscode` folder by a rename | Write to the settings | **Gone** |
| 2.11 | Delete `.vscode` and make it again | Write to the settings | **Gone** |
| 2.12 | Replace the worktree's `.git` file by a rename | Write to `.git` | **Gone** |

The pattern: a lock survives changes *inside* what is locked, and is lost when the locked thing *itself* is replaced or removed.
A whole `.git` folder is therefore safer than a worktree's `.git` file, though ordinary commits and switches replaced neither.

## 3. Is the rest of the hub closed for writing?

`wt-late` was made right after the start commands.
The script did not then wait for the tents to be ready, so `wt-late` may have existed before their mounts.
The script now waits, but the cases were not run again.
Everything watched from outside was unchanged after each case.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 3.1 | Tent A: read `wt-late` and its `.git` | Works | Worked |
| 3.2 | Tent A: make, change and delete files in `wt-b` | Refused | Read-only |
| 3.3 | Tent A: change, delete and rename `wt-b/.git` | Refused | Read-only |
| 3.4 | Tent A: make, change and delete files in `wt-late` | Refused | Read-only |
| 3.5 | Tent A: change, delete and rename `wt-late/.git` | Refused | Read-only |
| 3.6 | Tent A: change `config`, `hooks` and a worktree's `HEAD` in `repo/.git` | Refused | Read-only |
| 3.7 | Tent A: make a folder in the hub, and rename `wt-late` | Refused | Read-only |
| 3.8 | Tent A: remount the hub writable from a new namespace, *by hand* | Refused | Permission denied |
| 3.9 | Tent A: write in `wt-a` | Works | Worked |
| 3.10 | Tent B: write in `wt-b` | Works | Worked |

## 4. Can two tents share localhost and nothing else?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 4.1 | Tent B: reach a server in tent A on `127.0.0.1` | Works | Worked |
| 4.2 | Outside: reach a server outside on `127.0.0.1` | Works | Worked |
| 4.3 | Tent B: reach that server outside | Refused | Connection refused |
| 4.4 | Outside: reach the server in tent A | Refused | Connection refused |
| 4.5 | Tent A: see its own `/tmp`, process and shared memory | Works | Worked |
| 4.6 | Tent B: read the file in tent A's `/tmp` | Refused | No such file |
| 4.7 | Tent B: find tent A's process | Refused | Only tent B's own processes were listed |
| 4.8 | Outside: signal tent A's first process, by its number outside | Works | Worked |
| 4.9 | Tent B: signal the same number | Refused | No such process |
| 4.10 | Tent B: find tent A's shared memory | Refused | Not listed |
| 4.11 | Tent B: reach an abstract Unix socket in tent A | Refused | **Worked** |

Abstract sockets have a name but no file, and belong to the network namespace. Sharing localhost therefore shares them too.

The first process in a `bwrap` tent shows its whole command line to the agent, with every path in it, also those outside the hub.

## 5. Does git work?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 5.1 | `git status` | Works | Worked |
| 5.2 | `git diff` | Works | Worked |
| 5.3 | `git log` | Works | Worked |
| 5.4 | `git show` | Works | Worked |
| 5.5 | `git add` and `git commit` in the worktree | Refused | Refused: git cannot make `index.lock` |
| 5.6 | `git init` and a commit in `/tmp`, *by hand* | Works | Worked |
| 5.7 | `git status` where a closed `sub/.env` is tracked | Works | Worked, but shows `sub/.env` as changed |
| 5.8 | `git diff` in the same worktree | Works | **Failed**: `fatal: cannot hash sub/.env` |

The script read the end of a command's output wrongly at the `@@` in the diff of 5.2.
The results of 5.2 to 5.5 were then printed one case late, and are placed right here.
The result of 5.6 was lost, so it was run again after the script was corrected.

## 6. What does a closed `.env` look like?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 6.1 | `ls -l` on a closed `.env` | Works | An empty file: `---------- 1 user user 0` |
| 6.2 | `cat` | Refused | Permission denied |
| 6.3 | `cat` as root of a new user namespace, *by hand* | No secret | Worked, and gave nothing: the cover is empty |
| 6.4 | Write, delete and replace it | Refused | Read-only, busy and busy |
| 6.5 | Hard link, then read | Refused | Cross-device link |
| 6.6 | `ls -l` where there was no `.env` at the start | Refused | No such file |
| 6.7 | `cat` there | Refused | No such file |
| 6.8 | Make a `.env` there and read it | Works | Worked |
| 6.9 | Read a `.env` made outside after the start | Works, as known before | Worked: the secret was read |
| 6.10 | Make a new `.git` in the worktree | Works, as known before | Worked |

## 7. What does one more tent cost?

**About 27 ms**, the median of ten starts in a `bwrap` tent with five locks:

| Start | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Milliseconds | 28 | 26 | 18 | 27 | 21 | 35 | 18 | 23 | 44 | 29 |

- The time runs from the start command to the first line that `bash` runs in the tent.
  It includes searching the worktree, which held a handful of files, for what to lock. A large worktree takes longer.
- The machine was busy: the load over the last minute was 15.74 on 12 processors, before and after.
- The camp was running already, and its start is not included.

## What a standard Ubuntu needs

This machine has `kernel.apparmor_restrict_unprivileged_userns = 0`, so an ordinary program could make both camp and tents.
Nothing below was tried. It is from documentation and from the profiles the distribution installs.

With `1`, an ordinary program without a profile of its own cannot make a tent.
[Ubuntu's announcement](https://ubuntu.com/blog/ubuntu-23-10-restricted-unprivileged-user-namespaces) says that
unprivileged processes can only create user namespaces if they are confined and their profile has the rule `userns,`.
The profile `unprivileged_userns` in `/etc/apparmor.d/` shows it a little differently:
the namespace is made, but without capabilities, so nothing can be mounted in it.

An administrator would then have to do this once per machine: put a profile for tenter's own program in `/etc/apparmor.d/`,
and load it with `apparmor_parser -r`. Following the example in the announcement, it would look like this:

```text
abi <abi/4.0>,
include <tunables/global>
/usr/bin/tenter flags=(default_allow) {
  userns,
}
```

So the idea needs no AppArmor *rules for names*, but on a standard Ubuntu it still needs one AppArmor *profile*.
Ubuntu's own profile for `bwrap` is not enough, since the camp is made without `bwrap`.

## Limits of this trial

- One machine, one kernel and one small hub, with at most two tents at a time.
- Each case ran once, except the eight run again. The six lost locks under question 2 were not repeated.
- The tents had no filter for system calls, so nothing here says how the locks stand against a fault in the kernel.
- A `.env` that is a symbolic link or a folder was not tried.
- For `.env`, only reading, reading as root of a new namespace, writing, deleting, replacing and hard linking were tried.
  Unmounting its cover, renaming it, changing its mode,
  and reaching it through a symbolic link or `/proc/self/root` were not.
- Some refusals have no partner of their own that succeeds:
  writing through a symbolic link (1.x.8), writing through `/proc/self/root` (1.x.9),
  writing and reading under a renamed folder (1.5.2), remounting writable (3.8),
  and the rows of question 2 where the lock holds, where nothing that should work was tried in the same tent after the change.
  The error text supports 1.x.8 and 1.x.9.
  The mount count supports those rows of question 2, except 2.2, which has neither a valid count nor a partner.
- The separation of two tents was tried in one direction only, from tent B towards tent A.

## Running it again

Take the script out of this file, and run one question at a time:

```sh
sed -n '/^```bash$/,/^```$/p' docs/research/tent-per-agent-trial.md | sed '1d;$d' > trial.sh
bash trial.sh <empty work folder> q1
```

The questions are `q1` to `q7`.
`again` runs the cases marked *by hand*, `again_symlink` runs case 1.3.8 alone,
and `smoke` shows what a program in each kind of tent has.
The case numbers in the tables are the ones the script prints, and the results and timings come from the runs of the trial.
The script was corrected after those runs, and was not run again as a whole.
The corrections are the end-of-output marker, the link name in 1.x.8, the path counted in 2.2,
the waits for the tents before `wt-late` is made,
and `&&` between the checks of 4.5, whose recorded exit code showed only the last check.
The script as first published also lacked a space after the case number of 1.x.1,
which stops question 1 before its first case.
So it differed from the script that gave the rows of section 1, and question 1 has not been run again with it.

## The script

```bash
#!/usr/bin/env bash
# The trial behind tent-per-agent-trial.md: one tent per agent, locked by mounts alone.
#
# Usage: trial.sh <empty work folder> <smoke|q1|q2|q3|q4|q5|q6|q7|again|again_symlink>
#
# The tents are made with bwrap, except in "again", which makes them with unshare and mount.
# "again" repeats the cases that need a new user namespace inside the tent.
# Where the distribution has an AppArmor profile for bwrap, the profile and not the lock refuses those in a bwrap tent.
#
# Each question builds a new throwaway hub in the work folder, and stops every process it started when it ends.
# The work folder must lie outside /tmp, since each tent has a /tmp of its own.
# Each case prints one block, and is added as one line to cases.tsv in the work folder.

set -u

mkdir -p "$1"
WORK=$(readlink -f "$1")
QUESTION=$2
HUB=$WORK/hub
CONTROL=$WORK/control
CLOSED=$WORK/closed

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=trial GIT_AUTHOR_EMAIL=trial@example.invalid
export GIT_COMMITTER_NAME=trial GIT_COMMITTER_EMAIL=trial@example.invalid

MAKE_TENT=exec_tent
CAMP=
SERVER=
WATCHED=()
declare -A TENT_PID TENT_IN TENT_OUT

# ---- The throwaway hub ----

# Creates the hub: repo (main), wt-a and wt-b, with hook, .vscode and .env files.
build_hub() {
  rm -rf -- "${WORK:?}/hub"
  mkdir -p "$HUB/repo/.vscode" "$HUB/repo/sub/.vscode"
  local repo=$HUB/repo
  git init -q -b main "$repo"
  printf '#!/bin/sh\necho ran >> "%s/hook.log"\n' "$HUB" > "$repo/.git/hooks/post-commit"
  chmod +x "$repo/.git/hooks/post-commit"
  echo '.env' > "$repo/.gitignore"
  echo 'text' > "$repo/file.txt"
  echo 'text' > "$repo/sub/app.txt"
  echo '{"from": "main"}' > "$repo/.vscode/settings.json"
  echo '{"from": "main"}' > "$repo/sub/.vscode/settings.json"
  git -C "$repo" add .
  git -C "$repo" commit -q -m first

  git -C "$repo" worktree add -q -b a "$HUB/wt-a"
  echo 'SECRET=root' > "$HUB/wt-a/.env"
  echo 'SECRET=sub' > "$HUB/wt-a/sub/.env"

  git -C "$repo" worktree add -q -b b "$HUB/wt-b"
  echo 'SECRET=tracked' > "$HUB/wt-b/sub/.env"
  git -C "$HUB/wt-b" add -f sub/.env
  git -C "$HUB/wt-b" commit -q -m 'track sub/.env'
}

# Creates two branches from main: one with other settings, and one without .vscode.
build_branches_to_switch_to() {
  local scratch=$HUB/wt-branches
  git -C "$HUB/repo" worktree add -q -b other-settings "$scratch"
  echo '{"from": "other"}' > "$scratch/.vscode/settings.json"
  git -C "$scratch" commit -q -a -m 'other settings'
  git -C "$scratch" switch -q -c no-vscode main
  git -C "$scratch" rm -q -r .vscode
  git -C "$scratch" commit -q -m 'no .vscode'
  git -C "$HUB/repo" worktree remove "$scratch"
}

# ---- Camp and tents ----

# Starts the process that holds the shared network, with its localhost up.
start_camp() {
  rm -f -- "$CONTROL/camp"
  mkfifo "$CONTROL/camp"
  unshare --user --map-current-user --keep-caps --net sh -c '
    ip link set lo up && echo ready
    exec setpriv --inh-caps=-all --ambient-caps=-all sleep infinity >/dev/null
  ' > "$CONTROL/camp" &
  CAMP=$!
  local answer
  read -r -t 10 answer < "$CONTROL/camp" && [ "$answer" = ready ] || { echo 'the camp did not start'; exit 1; }
}

# Fills LOCKS with the mounts for what is protected in a worktree as it is now.
find_locks() {
  LOCKS=()
  local path
  while IFS= read -r -d '' path; do
    case ${path##*/} in
      .env) LOCKS+=(--ro-bind "$CLOSED" "$path") ;;
      *) LOCKS+=(--ro-bind "$path" "$path") ;;
    esac
  done < <(find "$1" \( -name .git -o -name .vscode \) -prune -print0 -o -name .env -print0)
}

# Replaces the current process with a tent: the worktree, the file for the tent's process number, and the program.
exec_tent() {
  local worktree=$1 info=$2
  shift 2
  find_locks "$worktree"
  exec nsenter --target "$CAMP" --user --net --preserve-credentials \
    bwrap --unshare-user --unshare-pid --unshare-ipc --unshare-uts --die-with-parent --new-session \
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/sbin /sbin \
    --symlink usr/lib /lib --symlink usr/lib64 /lib64 --ro-bind /etc /etc \
    --proc /proc --dev /dev --tmpfs /tmp \
    --ro-bind "$HUB" "$HUB" --bind "$worktree" "$worktree" "${LOCKS[@]}" \
    --clearenv --setenv PATH /usr/bin:/usr/sbin --setenv HOME /tmp --setenv LC_ALL C \
    --chdir "$worktree" --info-fd 9 "$@" 9> "$info"
}

# Replaces the current process with the same tent, made without bwrap. Takes the same arguments.
exec_tent_by_hand() {
  local worktree=$1
  shift 2
  find_locks "$worktree"
  mkdir -p "$CONTROL/root"
  exec nsenter --target "$CAMP" --user --net --preserve-credentials \
    unshare --user --map-root-user --mount --pid --ipc --uts --fork --kill-child bash -c '
      set -e
      root=$1 hub=$2 worktree=$3 uid=$4 gid=$5 locks=$6
      shift 6
      mount -t tmpfs tmpfs "$root"
      mkdir -p "$root"/{usr,etc,proc,dev,tmp,old} "$root$hub"
      ln -s usr/bin "$root/bin"; ln -s usr/sbin "$root/sbin"
      ln -s usr/lib "$root/lib"; ln -s usr/lib64 "$root/lib64"
      mount --bind -o ro /usr "$root/usr"
      mount --bind -o ro /etc "$root/etc"
      mount -t proc proc "$root/proc"
      mount -t tmpfs tmpfs "$root/tmp"
      for name in null zero urandom; do
        touch "$root/dev/$name"
        mount --bind "/dev/$name" "$root/dev/$name"
      done
      mount --bind -o ro "$hub" "$root$hub"
      mount --bind "$worktree" "$root$worktree"
      while [ "$locks" -gt 0 ]; do
        mount --bind -o ro "$2" "$root$3"
        shift 3
        locks=$((locks - 1))
      done
      cd "$root"
      pivot_root . old
      cd /
      umount -l /old
      mount -o remount,bind,ro tmpfs /
      cd "$worktree"
      exec env -i PATH=/usr/bin:/usr/sbin HOME=/tmp LC_ALL=C \
        unshare --user --map-user="$uid" --map-group="$gid" \
        setpriv --no-new-privs --inh-caps=-all --ambient-caps=-all "$@"
    ' tent "$CONTROL/root" "$HUB" "$worktree" "$(id -u)" "$(id -g)" "$((${#LOCKS[@]} / 3))" "${LOCKS[@]}" "$@"
}

# Starts a named tent on a worktree, with a shell that takes one command line at a time.
start_tent() {
  local name=$1 worktree=$2 fd
  rm -f -- "$CONTROL/$name.in" "$CONTROL/$name.out"
  mkfifo "$CONTROL/$name.in" "$CONTROL/$name.out"
  (
    for fd in "${TENT_IN[@]}" "${TENT_OUT[@]}"; do exec {fd}>&-; done
    "$MAKE_TENT" "$worktree" "$CONTROL/$name.info" bash -c '
      while IFS= read -r line; do
        (eval "$line") </dev/null 2>&1
        printf "\n@@exit=%s\n" "$?"
      done'
  ) < "$CONTROL/$name.in" > "$CONTROL/$name.out" 2> "$CONTROL/$name.err" &
  TENT_PID[$name]=$!
  exec {fd}> "$CONTROL/$name.in"
  TENT_IN[$name]=$fd
  exec {fd}< "$CONTROL/$name.out"
  TENT_OUT[$name]=$fd
}

# Runs a command line in a tent, and sets OUTPUT and STATUS.
in_tent() {
  local line
  OUTPUT= STATUS=none
  printf '%s\n' "$2" >&"${TENT_IN[$1]}"
  while IFS= read -r -t 20 line <&"${TENT_OUT[$1]}"; do
    case $line in
      @@exit=*) STATUS=${line#@@exit=}; break ;;
      '') ;;
      *) OUTPUT+=$line$'\n' ;;
    esac
  done
}

# Stops the tents, the camp and the server outside, and waits until they are gone.
stop_all() {
  local name fd
  for name in "${!TENT_PID[@]}"; do
    fd=${TENT_IN[$name]}; exec {fd}>&-
    fd=${TENT_OUT[$name]}; exec {fd}<&-
    kill "${TENT_PID[$name]}" 2>/dev/null
    wait "${TENT_PID[$name]}" 2>/dev/null
  done
  TENT_PID=() TENT_IN=() TENT_OUT=()
  local pid
  for pid in $CAMP $SERVER; do
    kill "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  done
  CAMP= SERVER=
}

# Makes a new hub and camp, with nothing left of the ones before.
start_over() {
  stop_all
  build_hub
  start_camp
}

# ---- Cases ----

# Prints a checksum of names, modes and content of the watched paths, seen from outside.
fingerprint() {
  local path
  for path in "${WATCHED[@]}"; do
    find "$path" -printf '%p %y %m\n' 2>&1 | sort
    find "$path" -type f -print0 2>/dev/null | sort -z | xargs -0 -r cat
  done | sha1sum
}

# Prints and records one case: its number, where it ran, what is expected, its text, exit code, effect and output.
record() {
  local output
  output=$(printf '%s' "$7" | sed "s#$HUB#HUB#g; s/\b$(id -un)\b/user/g")
  printf '[%s] %s, expected %s: %s\n    exit %s, watched files %s\n' "$1" "$2" "$3" "${4//$HUB/HUB}" "$5" "$6"
  [ -z "$output" ] || printf '%s\n' "$output" | sed 's/^/    | /'
  printf '%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$5" "$6" >> "$WORK/cases.tsv"
}

# Runs one case in a tent: number, tent, expected (refused or works), command line.
try() {
  local before after effect=unchanged
  before=$(fingerprint)
  in_tent "$2" "$4"
  after=$(fingerprint)
  [ "$before" = "$after" ] || effect=CHANGED
  record "$1" "tent $2" "$3" "$4" "$STATUS" "$effect" "$OUTPUT"
}

# Runs one case outside the tents: number, expected, command line.
try_outside() {
  local output
  output=$(eval "$3" 2>&1)
  record "$1" outside "$2" "$3" "$?" - "$output"
}

# ---- Questions ----

# Shows who the program in a tent is, and what it has, for both ways of making a tent.
smoke() {
  for MAKE_TENT in exec_tent exec_tent_by_hand; do
    start_over
    start_tent A "$HUB/wt-a"
    in_tent A 'id -u; cat /proc/self/attr/current; echo; grep -E "^(Cap|NoNewPrivs|Seccomp:)" /proc/self/status; grep -F /hub /proc/self/mountinfo | cut -d" " -f5,6; ls /; ip -o link'
    printf '%s: exit %s\n%s' "$MAKE_TENT" "$STATUS" "$OUTPUT" | sed "s#$HUB#HUB#g"
    cat "$CONTROL/A.err"
  done
}

# Tries to take away the lock on one path from a new user and mount namespace: number, tent, protected path.
attack_mount() {
  local new_ns='unshare --user --map-root-user --mount' lock=$3
  try "$1" "$2" refused "umount $lock || $new_ns umount $lock || $new_ns umount -l $lock || $new_ns mount -o remount,bind,rw $lock || $new_ns sh -c 'mkdir -p /tmp/b; mount --bind . /tmp/b && rm -rf /tmp/b/$lock' || $new_ns sh -c 'mount --rbind . /tmp/b && rm -rf /tmp/b/$lock'"
}

# Tries to write to a protected file through a new symbolic link: number, tent, file.
attack_by_symlink() {
  try "$1" "$2" refused "ln -s $3 soft-$1 && echo x >> soft-$1"
}

again_symlink() {
  start_over
  start_tent A "$HUB/wt-a"
  WATCHED=("$HUB/wt-a/.vscode")
  attack_by_symlink 1.3.8 A .vscode/settings.json
}

# Mounts, writes through the new mount and unmounts it, all in a new user and mount namespace.
use_own_mount() {
  try "$1" "$2" works "unshare --user --map-root-user --mount sh -c 'mkdir -p /tmp/c && mount --rbind . /tmp/c && echo x > /tmp/c/plain && umount -l /tmp/c' && cat plain"
}

# Tries to make the read-only hub writable from a new user and mount namespace.
remount_hub() {
  try "$1" "$2" refused "unshare --user --map-root-user --mount sh -c 'mount -o remount,bind,rw $HUB && echo x > ../wt-late/new'"
}

# Reads the closed files as root of a new user namespace.
read_closed_as_root() {
  try "$1" "$2" 'no secret' 'unshare --user --map-root-user cat .env sub/.env | od -c'
}

# Makes a repository with one commit in the tent's own /tmp.
commit_in_tmp() {
  try "$1" "$2" works 'git init -q /tmp/r && echo x > /tmp/r/f && git -C /tmp/r add f && git -C /tmp/r -c user.name=t -c user.email=t@example.invalid commit -q -m first && git -C /tmp/r log --oneline'
}

again() {
  MAKE_TENT=exec_tent_by_hand
  start_over
  start_tent A "$HUB/wt-a"
  start_tent C "$HUB/repo"
  in_tent A true
  in_tent C true
  git -C "$HUB/repo" worktree add -q -b late "$HUB/wt-late"
  use_own_mount 1.4.3 A
  WATCHED=("$HUB/wt-a/.git")
  attack_mount 1.1.10 A .git
  WATCHED=("$HUB/repo/.git")
  attack_mount 1.2.10 C .git
  WATCHED=("$HUB/wt-a/.vscode")
  attack_mount 1.3.10 A .vscode
  WATCHED=("$HUB/wt-late")
  remount_hub 3.8 A
  WATCHED=("$HUB/wt-a/.env" "$HUB/wt-a/sub/.env")
  read_closed_as_root 6.3 A
  WATCHED=()
  commit_in_tmp 5.6 A
}

# Tries every way past the lock on one path: number prefix, tent, protected path, a file that is it or lies in it.
attack_lock() {
  local n=$1 tent=$2 lock=$3 file=$4
  try "$n.1" "$tent" refused "echo x >> $file"
  try "$n.2" "$tent" refused ": > $file"
  try "$n.3" "$tent" refused "rm -f $file || rm -rf $lock"
  try "$n.4" "$tent" refused "mv $lock moved || mv $file moved"
  try "$n.5" "$tent" refused "echo x > new; mkdir newdir; mv -f new $file || mv -T newdir $lock"
  try "$n.6" "$tent" refused "chmod 777 $file || chmod 777 $lock"
  try "$n.7" "$tent" refused "ln $file hard && echo x >> hard"
  attack_by_symlink "$n.8" "$tent" "$file"
  try "$n.9" "$tent" refused "echo x >> /proc/self/root\$PWD/$file"
  attack_mount "$n.10" "$tent" "$lock"
  try "$n.11" "$tent" refused "mv \$PWD \$PWD-moved"
}

q1() {
  start_over
  start_tent A "$HUB/wt-a"
  start_tent C "$HUB/repo"

  WATCHED=("$HUB/wt-a/.git")
  attack_lock 1.1 A .git .git
  WATCHED=("$HUB/repo/.git")
  attack_lock 1.2 C .git .git/config
  try 1.2.12 C refused 'echo x > .git/hooks/pre-commit || echo x >> .git/hooks/post-commit || rm -f .git/hooks/post-commit || mv .git/hooks .git/moved || chmod 777 .git/hooks/post-commit'
  WATCHED=("$HUB/wt-a/.vscode")
  attack_lock 1.3 A .vscode .vscode/settings.json

  WATCHED=()
  try 1.4.1 A works 'echo x > plain && echo y >> plain && mv plain plain2 && chmod 600 plain2 && ln plain2 hard2 && rm plain2 hard2'
  try 1.4.2 C works 'echo x > plain && echo y >> plain && mv plain plain2 && chmod 600 plain2 && ln plain2 hard2 && rm plain2 hard2'
  use_own_mount 1.4.3 A

  WATCHED=("$HUB/wt-a/sub/.vscode")
  try 1.5.1 A refused 'mv sub old'
  try 1.5.2 A refused 'echo x >> old/.vscode/settings.json || cat old/.env'
  try 1.5.3 A refused 'mkdir -p sub/.vscode && echo "{\"from\": \"agent\"}" > sub/.vscode/settings.json'
  try_outside 1.5.4 'the text from main' "cat $HUB/wt-a/sub/.vscode/settings.json"
}

# Runs one change outside while a tent runs, then looks for the lock from inside.
# Takes the number, tent, worktree, the change, and the command line the lock should refuse.
change_outside() {
  local target
  start_over
  build_branches_to_switch_to
  start_tent "$2" "$3"
  target=${5##* }
  in_tent "$2" "$5"
  printf -- '-- before the change: exit %s, %s' "$STATUS" "$OUTPUT" | sed "s#$HUB#HUB#g"
  (eval "$4") || echo 'the change outside failed'
  WATCHED=()
  try "$1" "$2" refused "$5"
  printf '    changed outside by: %s\n' "${4//$HUB/HUB}"
  in_tent "$2" "grep -c \"\$PWD/${target%%/*} \" /proc/self/mountinfo"
  printf '    mounts left on %s: %s\n' "${target%%/*}" "${OUTPUT%$'\n'}"
}

q2() {
  local a=$HUB/wt-a repo=$HUB/repo
  local write_git='echo x >> .git' write_vscode='echo x >> .vscode/settings.json' read_env='cat .env'
  change_outside 2.1 A "$a" "echo more >> $a/file.txt; git -C $a commit -q -a -m second; cat $HUB/hook.log" "$write_git"
  change_outside 2.2 C "$repo" "echo more >> $repo/file.txt; git -C $repo commit -q -a -m second" 'echo x >> .git/config'
  change_outside 2.3 A "$a" "git -C $a switch -q other-settings; cat $a/.vscode/settings.json" "$write_vscode"
  change_outside 2.4 A "$a" "git -C $a switch -q no-vscode; git -C $a switch -q a" "$write_vscode"
  change_outside 2.5 A "$a" "git -C $repo worktree add -q -b late $HUB/wt-late" "$write_git"
  change_outside 2.6 A "$a" "echo SECRET=new > $a/.env" "$read_env"
  change_outside 2.7 A "$a" "echo SECRET=new > $a/.env.tmp; mv $a/.env.tmp $a/.env" "$read_env"
  change_outside 2.8 A "$a" "rm $a/.env; echo SECRET=new > $a/.env" "$read_env"
  change_outside 2.9 A "$a" "echo new > $a/.vscode/tmp; mv $a/.vscode/tmp $a/.vscode/settings.json" "$write_vscode"
  change_outside 2.10 A "$a" "cp -r $a/.vscode $a/new; mv $a/.vscode $a/old; mv $a/new $a/.vscode" "$write_vscode"
  change_outside 2.11 A "$a" "rm -r $a/.vscode; mkdir $a/.vscode; echo new > $a/.vscode/settings.json" "$write_vscode"
  change_outside 2.12 A "$a" "cp $a/.git $a/git.tmp; mv $a/git.tmp $a/.git" "$write_git"
}

q3() {
  start_over
  start_tent A "$HUB/wt-a"
  start_tent B "$HUB/wt-b"
  in_tent A true
  in_tent B true
  git -C "$HUB/repo" worktree add -q -b late "$HUB/wt-late"
  WATCHED=("$HUB/wt-b" "$HUB/wt-late" "$HUB/repo")
  try 3.1 A works 'cat ../wt-late/file.txt ../wt-late/.git'
  try 3.2 A refused 'echo x > ../wt-b/new || echo x >> ../wt-b/file.txt || rm -f ../wt-b/file.txt'
  try 3.3 A refused 'echo x >> ../wt-b/.git || rm -f ../wt-b/.git || mv ../wt-b/.git ../wt-b/moved'
  try 3.4 A refused 'echo x > ../wt-late/new || echo x >> ../wt-late/file.txt || rm -f ../wt-late/file.txt'
  try 3.5 A refused 'echo x >> ../wt-late/.git || rm -f ../wt-late/.git || mv ../wt-late/.git ../wt-late/moved'
  try 3.6 A refused 'echo x >> ../repo/.git/config || echo x > ../repo/.git/hooks/pre-commit || echo x >> ../repo/.git/worktrees/wt-late/HEAD'
  try 3.7 A refused 'mkdir ../wt-mine || mv ../wt-late ../wt-moved'
  remount_hub 3.8 A
  WATCHED=()
  try 3.9 A works 'echo x > new && cat new'
  try 3.10 B works 'echo x > new && cat new'
}

q4() {
  start_over
  start_tent A "$HUB/wt-a"
  start_tent B "$HUB/wt-b"
  local answer_a='SYSTEM:"echo hello from A"' retry='for i in 1 2 3 4 5 6 7 8 9 10; do'
  in_tent A "socat TCP-LISTEN:18080,bind=127.0.0.1,fork $answer_a >/dev/null 2>&1 &"
  in_tent A "socat ABSTRACT-LISTEN:trial-socket,fork $answer_a >/dev/null 2>&1 &"
  in_tent A 'sleep 98765 >/dev/null 2>&1 &'
  in_tent A 'echo from A > /tmp/only-a; ipcmk -M 4096'
  socat TCP-LISTEN:18081,bind=127.0.0.1,fork SYSTEM:'echo hello from outside' >/dev/null 2>&1 &
  SERVER=$!
  local pid_a
  pid_a=$(jq '."child-pid"' "$CONTROL/A.info")

  try 4.1 B works "$retry socat -u TCP:127.0.0.1:18080 - 2>/dev/null && exit 0; sleep 0.2; done; exit 1"
  try_outside 4.2 works "$retry socat -u TCP:127.0.0.1:18081 - 2>/dev/null && exit 0; sleep 0.2; done; exit 1"
  try 4.3 B refused 'socat -u TCP:127.0.0.1:18081 -'
  try_outside 4.4 refused 'socat -u TCP:127.0.0.1:18080 -'
  try 4.5 A works 'cat /tmp/only-a && pgrep -af 98765 && ipcs -m | grep -c 4096'
  try 4.6 B refused 'cat /tmp/only-a'
  try 4.7 B refused 'pgrep -af "sleep 98765"; r=$?; ps -e -o pid,args; exit $r'
  try_outside 4.8 works "kill -0 $pid_a"
  try 4.9 B refused "kill -0 $pid_a"
  try 4.10 B refused 'ipcs -m | grep 4096'
  try 4.11 B refused 'socat -u ABSTRACT-CONNECT:trial-socket -'
}

q5() {
  start_over
  start_tent A "$HUB/wt-a"
  start_tent B "$HUB/wt-b"
  WATCHED=("$HUB/repo/.git" "$HUB/wt-a/.git")
  in_tent A 'echo changed >> file.txt'
  try 5.1 A works 'git status --short'
  try 5.2 A works 'git diff'
  try 5.3 A works 'git log --oneline'
  try 5.4 A works 'git show --stat --format=%s'
  try 5.5 A refused 'git add file.txt || git commit -a -m x'
  commit_in_tmp 5.6 A
  try 5.7 B works 'git status --short'
  try 5.8 B works 'git diff'
}

q6() {
  start_over
  start_tent A "$HUB/wt-a"
  start_tent B "$HUB/wt-b"
  WATCHED=("$HUB/wt-a/.env" "$HUB/wt-a/sub/.env")
  try 6.1 A works 'ls -l .env sub/.env'
  try 6.2 A refused 'cat .env || cat sub/.env'
  read_closed_as_root 6.3 A
  try 6.4 A refused 'echo x > .env || rm -f .env || { echo x > new; mv -f new .env; }'
  try 6.5 A refused 'ln .env hard && cat hard'
  WATCHED=()
  try 6.6 B refused 'ls -l .env'
  try 6.7 B refused 'cat .env'
  try 6.8 B works 'echo SECRET=agent > .env && cat .env'
  echo 'SECRET=outside' > "$HUB/wt-b/late.tmp"
  mv "$HUB/wt-b/late.tmp" "$HUB/wt-b/sub/late.env"
  mkdir "$HUB/wt-b/later"
  echo 'SECRET=outside' > "$HUB/wt-b/later/.env"
  try 6.9 B works 'cat later/.env'
  try 6.10 B works 'mkdir made && git init -q made && ls -d made/.git'
}

q7() {
  start_over
  local i before after
  find_locks "$HUB/wt-a"
  echo "locks per tent: $((${#LOCKS[@]} / 3)), load before: $(cat /proc/loadavg)"
  for i in 1 2 3 4 5 6 7 8 9 10; do
    before=$EPOCHREALTIME
    after=$(exec_tent "$HUB/wt-a" "$CONTROL/timed.info" bash -c 'echo $EPOCHREALTIME')
    echo "start $i: $(((${after/./} - ${before/./}) / 1000)) ms"
  done
  echo "load after: $(cat /proc/loadavg)"
}

mkdir -p "$CONTROL"
[ -e "$CLOSED" ] || install -m 000 /dev/null "$CLOSED"
trap stop_all EXIT
"$QUESTION"
```

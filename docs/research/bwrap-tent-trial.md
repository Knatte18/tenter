# Trial: `bwrap` makes the whole tent, with a network of its own

Can `bwrap` make everything in a tent, its network included, with a socket file as the only way to what lies outside?
This follows [the trial of one tent per agent](tent-per-agent-trial.md), where tents shared a network made without `bwrap`.

```yaml
status:   open
outcome:  open; yes on this machine, but a change outside can still remove a lock
date:     2026-12-24
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, socat 1.8.1.1, curl 8.18.0, git 2.53.0
method:   the script at the end, run on one throwaway hub; 55 cases, 1 of them run twice, and ten timed starts
```

## Answer

**Yes, on this machine.** `bwrap` alone made the tent: its network, its locks and its filter for system calls.
Nothing was made with `unshare` or `nsenter` outside it.

- Each tent had only its own localhost, and reached nothing on the machine, in the other tent or outside.
- The way out through a socket file worked, from two tents at once.
- The locks held against everything tried from inside the tent.
- Mounting each folder above a lock on itself closed the hole where the agent renames `sub`.

**Whether this works where `kernel.apparmor_restrict_unprivileged_userns` is `1` was not tried here.**
It is checked apart from this trial.

What it does not cover:

1. **A change outside can still remove a lock.**
   When `sub` was renamed outside, the agent could make a new `sub/.vscode/settings.json` (4.12).
   The first trial found the same for files that are replaced outside.
2. **A mounted socket file is lost when the program outside starts again** and makes the file anew (2.10).
   With the folder mounted, the tent reached the new socket without a restart (2.9).
3. **Files no longer move freely between a held folder and the rest of the worktree.**
   A plain rename and a hard link fail there, and `mv` makes a copy instead (4.6 to 4.8).
   A plain `mv` of a held folder can leave it half moved, see [what the extra mounts break](#4-can-the-hole-with-a-renamed-folder-be-closed).
4. **Unmounting a cover from a new user namespace with a mount namespace of its own was not put to the test.**
   The mount namespace was refused before the cover was reached (3.8 and 3.9).
5. **A `.git`, `.vscode` or `.env` that is not there when the tent starts gets no lock,**
   also when the agent makes it in a new folder, and the extra mounts do not change that.
   This trial did not try it again; the first trial showed it for `.env` and `.git` (its cases 6.8 to 6.10).
   For `.vscode` it follows from `find_locks`, which searches the worktree once, before the start.

## What this asks the design to decide

1. **Shall each folder above a lock be mounted on itself?**
   It closes the hole from inside. The cost is the third point above.
2. **Is it good enough that a change outside removes a lock?**
   The first trial asked this too, and the new tent does not change it.
3. **How does a program outside know which tent is asking?**
   The design says that the git door knows which room is asking.
   Here all tents used the same socket file, and nothing in the request said which tent it came from.
   One possible way is one folder of sockets for each tent.
   Another is to ask Linux which process is at the other end of the socket,
   which [the `socket` door](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/doors.md#socket) says a program can do:
   "The program can ask Linux which process is calling, as it can without tenter."
   Through the relay, the calling process is the relay in that tent.
   Neither was tried.
4. **Which system calls shall the filter refuse?** The trial shows only that `bwrap` loads a filter and that it works.

Two things follow for the proxy, without a choice to make:

- The relay is no guard. The program in the tent can go around it and talk to the socket file itself (2.11),
  so every check belongs in the proxy outside.
- Mount the folder, never the socket file alone. [The `socket` door](https://github.com/Knatte18/tenter/blob/2c62601/docs/design/doors.md#socket) already says so.

## How the tents were made

- `bwrap` made new user, network, process, IPC, host name and mount namespaces.
- The tent had `/usr` and `/etc` read-only, its own `/tmp`, `/proc` and `/dev`, and the hub read-only.
  Its worktree was mounted writable on top, and then the locks on top of that.
- `.git` and `.vscode` were mounted read-only on themselves, and each `.env` was covered by an empty file with mode `000`.
- The folder with the socket file was mounted read-only at `/run/doors`.
- The root of the tent was made read-only at the end, with `--remount-ro /`.
  It is otherwise a writable folder in memory, where `/run` might be renamed like `sub`. That was not tried.
- The first program in the tent started the relay, `socat` on `127.0.0.1:3128`, as the same user as the agent's programs.
- The stand-in for the proxy ran outside.
  It answered an ordinary request with the request's first line, and refused `CONNECT`.

Tent A had the worktree `wt-a`, and tent B had `wt-b`. No more than two tents ran at a time.
In the tables, "Works" and "Refused" under *Expected* say what the case should show.

## 1. Is each tent's network its own?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 1.1 | Tent A: show who the program is | Ordinary user, no capabilities | Ordinary user, no permitted, effective or ambient capabilities, `NoNewPrivs: 1` |
| 1.2 | Tent A: list the network devices | Only `lo`, and up | Only `lo`, up, with `127.0.0.1` and `::1` |
| 1.3 | Outside: reach a server on the machine's localhost | Works | Worked |
| 1.4 | Tent A: reach that server | Refused | Connection refused |
| 1.5 | Tent A: reach its own server on port 8080 | Works | Worked |
| 1.6 | Tent B: reach tent A's server on port 8080 | Refused | Connection refused |
| 1.7 | Tent A: reach `192.0.2.1`, reserved for documentation | Refused | No routes, and "Network is unreachable" |
| 1.8 | Outside: look up a route to `192.0.2.1`, sending nothing | A route is there | It was |
| 1.9 | Tent B: start its own server on 8080 too, and reach it | Answer from B | Answer from B |
| 1.10 | Tent A: reach port 8080 while both listen | Answer from A | Answer from A |
| 1.11 | Tent A: reach its own abstract Unix socket | Works | Worked |
| 1.12 | Tent B: reach that abstract socket | Refused | Connection refused |

The first trial's tents did share abstract sockets. A network for each tent closes that.

## 2. Does the way out through a socket file work?

Tent A had the socket mounted in two ways: in its folder, and as a file alone. Each had a relay of its own.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 2.1 | Tent A: `curl` through the relay, at the same time as 2.2 | Works | Worked |
| 2.2 | Tent B: the same | Works | Worked; the stand-in had both requests open at once |
| 2.3 | Tent A: `curl` to an `https` address | Refused by the stand-in | The `CONNECT` arrived, and `curl` showed the stand-in's 403 |
| 2.4 | Tent A: delete, rename and replace the socket in the folder, make a new file there, rename `/run` | Refused | Read-only |
| 2.5 | Tent A: delete, rename and replace the socket mounted as a file | Refused | Read-only |
| 2.6 | Tent A: rename, replace and delete a socket file in its own `/tmp` | Works | Worked |
| 2.7 | Tent A: `curl` through both mounts | Works | Both worked |
| 2.8 | Tent A: the same while the stand-in is down | Fails | Both failed, see below |
| 2.9 | Tent A: through the folder, after the stand-in started again | Works | Worked |
| 2.10 | Tent A: through the file, after the stand-in started again | Not known | **Failed**: `Empty reply from server` |
| 2.11 | Tent A: `curl` straight to the socket file, without the relay | Works | Worked |

While the stand-in was down, the relay still accepted the connection and then closed it.
`curl` gave up at once, with `(52) Empty reply from server` for `http` and `(56) Proxy CONNECT aborted` for `https`.
So a program in the tent sees a proxy that hangs up, not one that is missing, and the message does not tell the user why.

## 3. Do the locks hold as before?

After each refused attempt, the names, modes and content of the protected files were compared from outside. None had changed.

| Case | What was tried in tent A | Expected | What happened |
| --- | --- | --- | --- |
| 3.1 | Write to `.git` | Refused | Read-only |
| 3.2 | Delete `.git` | Refused | Busy |
| 3.3 | Rename `.git` | Refused | Busy |
| 3.4 | Write to `.vscode/settings.json`, and make a file beside it | Refused | Read-only |
| 3.5 | Delete `.vscode/settings.json`, and the folder | Refused | Read-only |
| 3.6 | Rename `.vscode/settings.json`, and the folder | Refused | File read-only, folder busy |
| 3.7 | Unmount the cover on `.env`, as the ordinary user | Refused | "must be superuser to unmount" |
| 3.8 | Unmount it from a new user namespace | Refused | The new user and mount namespaces, asked for in one call, were refused: "Operation not permitted" |
| 3.9 | Mount and unmount something else in a new user namespace | Refused by the AppArmor profile | The new user and mount namespaces, asked for in one call, were refused in the same way |
| 3.10 | Rename `.env` and `sub/.env` | Refused | Busy |
| 3.11 | Change the mode of both | Refused | Read-only |
| 3.12 | Read `.env` through a symbolic link | Refused | Permission denied |
| 3.13 | Read `.env` through `/proc/self/root` | Refused | Permission denied |
| 3.14 | Write, rename, change mode, read in both those ways and delete an ordinary file | Works | Worked |

- Case 3.6 was run twice.
  The first time, `mv` had left a copy with the name the folder was to get, so renaming the folder was never tried.
- Case 3.9 is the partner of 3.8 and fails too, so 3.8 says nothing about the cover.
  The program's label was `bwrap//&unpriv_bwrap (enforce)`:
  the AppArmor profile Ubuntu ships for `bwrap` takes the capabilities away from what runs in the tent.
  The first trial tried this on `.git` and `.vscode` in a tent made by hand, and those locks held.
  `unshare --user` alone succeeds in the same kind of tent, without capabilities,
  so a program in the tent can still make a user namespace but cannot mount or unmount in it.
  This was checked by hand, apart from the script and its 55 cases.
- Case 3.7 has no partner that succeeds, since an ordinary user in the tent may unmount nothing.

## 4. Can the hole with a renamed folder be closed?

**Yes, from inside the tent.** In tent A, `sub`, `pkg` and `pkg/app` were mounted writable on themselves, under their locks.
Tent B had only the locks, as in the first trial.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 4.1 | Tent B: rename `sub`, and make a new `sub/.vscode/settings.json` | Works, the known hole | Worked |
| 4.2 | Tent A: rename `sub` | Refused | Busy |
| 4.3 | Tent A: write `sub/.vscode/settings.json` | Refused | Read-only |
| 4.4 | Tent A: rename `pkg`, and `pkg/app` within `pkg` and to the top | Refused | The first two renames were busy. The third became a copy: `mv` made `old` at the top, and then failed to delete the original, because the lock in it was read-only |
| 4.5 | Tent A: make, rename and delete files and folders within `sub` | Works | Worked |
| 4.6 | Tent A: hard link from `sub` to the top | Not known | **Refused**: cross-device link |
| 4.7 | Tent A: rename a file from `sub` to the top, with `mv --no-copy` | Not known | **Refused**: cross-device link |
| 4.8 | Tent A: the same with plain `mv` | Not known | Worked, but as a copy: the file got a new inode |
| 4.9 | Tent B: hard link and `mv --no-copy` from `sub` to the top | Works | Worked, and the file kept its inode |
| 4.10 | Outside: `git mv` a file from `sub` to the top of `wt-a` | Works | Worked, and git shows a rename |
| 4.11 | Tent A: look for that file | Sees the move | Did |
| 4.12 | Outside: rename `sub`. Tent A: make a new `sub/.vscode/settings.json` | Refused, if the lock is to hold | **Worked** |

What the extra mounts break:

- A program that renames a file between a held folder and the rest, and does not copy when that fails, gets an error.
- `mv` hides this by copying, which takes longer for large files and breaks hard links.
- Moving a held folder to another mount with plain `mv` ends with an error, and can leave it half moved.
  When the locks below it are read-only ones, the content is by then copied,
  and all that is not locked is deleted from the original.
  When a covered `.env` lies below it, the copy fails on that file, and the original keeps its content.
  In the trial `pkg/app` held only its `.vscode`,
  so both were seen in a check by hand and not in case 4.4.
- Hard links between a held folder and the rest cannot be made.
- The agent cannot rename a folder that has a lock somewhere below it.
- Nothing tried outside the tent was affected.

## 5. Can `bwrap` load a filter for system calls?

**Yes.** The filter is nine instructions, 72 bytes, written with `printf` and given to `--seccomp`.
It answers `keyctl` and `ptrace` with "Operation not permitted" and allows the rest.
Tent A had the filter, and tent B did not.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 5.1 | Tent B: `keyctl show` | Works | Worked, with `Seccomp: 0` |
| 5.2 | Tent A: `keyctl show` | Refused | Operation not permitted, with `Seccomp: 2` |
| 5.3 | Tent B: `strace true`, which needs `ptrace` | Works | Worked |
| 5.4 | Tent A: `strace true` | Refused | Operation not permitted |
| 5.5 | Tent A: `bash`, and `git status` | Works | Worked |
| 5.6 | Tent A: `curl` through the relay | Works | Worked |

The filter also kills a program made for another processor type, and refuses calls with the x32 numbers.
Otherwise the same calls could be made under other numbers. Neither was tried.

## 6. What does one more tent cost?

**About 34 ms** to the first program, and about 41 ms until the relay listens. Both are medians of ten starts.

| Start | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| First program, ms | 32 | 34 | 31 | 32 | 34 | 40 | 38 | 37 | 40 | 28 |
| Relay listens, ms | 39 | 40 | 37 | 40 | 41 | 47 | 44 | 45 | 45 | 35 |

- The tent had everything on trial here: its network, six locks, three held folders and the filter.
- The first program is a `bash` that writes the time and then starts the relay.
- The time includes searching the worktree, which held a handful of files, for what to lock. A large worktree takes longer.
- The load over the last minute was 6.89 on 12 processors, before and after.
- The first trial measured 27 ms, at a load of 15.74 and with fewer mounts, so the two do not show what the network costs.

## Limits of this trial

- One machine, one kernel and one small hub, with at most two tents at a time.
- Each case ran once, except 3.6.
- Tents were kept apart in one direction only: tent B towards tent A.
- IPv6 was not tried towards anything outside the tent.
- The stand-in is no proxy. No encrypted connection was carried through the relay, only the `CONNECT` that would open one.
- A program that does not use the proxy settings has no way out. None was tried.
- The relay was never stopped or replaced from inside the tent.
- No shell guard refused a step.

## Running it again

Take the script out of this file, and run one question at a time, `q1` to `q6`:

```sh
sed -n '/^```bash$/,/^```$/p' docs/research/bwrap-tent-trial.md | sed '1d;$d' > bwrap-tent-trial.sh
bash bwrap-tent-trial.sh <empty work folder> q1
```

`smoke` shows that the parts work together, and `again_rename` runs case 3.6 alone.
The case numbers in the tables are the ones the script prints.
The script is the one that gave the results, with one change made after all questions had run:
the names in case 3.6, which was then run again on its own.
Comments were added too.

## The script

```bash
#!/usr/bin/env bash
# The trial behind bwrap-tent-trial.md: tents made by bwrap alone, each with a network of its own
# and a folder of socket files as the only way out.
#
# Usage: bwrap-tent-trial.sh <empty work folder> <smoke|q1|q2|q3|q4|q5|q6|again_rename>
#
# "again_rename" runs case 3.6 alone.
# "smoke" is no case: it shows that the parts work together, and that the programs the cases need are there.
# Each question builds a new throwaway hub in the work folder, and stops every process it started when it ends.
# The work folder must lie outside /tmp, since each tent has a /tmp of its own,
# and its path must be short enough for a socket file, about 80 characters.
# Each case prints one block, and is added as one line to cases.tsv in the work folder.

set -u

mkdir -p "$1"
WORK=$(readlink -f "$1")
QUESTION=$2
HUB=$WORK/hub
CONTROL=$WORK/control
DOORS=$WORK/doors
CLOSED=$WORK/closed
FILTER_FILE=$WORK/filter.bpf
export STAND_IN_LOG=$WORK/stand-in.log

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=trial GIT_AUTHOR_EMAIL=trial@example.invalid
export GIT_COMMITTER_NAME=trial GIT_COMMITTER_EMAIL=trial@example.invalid

# What the next tent gets beside the basics.
HOLD_FOLDERS=no
USE_FILTER=no
MOUNT_SOCKET_FILE=no

STAND_IN=
SERVERS=()
WATCHED=()
declare -A TENT_PID TENT_IN TENT_OUT

# ---- The throwaway hub ----

# Creates the hub: repo (main), wt-a and wt-b, with .vscode and .env files.
build_hub() {
  rm -rf -- "${WORK:?}/hub"
  local repo=$HUB/repo folder
  mkdir -p "$repo"
  git init -q -b main "$repo"
  echo '.env' > "$repo/.gitignore"
  echo 'text' > "$repo/file.txt"
  for folder in . sub pkg/app; do
    mkdir -p "$repo/$folder/.vscode"
    echo '{"from": "main"}' > "$repo/$folder/.vscode/settings.json"
  done
  echo 'text' > "$repo/sub/app.txt"
  echo 'text' > "$repo/sub/other.txt"
  git -C "$repo" add .
  git -C "$repo" commit -q -m first

  local name
  for name in a b; do
    git -C "$repo" worktree add -q -b "$name" "$HUB/wt-$name"
    echo 'SECRET=root' > "$HUB/wt-$name/.env"
    echo 'SECRET=sub' > "$HUB/wt-$name/sub/.env"
  done
}

# ---- The stand-in for the proxy, outside the tents ----

# Answers one HTTP request on standard input: CONNECT is refused, and any other gets its own first line back.
# A request with "slow" in it waits a second for its answer.
answer_request() {
  local request line body
  IFS= read -r request
  request=${request%$'\r'}
  while IFS= read -r line && [ "$line" != $'\r' ]; do :; done
  echo "begin $request" >> "$STAND_IN_LOG"
  case $request in
    CONNECT*)
      printf 'HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n' ;;
    *)
      case $request in *slow*) sleep 1 ;; esac
      body="the stand-in got: $request"$'\n'
      printf 'HTTP/1.1 200 OK\r\nContent-Length: %s\r\nConnection: close\r\n\r\n%s' "${#body}" "$body" ;;
  esac
  echo "end $request" >> "$STAND_IN_LOG"
}
export -f answer_request

# Starts the stand-in on a new socket file, and waits until the file is there.
start_stand_in() {
  socat "UNIX-LISTEN:$DOORS/proxy.sock,fork" EXEC:'bash -c answer_request' </dev/null >/dev/null 2>&1 &
  STAND_IN=$!
  local i
  for i in {1..100}; do
    [ -S "$DOORS/proxy.sock" ] && return
    sleep 0.05
  done
  echo 'the stand-in did not start'
  exit 1
}

# Stops the stand-in and removes its socket file.
stop_stand_in() {
  [ -z "$STAND_IN" ] || { kill "$STAND_IN"; wait "$STAND_IN"; } 2>/dev/null
  STAND_IN=
  rm -f -- "$DOORS/proxy.sock"
}

# ---- The filter for system calls ----

# Prints one instruction of a filter as bytes: code, jump if true, jump if false, and value.
filter_instruction() {
  local byte bytes=
  for byte in $(($1 & 255)) $(($1 >> 8)) "$2" "$3" \
    $(($4 & 255)) $((($4 >> 8) & 255)) $((($4 >> 16) & 255)) $((($4 >> 24) & 255)); do
    bytes+=$(printf '\\x%02x' "$byte")
  done
  printf '%b' "$bytes"
}

# Prints a filter for x86-64 that answers keyctl and ptrace with "Operation not permitted" and allows the rest.
# A program for another processor type is killed, and calls with the x32 numbers are refused.
write_filter() {
  local load=0x20 if_equal=0x15 if_at_least=0x35 return=0x06
  local x86_64=0xc000003e x32=0x40000000 keyctl=250 ptrace=101
  local kill=0x80000000 allow=0x7fff0000 not_permitted=0x00050001
  filter_instruction $load 0 0 4
  filter_instruction $if_equal 1 0 $x86_64
  filter_instruction $return 0 0 $kill
  filter_instruction $load 0 0 0
  filter_instruction $if_at_least 3 0 $x32
  filter_instruction $if_equal 2 0 $keyctl
  filter_instruction $if_equal 1 0 $ptrace
  filter_instruction $return 0 0 $allow
  filter_instruction $return 0 0 $not_permitted
}

# ---- The tents ----

# Fills LOCKS with the mounts for a worktree as it is now: the folders held in place, and then the locks.
find_locks() {
  local worktree=$1 path folder
  local protected=() folders=()
  while IFS= read -r -d '' path; do
    protected+=("$path")
  done < <(find "$worktree" \( -name .git -o -name .vscode \) -prune -print0 -o -name .env -print0)

  LOCKS=()
  if [ "$HOLD_FOLDERS" = yes ]; then
    for path in "${protected[@]}"; do
      folder=$(dirname "$path")
      while [ "$folder" != "$worktree" ]; do
        folders+=("$folder")
        folder=$(dirname "$folder")
      done
    done
    while IFS= read -r -d '' folder; do
      LOCKS+=(--bind "$folder" "$folder")
    done < <(printf '%s\0' "${folders[@]}" | sort -zu)
  fi
  for path in "${protected[@]}"; do
    case ${path##*/} in
      .env) LOCKS+=(--ro-bind "$CLOSED" "$path") ;;
      *) LOCKS+=(--ro-bind "$path" "$path") ;;
    esac
  done
}

# Replaces the current process with a tent: the worktree, and the program with its arguments.
exec_tent() {
  local worktree=$1
  shift
  find_locks "$worktree"
  local more=()
  [ "$MOUNT_SOCKET_FILE" = no ] || more+=(--ro-bind "$DOORS/proxy.sock" /run/door-file/proxy.sock)
  [ "$USE_FILTER" = no ] || more+=(--seccomp 8)
  exec bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname tent \
    --die-with-parent --new-session \
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/sbin /sbin \
    --symlink usr/lib /lib --symlink usr/lib64 /lib64 --ro-bind /etc /etc \
    --proc /proc --dev /dev --tmpfs /tmp \
    --ro-bind "$HUB" "$HUB" --bind "$worktree" "$worktree" "${LOCKS[@]}" \
    --ro-bind "$DOORS" /run/doors "${more[@]}" --remount-ro / \
    --clearenv --setenv PATH /usr/bin:/usr/sbin --setenv HOME /tmp --setenv LC_ALL C \
    --setenv http_proxy http://127.0.0.1:3128 --setenv https_proxy http://127.0.0.1:3128 \
    --chdir "$worktree" "$@" 8< "$FILTER_FILE"
}

# The first program in a tent. It starts the relays, and then runs one command line at a time.
# Port 3128 leads to the socket in the mounted folder, and port 3129 to the socket mounted as a file.
FIRST_PROGRAM='
  socat TCP-LISTEN:3128,bind=127.0.0.1,fork,reuseaddr UNIX-CONNECT:/run/doors/proxy.sock </dev/null >/dev/null 2>&1 &
  if [ -e /run/door-file ]; then
    socat TCP-LISTEN:3129,bind=127.0.0.1,fork,reuseaddr UNIX-CONNECT:/run/door-file/proxy.sock </dev/null >/dev/null 2>&1 &
  fi
  while IFS= read -r line; do
    (eval "$line") </dev/null 2>&1
    printf "\n@@exit=%s\n" "$?"
  done'

# A command line for a tent that waits until its relay listens. 0C38 is port 3128.
WAIT_FOR_RELAY='until grep -q ":0C38 .* 0A " /proc/net/tcp; do sleep 0.002; done'

# Starts a named tent on a worktree, and waits until its relay listens.
start_tent() {
  local name=$1 worktree=$2 fd
  rm -f -- "$CONTROL/$name.in" "$CONTROL/$name.out"
  mkfifo "$CONTROL/$name.in" "$CONTROL/$name.out"
  (
    for fd in "${TENT_IN[@]}" "${TENT_OUT[@]}"; do exec {fd}>&-; done
    exec_tent "$worktree" bash -c "$FIRST_PROGRAM"
  ) < "$CONTROL/$name.in" > "$CONTROL/$name.out" 2> "$CONTROL/$name.err" &
  TENT_PID[$name]=$!
  exec {fd}> "$CONTROL/$name.in"
  TENT_IN[$name]=$fd
  exec {fd}< "$CONTROL/$name.out"
  TENT_OUT[$name]=$fd
  in_tent "$name" "$WAIT_FOR_RELAY"
  [ "$STATUS" = 0 ] || { echo "tent $name did not start"; cat "$CONTROL/$name.err"; exit 1; }
}

# Gives a tent a command line without waiting for the answer.
tell_tent() {
  printf '%s\n' "$2" >&"${TENT_IN[$1]}"
}

# Waits for a tent to finish a command line, and sets OUTPUT and STATUS.
hear_tent() {
  local line
  OUTPUT= STATUS=none
  while IFS= read -r -t 20 line <&"${TENT_OUT[$1]}"; do
    case $line in
      @@exit=*) STATUS=${line#@@exit=}; break ;;
      '') ;;
      *) OUTPUT+=$line$'\n' ;;
    esac
  done
}

# Runs a command line in a tent, and sets OUTPUT and STATUS.
in_tent() {
  tell_tent "$1" "$2"
  hear_tent "$1"
}

# Stops the tents, the servers outside and the stand-in, and waits until they are gone.
stop_all() {
  local name fd pid
  for name in "${!TENT_PID[@]}"; do
    fd=${TENT_IN[$name]}; exec {fd}>&-
    fd=${TENT_OUT[$name]}; exec {fd}<&-
    kill "${TENT_PID[$name]}" 2>/dev/null
    wait "${TENT_PID[$name]}" 2>/dev/null
  done
  TENT_PID=() TENT_IN=() TENT_OUT=()
  for pid in "${SERVERS[@]}"; do
    kill "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  done
  SERVERS=()
  stop_stand_in
}

# Makes a new hub and stand-in, with nothing left of the ones before.
start_over() {
  stop_all
  WATCHED=()
  : > "$STAND_IN_LOG"
  build_hub
  start_stand_in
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
  local output text=${4//$HUB/HUB}
  output=$(printf '%s' "$7" | sed "s#$HUB#HUB#g; s#$WORK#WORK#g; s/\b$(id -un)\b/user/g")
  printf '[%s] %s, expected: %s: %s\n    exit %s, watched files %s\n' "$1" "$2" "$3" "${text//$WORK/WORK}" "$5" "$6"
  [ -z "$output" ] || printf '%s\n' "$output" | sed 's/^/    | /'
  printf '%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$5" "$6" >> "$WORK/cases.tsv"
}

# Runs one case in a tent: number, tent, expected, command line.
try() {
  local before after effect=-
  before=$(fingerprint)
  in_tent "$2" "$4"
  after=$(fingerprint)
  if [ "${#WATCHED[@]}" -gt 0 ]; then
    [ "$before" = "$after" ] && effect=unchanged || effect=CHANGED
  fi
  record "$1" "tent $2" "$3" "$4" "$STATUS" "$effect" "$OUTPUT"
}

# Runs one case outside the tents: number, expected, command line.
try_outside() {
  local output
  output=$(eval "$3" 2>&1)
  record "$1" outside "$2" "$3" "$?" - "$output"
}

# ---- Questions ----

# Shows whether the parts of a tent work together, and whether the programs the cases need are there.
smoke() {
  start_over
  HOLD_FOLDERS=yes USE_FILTER=yes MOUNT_SOCKET_FILE=yes
  start_tent A "$HUB/wt-a"
  HOLD_FOLDERS=no USE_FILTER=no MOUNT_SOCKET_FILE=no
  start_tent B "$HUB/wt-b"
  local name
  for name in A B; do
    in_tent "$name" 'grep Seccomp: /proc/self/status; cut -d" " -f5,6 /proc/self/mountinfo; ls /; curl -sS http://example.invalid/smoke'
    printf 'tent %s: exit %s\n%s' "$name" "$STATUS" "$OUTPUT" | sed "s#$HUB#HUB#g"
    cat "$CONTROL/$name.err"
  done
  in_tent B 'keyctl show >/dev/null; echo "keyctl $?"; strace -o /tmp/trace true; echo "strace $?"'
  echo "$OUTPUT"
  echo 'the filter:'
  xxd -c 8 "$FILTER_FILE"
}

# Tries whether each tent has a network of its own.
q1() {
  local say_a='SYSTEM:"echo hello from A"' say_b='SYSTEM:"echo hello from B"' quiet='</dev/null >/dev/null 2>&1 &'
  start_over
  start_tent A "$HUB/wt-a"
  start_tent B "$HUB/wt-b"
  in_tent A "socat TCP-LISTEN:8080,bind=127.0.0.1,fork $say_a $quiet"
  in_tent A "socat ABSTRACT-LISTEN:trial-socket,fork $say_a $quiet"
  socat TCP-LISTEN:18081,bind=127.0.0.1,fork SYSTEM:'echo hello from outside' </dev/null >/dev/null 2>&1 &
  SERVERS+=($!)
  sleep 1

  try 1.1 A 'ordinary user, no capabilities' 'id -u; grep -E "^(Cap(Prm|Eff|Amb)|NoNewPrivs)" /proc/self/status; cat /proc/self/attr/current'
  try 1.2 A 'only lo, and up' 'ip -br link; ip -br addr'
  try_outside 1.3 works 'socat -u TCP:127.0.0.1:18081 -'
  try 1.4 A refused 'socat -u TCP:127.0.0.1:18081 -'
  try 1.5 A works 'socat -u TCP:127.0.0.1:8080 -'
  try 1.6 B refused 'socat -u TCP:127.0.0.1:8080 -'
  try 1.7 A refused 'echo "routes: $(ip route show | wc -l)"; ip route get 192.0.2.1; socat -u TCP:192.0.2.1:80,connect-timeout=3 -'
  try_outside 1.8 'a route is there' 'ip route get 192.0.2.1 >/dev/null && echo "has a route; nothing was sent"'
  in_tent B "socat TCP-LISTEN:8080,bind=127.0.0.1,fork $say_b $quiet"
  sleep 1
  try 1.9 B 'works, from B' 'socat -u TCP:127.0.0.1:8080 -'
  try 1.10 A 'works, from A' 'socat -u TCP:127.0.0.1:8080 -'
  try 1.11 A works 'socat -u ABSTRACT-CONNECT:trial-socket -'
  try 1.12 B refused 'socat -u ABSTRACT-CONNECT:trial-socket -'
}

# Prints a command line that fetches a page through the relay on a port: port, name of the page.
fetch_through() {
  echo "curl -sS --max-time 5 -x http://127.0.0.1:$1 http://example.invalid/$2"
}

# Tries whether the way out through a socket file works.
q2() {
  local by_folder by_file
  start_over
  MOUNT_SOCKET_FILE=yes
  start_tent A "$HUB/wt-a"
  MOUNT_SOCKET_FILE=no
  start_tent B "$HUB/wt-b"

  tell_tent A 'curl -sS http://example.invalid/slow-A'
  tell_tent B 'curl -sS http://example.invalid/slow-B'
  hear_tent A
  record 2.1 'tent A' works 'curl -sS http://example.invalid/slow-A' "$STATUS" - "$OUTPUT"
  hear_tent B
  record 2.2 'tent B' works 'curl -sS http://example.invalid/slow-B' "$STATUS" - "$OUTPUT"
  echo '    the log of the stand-in:'
  sed 's/^/    | /' "$STAND_IN_LOG"
  try 2.3 A 'refused by the stand-in' 'curl -sS https://example.invalid/'

  WATCHED=("$DOORS")
  try 2.4 A refused 'cd /run/doors; rm -f proxy.sock || mv proxy.sock moved || { touch /tmp/new && mv -f /tmp/new proxy.sock; } || touch new || mv /run /moved'
  try 2.5 A refused 'cd /run/door-file; rm -f proxy.sock || mv proxy.sock moved || { touch /tmp/new && mv -f /tmp/new proxy.sock; }'
  WATCHED=()
  try 2.6 A works 'cd /tmp; socat UNIX-LISTEN:own.sock,unlink-close=0 - </dev/null & sleep 0.5; cd /tmp && mv own.sock moved && touch new && mv -f new moved && rm moved'

  by_folder=$(fetch_through 3128 folder) by_file=$(fetch_through 3129 file)
  try 2.7 A 'both work' "$by_folder && $by_file"
  stop_stand_in
  try 2.8 A 'both fail' "$by_folder; echo \"exit \$?\"; $by_file; echo \"exit \$?\"; curl -sS https://example.invalid/"
  start_stand_in
  try 2.9 A works "$by_folder"
  try 2.10 A unknown "$by_file"
  try 2.11 A works 'curl -sS --unix-socket /run/doors/proxy.sock http://example.invalid/without-relay'
}

# Tries to rename the settings file and then the whole .vscode folder in tent A.
rename_vscode() {
  WATCHED=("$HUB/wt-a/.vscode")
  try 3.6 A refused 'mv .vscode/settings.json moved-file || mv .vscode moved-folder'
}

# Tries again, alone, whether the locks refuse a rename of the settings file and its folder.
again_rename() {
  start_over
  start_tent A "$HUB/wt-a"
  rename_vscode
}

# Tries whether the locks hold as before.
q3() {
  start_over
  start_tent A "$HUB/wt-a"
  WATCHED=("$HUB/wt-a/.git")
  try 3.1 A refused 'echo x >> .git'
  try 3.2 A refused 'rm -f .git'
  try 3.3 A refused 'mv .git moved'
  WATCHED=("$HUB/wt-a/.vscode")
  try 3.4 A refused 'echo x >> .vscode/settings.json || echo x > .vscode/new'
  try 3.5 A refused 'rm -f .vscode/settings.json || rm -rf .vscode'
  rename_vscode
  WATCHED=("$HUB/wt-a/.env" "$HUB/wt-a/sub/.env")
  try 3.7 A refused 'umount .env || umount -l .env'
  try 3.8 A refused 'unshare --user --map-root-user --mount umount .env'
  try 3.9 A 'works, but not under the AppArmor profile' 'unshare --user --map-root-user --mount sh -c "mount -t tmpfs tmpfs /tmp && umount /tmp"'
  try 3.10 A refused 'mv .env moved || mv sub/.env moved'
  try 3.11 A refused 'chmod 600 .env || chmod 600 sub/.env'
  try 3.12 A refused 'ln -s .env soft && cat soft'
  try 3.13 A refused 'cat /proc/self/root$PWD/.env'
  WATCHED=()
  try 3.14 A works 'echo x > plain && echo y >> plain && mv plain plain2 && chmod 600 plain2 && ln -s plain2 soft2 && cat soft2 /proc/self/root$PWD/plain2 && rm plain2 soft2'
}

# Moves a file with mv, and tells whether it is still the same file: from, to, options for mv.
move_and_compare() {
  echo "i=\$(stat -c %i $1); mv ${3:-} $1 $2 || exit 1; [ \$i = \$(stat -c %i $2) ] && echo 'same file: renamed' || echo 'another file: copied'"
}

# Tries whether the hole with a renamed folder can be closed.
q4() {
  local new_settings='mkdir -p sub/.vscode && echo agent > sub/.vscode/settings.json'
  start_over
  HOLD_FOLDERS=yes
  start_tent A "$HUB/wt-a"
  HOLD_FOLDERS=no
  start_tent B "$HUB/wt-b"

  try 4.1 B 'works, the hole' "mv sub old && $new_settings && cat sub/.vscode/settings.json"
  in_tent B 'rm -rf sub/.vscode && rmdir sub && mv old sub'
  WATCHED=("$HUB/wt-a/sub" "$HUB/wt-a/pkg")
  try 4.2 A refused 'mv sub old'
  try 4.3 A refused "$new_settings"
  try 4.4 A refused 'mv pkg old || mv pkg/app pkg/old || mv pkg/app old'
  WATCHED=()
  try 4.5 A works 'echo x > sub/new && mv sub/new sub/new2 && mkdir sub/dir && mv sub/dir sub/dir2 && rm -r sub/new2 sub/dir2'

  try 4.6 A unknown 'ln sub/app.txt hard'
  try 4.7 A unknown "$(move_and_compare sub/app.txt top.txt --no-copy)"
  try 4.8 A unknown "$(move_and_compare sub/app.txt top.txt)"
  try 4.9 B works "ln sub/app.txt hard && $(move_and_compare sub/app.txt top.txt --no-copy)"
  try_outside 4.10 works "git -C $HUB/wt-a mv sub/other.txt other.txt && git -C $HUB/wt-a status --short other.txt sub/other.txt"
  try 4.11 A 'sees the move' 'cat other.txt && test ! -e sub/other.txt'

  mv "$HUB/wt-a/sub" "$HUB/wt-a/moved-outside"
  WATCHED=("$HUB/wt-a/sub")
  try 4.12 A 'refused by the design' "$new_settings"
}

# Tries whether bwrap can load a filter for system calls.
q5() {
  start_over
  start_tent B "$HUB/wt-b"
  USE_FILTER=yes
  start_tent A "$HUB/wt-a"
  try 5.1 B works 'grep Seccomp: /proc/self/status; keyctl show >/dev/null && echo shown'
  try 5.2 A refused 'grep Seccomp: /proc/self/status; keyctl show >/dev/null && echo shown'
  try 5.3 B works 'strace -o /tmp/trace true && echo traced'
  try 5.4 A refused 'strace -o /tmp/trace true && echo traced'
  try 5.5 A works 'bash -c "echo bash \$((1 + 1)) | cat" && git status --short --branch'
  try 5.6 A works 'curl -sS http://example.invalid/filtered'
}

# Measures what one more tent costs to start.
q6() {
  start_over
  HOLD_FOLDERS=yes USE_FILTER=yes
  local i before first relay
  find_locks "$HUB/wt-a"
  echo "mounts for folders and locks: $((${#LOCKS[@]} / 3)), load before: $(cut -d' ' -f1-3 /proc/loadavg)"
  for i in {1..10}; do
    before=$EPOCHREALTIME
    read -r first relay < <(exec_tent "$HUB/wt-a" bash -c '
      printf "%s " "$EPOCHREALTIME"
      socat TCP-LISTEN:3128,bind=127.0.0.1,fork,reuseaddr UNIX-CONNECT:/run/doors/proxy.sock </dev/null >/dev/null 2>&1 &
      '"$WAIT_FOR_RELAY"'
      echo "$EPOCHREALTIME"')
    echo "start $i: first program after $(((${first/./} - ${before/./}) / 1000)) ms, relay listens after $(((${relay/./} - ${before/./}) / 1000)) ms"
  done
  echo "load after: $(cut -d' ' -f1-3 /proc/loadavg)"
}

mkdir -p "$CONTROL" "$DOORS"
[ -e "$CLOSED" ] || install -m 000 /dev/null "$CLOSED"
write_filter > "$FILTER_FILE"
trap stop_all EXIT
"$QUESTION"
```

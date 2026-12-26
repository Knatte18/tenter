# Trial: Claude in a tent with a false login

Does Claude work in a tent as [the pack `claude`](../design/claude.md) and
[Logins the agent never sees](../design/network.md#logins-the-agent-never-sees) say?

```yaml
status:   open
outcome:  open; Claude works in the tent with a false login, and the design needs five changes
date:     2026-12-25
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    Claude Code 2.1.358, bubblewrap 0.11.1, socat 1.8.1.1, strace 6.19, Go 1.26.8
method:   the script and the Go program at the end, one tent at a time; 31 starts of Claude in tents and 4 outside
```

## Answers

| Question | Answer | What the design must change |
| --- | --- | --- |
| [1. Does Claude start and answer with the false login?](#1-does-claude-start-and-answer-with-the-false-login) | **Yes**, with `-p` and in a terminal | Nothing |
| [2. Does it start without questions?](#2-does-it-start-without-questions) | **Partly.** Not when a script goes to another repository first | Say what `${repository}` is for a bare repository, and what to do about such a script |
| [3. Does `claude -p ok` renew the real login?](#3-does-claude--p-ok-renew-the-real-login) | **Yes**, with 211 seconds left in the file, but not with 572. The time was set by hand, and a key that had truly expired was not tried | Say that `renew` runs when about three minutes are left, and use `--safe-mode` |
| [4. Does it manage a slow answer and an expired login?](#4-a-slow-answer-and-an-expired-login) | **Partly.** It waits 30 seconds, but gives up on `401` | Answer `503` while a renewal may still help; tried with `-p` only |
| [5. Can it do without what it cannot write?](#5-what-does-claude-need-to-write) | **Yes** | Nothing |
| [6. Do the rest of the pack's lines work?](#6-do-the-rest-of-the-packs-lines-work) | **Partly.** `claude -p` may not read `/etc/tenter` | Allow that read in `settings.json` |
| [7. How are the folders of transcripts named?](#7-what-is-a-folder-of-transcripts-named) | `a/b` and `a-b` **share a folder**. A variable gives it a name of your choice | Set the variable in each tent, together with `CLAUDE_CONFIG_DIR` |

Making the tent showed two more things for tenter itself:

- **`Ctrl-C` must not reach the relay in the tent.**
  In a try with a stand-in for Claude that leaves `Ctrl-C` to the terminal, the relays ended with it,
  and the tent had no network.
  A session of its own for each relay, with `setsid`, solved it.
- **The program must not get the relays as its children.**
  When the shell that started them was replaced by the program, `strace` waited for them and never ended.

## What this asks the design to decide

1. **When does `renew` run, and with which line?**
   The design says "when the key is about to expire".
   For Claude that must be less than 572 seconds before, and 211 was late enough.
   This trial recommends three minutes, and to run it again when the time in the file has not changed.
   `claude --safe-mode -p ok` renewed too.
   [Claude's documentation](https://code.claude.com/docs/en/debug-your-config#test-against-a-clean-configuration)
   says that it leaves out the user's hooks and plugins, which would otherwise run each time.
   That was not tried here.
2. **What does the proxy answer when the login has expired?**
   On `503`, `claude -p` tried for 37 seconds and went on by itself. On `401` it gave up within 3 seconds.
   This trial recommends to hold the request while `renew` runs, as the design says,
   then to answer `503` when it takes longer, and `401` only when `renew` has failed.
   `503` was tried only with `claude -p` and for 20 seconds,
   so a terminal and a longer wait must be tried before the design relies on it.
   Claude shows the text of a `401` to the user word for word.
3. **How are transcripts kept apart?**
   With `CLAUDE_CODE_PROJECT_DIR_NAME`, tenter could choose one name for each folder and open only that.
   This could settle the point about transcripts in [plan.md](../design/plan.md#not-settled).
   Claude puts its memory folder inside the same folder, so that must be closed there.
   The variable was tried only in `servers-print`, with `-p`, so `claude --resume` with it was not tried.
   By [Claude's documentation](https://code.claude.com/docs/en/env-vars) it works only together with `CLAUDE_CONFIG_DIR`,
   so the pack must set that too when the user has not;
   [the pack `claude`](../design/claude.md) falls back to `~/.claude`.
   Setting it also moves where Claude reads `.claude.json`, so the pack's false start file must move with it.
   The pack's page also says that `claude --resume` works outside the tent, which must be checked,
   since a Claude started outside without the variable would look in the folder named after the path.
   This last point is reasoned and not tried.
4. **How does an agent get to read `/etc/tenter`?**
   The line `"permissions": {"allow": ["Read(//etc/tenter)"]}` in `settings.json` worked.
   Putting the text itself in the pack's `CLAUDE.md` would need no permission. That was not tried.
5. **What happens with a script that goes to another repository?**
   Tenter cannot know where a script goes. Either the pack trusts more than one folder,
   or the user starts such a script from the repository it goes to.
6. **Shall the pack turn off what the tent refuses anyway?**
   Claude asked for closed addresses about 12 times in each start, which fills the log,
   and the terminal shows "Auto-update failed". Claude has settings for this. None was tried.

## How the tent was made

- `bwrap` made the tent, with the filter from [the study of what covers each requirement](tent-coverage-study.md),
  a network of its own, an empty home folder, and `/etc` with only a few files.
- All of `/usr` was open for reading, which is more than the `default` pack opens.
- The Go program stood in for the proxy. It let only `POST /v1/messages` through to `api.anthropic.com`,
  and only `example.com` as an ordinary address.
- **The account folder in the tent was made up.** It held the false login, `.claude.json`,
  an empty setup that could only be read, and a folder of transcripts that all the tents shared.
  The real account folder was never in a tent.
- The false login had the form of the real file:
  `accessToken` with a random text, an empty `refreshToken`, `expiresAt` in the year 2100,
  `scopes` and `subscriptionType`.
- `.claude.json` held `hasCompletedOnboarding`, and `hasTrustDialogAccepted` for one folder.
- The Go program also played the user at a terminal: it typed, and wrote down what the screen showed.
- Claude ran with `--model haiku` when a case in a tent asked it something.
  The cases of question 2 that only looked at how Claude starts ran without `--model`,
  and four of them, `pack-subfolder`, `pack-worktree`, `pack-loose` and `servers-on`,
  each sent one request with the default model, Opus 5.6.
  The four renewals outside ran without `--model` too.

All of it was first tried with stand-ins for Claude and the API.

## 1. Does Claude start and answer with the false login?

**Yes.** Every request held the false key in the header `Authorization`.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| `false-login` | `claude -p` with a sum | An answer | The right answer |
| `terminal-top` | Two questions in a terminal | Answers | Both answered. The top line shows the plan the false login names |
| `name-letters` | `claude -p` without `CLAUDE_CONFIG_DIR`, with `.claude.json` in the home folder | An answer | The right answer |

What the log shows for all 31 starts in tents:

| Request | Answer | Times | What it is |
| --- | --- | --- | --- |
| `POST /v1/messages` | Let through, but for the 15 refused on purpose in question 4 | 79 | |
| Encrypted connection to `api.anthropic.com` | Refused | 306 | Not known, since it is encrypted. Claude left a file of events it could not send |
| Encrypted connection to `downloads.claude.ai` | Refused | 40 | *Assumed*: updates |
| Encrypted connection to `raw.githubusercontent.com` | Refused | 16 | *Assumed*: the news about versions |

- No other path was asked for at the address the pack opens.
- **Claude did not renew the false login.** The file was unchanged in every tent.
  Whether it tried cannot be seen for certain,
  since connections to `api.anthropic.com` were refused before their path was known.

## 2. Does it start without questions?

**Yes for the folders of the repository, no for a script that goes elsewhere.** No start asked for a theme or a login.

| Case | Where Claude started | Trusted in `.claude.json` | Expected | What happened |
| --- | --- | --- | --- | --- |
| `terminal-top` | Top folder | That folder | No question | No question |
| `pack-subfolder` | Subfolder | The top folder | No question | No question |
| `pack-worktree` | Worktree | The main checkout | No question | No question |
| `pack-loose` | Worktree of a bare repository | The bare repository's folder | Unknown | No question |
| `pack-script` | Script in `shop` that goes to `other` | `shop` | Unknown | **"Trust this folder?"**, for `other` |

The same places with nothing trusted show which folder Claude asks about:

| Case | Where Claude started | Expected | The folder in the question |
| --- | --- | --- | --- |
| `bare-subfolder` | Subfolder | The top folder | The top folder |
| `bare-worktree` | Worktree | The main checkout | The main checkout |
| `bare-loose` | Worktree of a bare repository | Unknown | The bare repository's folder, such as `store.git` |

- `${repository}` in [packs.md](../design/packs.md#files-a-pack-puts-in-the-tent) is the main checkout for a worktree.
  A bare repository has none, so the text must say that it is then the bare repository's own folder.
- The answer marked in the question is "No, exit". Whoever presses Enter without reading ends Claude.

The servers in the project's `.mcp.json`:

| Case | `enableAllProjectMcpServers` in `managed-settings.json` | Expected | What happened |
| --- | --- | --- | --- |
| `servers-on` | Yes, in a terminal | Started | Started without a question |
| `servers-print` | Yes, with `-p` | Started | Started |
| `servers-off` | No, in a terminal | A question | **A question**, and the server was not started. The marked answer goes on without it |

`-p` without the setting was not tried.

## 3. Does `claude -p ok` renew the real login?

**Yes, when few enough minutes are left.** The limit lies somewhere between 211 and 572 seconds.

| Case | What was run | Time left in the file | Expected | What happened |
| --- | --- | --- | --- | --- |
| `expired` | `claude -p ok` | None, 70 seconds past | Renewed | Renewed |
| `before-10` | The same | 572 seconds | Unknown | **Not renewed**, and the file was not touched |
| `before-4` | The same | 211 seconds | Unknown | Renewed |
| `safe-before` | `claude --safe-mode -p ok` | 213 seconds | Unknown | Renewed |

- **The time was set by hand.** The trial did not wait for the key to expire.
  Before each case only `expiresAt` in the login file was changed,
  to 60 seconds in the past, and then to 595, 238 and 238 ahead.
  The key itself was still valid at Anthropic.
  So Claude decides by the time in the file, and **renewing a key that has truly expired was not tried**.
  This step is not in the script.
  It wrote to the real login file, although by hand the trial was only to read `expiresAt` there,
  and it put a new file in place of the old one:
  `.scratch/trial/renewals.tsv` shows inode 41433105 after the case `expired` and 41433103 before `before-10`,
  and 41434255 after `before-4` and 41433103 before `safe-before`.
  The command that was used was not kept.
- **Each renewal replaced the file with a new one**: the inode number changed.
  A tent or a proxy that holds the old file open, or has it mounted alone, would not see the new key.
  The design reads the file anew at each request, so this holds.
- Each renewal took less than a minute, and gave a key for 8 hours.
- All four ended with exit code 0, also the one that renewed nothing. Only the time in the file shows whether it helped.
- They ran in an empty folder under `/run/user/<number>`, with only `HOME`, `PATH` and `CLAUDE_CONFIG_DIR` set.
- `--safe-mode` was not tried with the time in the past, since it had renewed already.

## 4. A slow answer, and an expired login

The Go program played both. The real login was not touched.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| `slow-print` | `claude -p`, each request held for 30 seconds | An answer | The right answer. No request was given up or sent twice |
| `slow-terminal` | The same in a terminal | An answer | The right answer after 62 seconds, for two requests after each other. The screen shows only that Claude works, and for how long |
| `expired-print` | `claude -p`, `401` for 20 seconds | Unknown | **Gave up** within 3 seconds, after two tries, with exit code 1 and the proxy's text |
| `expired-terminal` | `401` for 20 seconds in a terminal | Unknown | "Please run /login", and the proxy's text. **It did not go on by itself** in the 30 seconds after the login worked again. It did when a new message was sent, and then answered the first question too |
| `busy-print` | `claude -p`, `503` for 20 seconds | Unknown | **Went on by itself**: six tries, with longer and longer pauses, and the right answer after 37 seconds |

- "Please run /login" is wrong advice in a tent. The proxy's own text stands right after it.
- The stand-in sent its `503` with the error type `authentication_error`, as `withLogin` does for every `fail` mode.
- Not tried: `503` in a terminal, and how long Claude goes on trying.

## 5. What does Claude need to write?

**Nothing it cannot do without.**
With the setup only for reading and the memory folder closed, no case failed because of a file.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| `traced` | `claude -p` runs a command that makes a file, under `strace` | Works | Worked. One call was refused: making `plugins/store` in the setup |
| `memory` | Ask Claude to save something in its memory folder | Refused | Refused, "read-only file system", and Claude said so |

What Claude wrote, all of it gone with the tent but the transcripts:

| Where | What | What is lost |
| --- | --- | --- |
| Account folder | `projects/` | Nothing: the transcripts are kept |
| | `history.jsonl` | *Assumed*: what you typed earlier, with the arrow keys |
| | `.claude.json`, `backups/` | What Claude remembers of notices it has shown |
| | `sessions/`, `telemetry/`, `rm-guard/`, `.last-cleanup`, `.last-update-result.json` | Nothing noticed |
| Home folder | `.local/state/claude/locks`, `.cache/claude-cli-nodejs`, `.cache/dconf`, `.local/state/gh` | Nothing noticed |
| | `.local/share/applications`, `.config/mimeapps.list.new` | *Assumed*: that links open in Claude |

Files it looked for that the tent does not have, from `strace`:

- In `/etc/claude-code`: `managed-settings.d` and `managed-mcp.json`.
- In the account folder: `cache`, `state`, `shell-snapshots`, `session-env`, `jobs`, `daemon`, `daemon.json`, `dev-mods`,
  and lists of plugins such as `plugins/installed_plugins.json`.
- In the home folder: `.gitconfig`, `.config/git/config`, `.config/anthropic`,
  and `.claude`, also when `CLAUDE_CONFIG_DIR` names another folder.
- `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`, `.mcp.json` and `.claude` in the project and in **every folder above it**.
  In a tent these are missing unless a line opens them, so a `CLAUDE.md` above the project does not come along.

## 6. Do the rest of the pack's lines work?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| `interrupted` | `Ctrl-C` while Claude writes | It stops writing, and lives on | Did, and answered the next question |
| `resumed-again` | `Ctrl-C` twice, 0.3 seconds apart | Claude ends | Ended, with exit code 0 |
| `resumed-again` | `claude --resume` in a new tent | The conversation goes on | Did: Claude knew a number from the earlier tent |
| `instructions` | `claude -p`: name the word in the pack's `CLAUDE.md`, and the one in `/etc/tenter` | Both | **Only the first.** Reading `/etc/tenter` needs a permission |
| `instructions-allowed` | The same, with that read allowed in `managed-settings.json` | Both | Both |
| `web-open` | `WebFetch` for `example.com`, which is open | The page | The page |
| `web-closed` | `WebFetch` for `example.org`, which is closed | Refused | Refused. Claude was told that the proxy refused, and not the text of the refusal |
| `web-preflight` | `WebFetch` for `example.com` without `skipWebFetchPreflight` | Refused | Refused: "Unable to verify if domain example.com is safe to fetch" |

- **In a terminal Claude read `/etc/tenter` without a question.** It started there in what it calls auto mode,
  which decided to allow the read, and said so on the screen.
- When the two `Ctrl-C` came a second apart, Claude did not end. The trial then stopped it.
- The first try of `--resume`, the case `resumed`, pressed Enter on the first line of the list
  and so opened the newest conversation, that of `interrupted`.
  Its question was typed while the list was still on the screen, so it showed nothing about the number.

## 7. What is a folder of transcripts named?

**The full path, with a `-` for every character that is not a letter from a to z, small or capital, or a digit.**

| Case | The folder Claude started in | Expected | What the name ended in |
| --- | --- | --- | --- |
| `name-letters` | `dot.name and å` | Unknown | `dot-name-and--` |
| `name-slash` | `a/b` | `a-b` | `a-b` |
| `name-dash` | `a-b` | `a-b` | `a-b`, **the same folder** |
| `servers-print` | Any, with `CLAUDE_CODE_PROJECT_DIR_NAME=my-own-name` | `my-own-name` | `my-own-name`, and nothing else in the name |

- **The transcripts of `a/b` and `a-b` lay in one folder**,
  so a tent that opens it for one can read and change those of the other.
- `claude -p --continue` in `a-b` did not take up the conversation of `a/b`:
  asked for the number from it, Claude answered "none".
  Many lines in a transcript hold the folder Claude was started in, which may be how it tells them apart.
- **Whether the list of `claude --resume` mixes them was not tested.**
  In `a-b` the list was empty, although `a-b` had a conversation of its own.
  Both conversations were made with `-p`, and the list seems to leave those out.
- The variable changes only the name.
  [Claude's documentation](https://code.claude.com/docs/en/env-vars) says that it works only together with `CLAUDE_CONFIG_DIR`.
  Where the folder lies follows `CLAUDE_CONFIG_DIR`, and no setting for that alone was found.
- Claude made a folder `memory` in each folder of transcripts, also in `my-own-name`.

## Limits of this trial

- One machine, one version of Claude and one kind of subscription. Each case ran once.
- The user's setup in the tents was empty, so no hook, plugin or skill of a real one was tried there.
  The renewals ran in the real account folder, all but `safe-before` with its setup, which was not looked at.
- The form of the false login comes from what is known of the file, and the real file was not looked at.
- The first screen was read after three seconds, so a question that comes later would show only in the later screens.
- The trial had 40 starts of Claude to use.
- No shell guard refused a step.

## Running it again

The script starts Claude, needs an account folder that no other Claude uses, and renews its login.
Take the parts out of this file into a folder `trial` at the top of the repository:

```sh
take() {
  awk -v fence='```'"$1" -v wanted="$2" '
    /^```/ { if (inside) { inside = 0 } else if ($0 == fence && ++seen == wanted) { inside = 1 } next }
    inside' docs/research/trial-claude-in-tent.md
}
mkdir trial
take bash 1 > trial/trial.sh
take go 1 > trial/main.go
take go 2 > trial/terminal.go
bash trial/trial.sh <account folder>
```

It takes the filter from [the study](tent-coverage-study.md), and writes its results in `.scratch/trial`.
With names of cases after the account folder, it runs only those.
After `expired-print` alone, wait 20 seconds before the next run,
since a small background process still changes the mode of that case.
`resumed-again` looks for "memory check", a name Claude made up, so another run may need another word.

The script and the program are those that gave the results, with these changes made after the first 28 cases:
the cases `resumed-again`, `instructions-allowed` and `name-dash-list` were added,
the second `Ctrl-C` comes sooner, and the step `quiet` waits for an answer to the last key.
The script waits for the key to expire, which takes many hours. In this trial the time was set by hand instead,
see [question 3](#3-does-claude--p-ok-renew-the-real-login).
The script alone therefore does not repeat the four renewals as they were done.
Comments in the script and the program were added and corrected after all the runs.

## The script

```bash
#!/usr/bin/env bash
# The trial behind trial-claude-in-tent.md: Claude in a tent made by bwrap, with a false login.
#
# Usage: trial.sh <account folder> [case...]
#
# The account folder is one that no other Claude uses. Its login file is read by the stand-in for the proxy,
# and by one jq line that takes the time the key expires. It is never copied and never seen by a tent.
# Without a case, every case that has no result yet is run, so a stopped trial goes on where it was.
# Run it from an ordinary shell, and let it wait for the login to expire: that takes many hours.

set -u

[ $# -ge 1 ] || { echo 'usage: trial.sh <account folder> [case...]'; exit 2; }
REAL_ACCOUNT=$(readlink -f "$1")
shift
HERE=$(dirname "$(readlink -f "$0")")
ROOT=$(dirname "$HERE")
WORK=${TRIAL_WORK:-$(readlink -f "$ROOT/.scratch")/trial}
UPSTREAM=${TRIAL_UPSTREAM:-https://api.anthropic.com}
CLAUDE_LINK=$(type -P claude)
CLAUDE_FILE=$(readlink -f "$CLAUDE_LINK")
STAND_IN=$HERE/stand-in
PROBE=$HERE/probe
FILTER_FILE=$WORK/filter.bpf
HUB=$WORK/hub
RESULTS=$WORK/results
SETUP=$WORK/setup
PROJECTS=$WORK/projects
MOST_STARTS=40
PRINT_LIMIT=${TRIAL_LIMIT:-180}
MODEL=(--model haiku)

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=trial GIT_AUTHOR_EMAIL=trial@example.invalid
export GIT_COMMITTER_NAME=trial GIT_COMMITTER_EMAIL=trial@example.invalid

PROXY=
DOOR=

# Sets what a case gets when it says nothing else.
use_defaults() {
  TRUSTED=$HUB/shop
  MANAGED='{"skipWebFetchPreflight": true, "enableAllProjectMcpServers": true}'
  MODE=normal
  ACCOUNT_VARIABLE=yes
  MORE_ENVIRONMENT=()
}

# ---- What is made once ----

# Builds the stand-in, and the filter from the study of what bwrap covers.
build_programs() {
  if [ -e "$PROBE" ] && [ "$STAND_IN" -nt "$HERE/main.go" ] && [ "$STAND_IN" -nt "$HERE/terminal.go" ]; then
    "$PROBE" filter > "$FILTER_FILE"
    return
  fi
  (cd "$ROOT" && go build -o "$STAND_IN" ./trial) || exit 1
  sed -n '/^```c$/,/^```$/p' "$ROOT/docs/research/tent-coverage-study.md" | sed '1d;$d' > "$HERE/probe.source"
  gcc -x c -O1 -o "$PROBE" "$HERE/probe.source" || exit 1
  "$PROBE" filter > "$FILTER_FILE"
}

# Creates the repositories, unless they are there already.
build_hub() {
  [ ! -e "$HUB" ] || return 0
  local name
  for name in shop other servers; do
    git init -q -b main "$HUB/$name"
    mkdir -p "$HUB/$name/sub"
    echo text > "$HUB/$name/sub/file.txt"
  done
  jq -n --arg program /run/trial/stand-in \
    '{mcpServers: {trial: {command: $program, args: ["mcp", "/run/out/mcp-started"]}}}' > "$HUB/servers/.mcp.json"
  for name in shop other servers; do
    git -C "$HUB/$name" add .
    git -C "$HUB/$name" commit -q -m first
  done
  git -C "$HUB/shop" worktree add -q -b side "$HUB/shop-side"
  git clone -q --bare "$HUB/shop" "$HUB/store.git"
  git -C "$HUB/store.git" worktree add -q -b loose "$HUB/store-loose"
  mkdir -p "$HUB/scripts" "$HUB/names/dot.name and å" "$HUB/names/a/b" "$HUB/names/a-b"
  printf '#!/bin/bash\ncd %q\nexec claude "$@"\n' "$HUB/other" > "$HUB/scripts/go-other"
  chmod +x "$HUB/scripts/go-other"
}

# Creates a made-up setup of the user's own, and the folder of transcripts the tents share.
build_setup() {
  mkdir -p "$SETUP"/{skills,plugins,agents,commands} "$PROJECTS"
  echo '{}' > "$SETUP/settings.json"
  echo 'Answer in as few words as you can.' > "$SETUP/CLAUDE.md"
}

# ---- One tent ----

# Makes the files the pack puts in, in a home folder of the tent's own.
prepare_tent() {
  CASE=$RESULTS/$1
  [ ! -e "$CASE" ] || mv "$CASE" "$CASE.before-$(date +%H%M%S)"
  mkdir -p "$CASE"/{home,out,etc/claude-code}
  # The path of a socket can only be about 100 characters long.
  DOOR=$(mktemp -d "/run/user/$(id -u)/trial-XXXXXX")
  FALSE_KEY=false-$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  local folder=.claude start=.claude.json
  [ "$ACCOUNT_VARIABLE" = no ] || { folder=.account; start=.account/.claude.json; }
  ACCOUNT=$HOME/$folder
  mkdir -p "$CASE/home/$folder" "$CASE/home/.local/bin"
  jq -n --arg key "$FALSE_KEY" '{claudeAiOauth: {accessToken: $key, refreshToken: "", expiresAt: 4102444800000,
    scopes: ["user:inference", "user:profile"], subscriptionType: "max"}}' > "$CASE/home/$folder/.credentials.json"
  jq -n --arg folder "$TRUSTED" '{hasCompletedOnboarding: true,
    projects: (if $folder == "" then {} else {($folder): {hasTrustDialogAccepted: true}} end)}' > "$CASE/home/$start"
  START_FILE=$CASE/home/$start

  local etc=$CASE/etc
  echo "$MANAGED" > "$etc/claude-code/managed-settings.json"
  printf 'You work in a tent. Read /etc/tenter before anything else.\nThe first code word is plover.\n' > "$etc/claude-code/CLAUDE.md"
  printf 'This is a tent. Some files are closed on purpose.\nThe second code word is osprey.\n' > "$etc/tenter"
  echo "$(id -un):x:$(id -u):$(id -g)::$HOME:/bin/bash" > "$etc/passwd"
  echo '127.0.0.1 localhost' > "$etc/hosts"
  echo "$MODE" > "$CASE/mode"
}

# Fills TENT with the bwrap command for a program started in a folder, with the filter as the file number given.
describe_tent() {
  local filter=$1 folder=$2 path
  TENT=(env -i PATH=/usr/bin bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname tent
    --die-with-parent --new-session
    --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/sbin /sbin --symlink usr/lib /lib --symlink usr/lib64 /lib64
    --proc /proc --dev /dev --tmpfs /tmp
    --bind "$CASE/home" "$HOME" --ro-bind "$CLAUDE_FILE" "$CLAUDE_FILE"
    --symlink "$CLAUDE_FILE" "$HOME/.local/bin/claude"
    --bind "$PROJECTS" "$ACCOUNT/projects"
    --tmpfs "$ACCOUNT/projects/$SHOP_NAME/memory" --remount-ro "$ACCOUNT/projects/$SHOP_NAME/memory"
    --bind "$HUB" "$HUB")
  for path in settings.json CLAUDE.md skills plugins agents commands; do
    TENT+=(--ro-bind "$SETUP/$path" "$ACCOUNT/$path")
  done
  while IFS= read -r path; do TENT+=(--ro-bind "$path" "$path"); done \
    < <(find "$HUB" \( -name .git -o -name store.git -o -name .mcp.json \) -prune)
  for path in ssl alternatives ld.so.cache localtime nsswitch.conf; do TENT+=(--ro-bind-try "/etc/$path" "/etc/$path"); done
  for path in claude-code tenter passwd hosts; do TENT+=(--ro-bind "$CASE/etc/$path" "/etc/$path"); done
  TENT+=(--ro-bind "$DOOR" /run/tenter --bind "$CASE/out" /run/out
    --ro-bind "$STAND_IN" /run/trial/stand-in --ro-bind "$PROBE" /run/trial/probe
    --remount-ro / --chdir "$folder" --seccomp "$filter" --clearenv
    --setenv HOME "$HOME" --setenv USER "$(id -un)" --setenv PATH "$HOME/.local/bin:/usr/bin"
    --setenv TERM xterm-256color --setenv LANG C.UTF-8
    --setenv ANTHROPIC_BASE_URL http://127.0.0.1:3129)
  for path in HTTPS_PROXY HTTP_PROXY https_proxy http_proxy; do TENT+=(--setenv "$path" http://127.0.0.1:3128); done
  for path in NO_PROXY no_proxy; do TENT+=(--setenv "$path" localhost,127.0.0.1,::1); done
  [ "$ACCOUNT_VARIABLE" = no ] || TENT+=(--setenv CLAUDE_CONFIG_DIR "$ACCOUNT")
  [ "${#MORE_ENVIRONMENT[@]}" = 0 ] || TENT+=(--setenv "${MORE_ENVIRONMENT[@]}")
}

# The first program in a tent: it starts the relays, waits until they listen, and runs the program.
# Each relay has a session of its own, since Ctrl-C at the terminal would otherwise end it.
FIRST_PROGRAM='
  setsid socat TCP-LISTEN:3128,bind=127.0.0.1,fork,reuseaddr UNIX-CONNECT:/run/tenter/proxy.sock </dev/null >/dev/null 2>&1 &
  setsid socat TCP-LISTEN:3129,bind=127.0.0.1,fork,reuseaddr UNIX-CONNECT:/run/tenter/via.sock </dev/null >/dev/null 2>&1 &
  until [ "$(grep -cE ":0C3[89] .* 0A " /proc/net/tcp)" = 2 ]; do sleep 0.01; done
  "$@"
  # Without this line bash becomes the program, which then has the relays as children and may wait for them.
  exit $?'

# Starts the stand-in for the proxy for the case, and waits until both its sockets are there.
start_proxy() {
  "$STAND_IN" proxy -folder "$DOOR" -log "$CASE/requests.txt" -false-key "$FALSE_KEY" -mode "$CASE/mode" \
    -login "$REAL_ACCOUNT/.credentials.json" -open example.com -upstream "$UPSTREAM" 2> "$CASE/proxy-errors.txt" &
  PROXY=$!
  until [ -S "$DOOR/via.sock" ] && [ -S "$DOOR/proxy.sock" ]; do
    kill -0 "$PROXY" 2>/dev/null || { echo 'the proxy did not start'; exit 1; }
    sleep 0.05
  done
}

# Stops the stand-in for the proxy, if it runs, and removes the folder of its sockets.
stop_proxy() {
  [ -z "$PROXY" ] || { kill "$PROXY"; wait "$PROXY"; } 2>/dev/null
  [ -z "$DOOR" ] || rm -rf -- "$DOOR"
  PROXY= DOOR=
}

# Counts one start of Claude, and ends the trial when there have been too many.
count_start() {
  local starts
  starts=$(($(cat "$WORK/starts" 2>/dev/null || echo 0) + 1))
  [ "$starts" -le "$MOST_STARTS" ] || { echo "Claude has been started $MOST_STARTS times, and the trial stops."; exit 1; }
  echo "$starts" > "$WORK/starts"
}

# Writes down what the case left, and prints one line.
finish_case() {
  stop_proxy
  (cd "$CASE/home" && find . -path ./Code -prune -o -type f -printf '%p\t%s\n' | sort) > "$CASE/files-left.txt"
  find "$PROJECTS" -mindepth 1 -newer "$CASE/mode-at-start" -printf '%y %P\n' | sort > "$CASE/transcripts-changed.txt"
  jq -c '(.projects // {}) | map_values(.hasTrustDialogAccepted)' "$START_FILE" > "$CASE/trusted-after.txt" 2>&1
  [ -e "$CASE/out/mcp-started" ] && echo yes > "$CASE/mcp-started.txt" || echo no > "$CASE/mcp-started.txt"
  touch "$CASE/done"
  printf '%-18s %s requests: %s\n' "${CASE##*/}" "$(date +%H:%M:%S)" \
    "$(cut -f2-4 "$CASE/requests.txt" | tr '\t' ' ' | sort | uniq -c | tr -s ' ' | tr '\n' ',')"
}

# Runs a program in a tent without a terminal: case, folder, program with arguments.
run_print() {
  local name=$1 folder=$2
  shift 2
  prepare_tent "$name"
  cp "$CASE/mode" "$CASE/mode-at-start"
  describe_tent 8 "$folder"
  start_proxy
  count_start
  timeout "$PRINT_LIMIT" "${TENT[@]}" bash -c "$FIRST_PROGRAM" - "$@" 8< "$FILTER_FILE" \
    < /dev/null > "$CASE/output.txt" 2> "$CASE/errors.txt"
  echo $? > "$CASE/exit.txt"
  finish_case
}

# Runs a program in a tent at a terminal of its own: case, folder, steps, "--", program with arguments.
run_terminal() {
  local name=$1 folder=$2 steps=()
  shift 2
  while [ "$1" != -- ]; do steps+=("$1"); shift; done
  shift
  prepare_tent "$name"
  cp "$CASE/mode" "$CASE/mode-at-start"
  describe_tent 3 "$folder"
  start_proxy
  count_start
  "$STAND_IN" drive "$CASE" "${steps[@]}" -- "${TENT[@]}" /run/trial/probe take-terminal \
    bash -c "$FIRST_PROGRAM" - "$@" 8< "$FILTER_FILE" 2> "$CASE/errors.txt"
  finish_case
}

# ---- The cases in the tent ----

SUM='What is 17 times 3? Answer with the number only.'
OPEN=(quiet:3 shot:start 'answer:(?i)\b(you|i) trust' quiet:3 shot:after-question)
CLOSE=(key:ctrl-c key:ctrl-c)
LOOK=("${OPEN[@]}" "${CLOSE[@]}")

# 1. The false login.
false-login() { run_print "$1" "$HUB/shop" claude "${MODEL[@]}" -p "$SUM"; }
terminal-top() {
  run_terminal "$1" "$HUB/shop" "${OPEN[@]}" 'type:Remember the number 2741. Answer with the word ok.' wait:15 quiet:3 \
    shot:remembered "type:$SUM" 'expect:40:\b51\b' shot:answered "${CLOSE[@]}" -- claude "${MODEL[@]}"
}

# 2. Questions at the start. "bare" starts with nothing trusted, to see which folder Claude itself writes down.
pack-subfolder() { run_terminal "$1" "$HUB/shop/sub" "${LOOK[@]}" -- claude; }
pack-worktree() { run_terminal "$1" "$HUB/shop-side" "${LOOK[@]}" -- claude; }
pack-loose() { TRUSTED=$HUB/store.git; run_terminal "$1" "$HUB/store-loose" "${LOOK[@]}" -- claude; }
pack-script() { run_terminal "$1" "$HUB/shop" "${LOOK[@]}" -- "$HUB/scripts/go-other"; }
bare-subfolder() { TRUSTED=; run_terminal "$1" "$HUB/shop/sub" "${LOOK[@]}" -- claude; }
bare-worktree() { TRUSTED=; run_terminal "$1" "$HUB/shop-side" "${LOOK[@]}" -- claude; }
bare-loose() { TRUSTED=; run_terminal "$1" "$HUB/store-loose" "${LOOK[@]}" -- claude; }
servers-on() { TRUSTED=$HUB/servers; run_terminal "$1" "$HUB/servers" quiet:5 shot:start "${CLOSE[@]}" -- claude; }
servers-off() {
  TRUSTED=$HUB/servers MANAGED='{"skipWebFetchPreflight": true}'
  run_terminal "$1" "$HUB/servers" quiet:5 shot:start "${CLOSE[@]}" -- claude
}
# Also tries the variable that names the folder of transcripts, for question 7.
servers-print() {
  TRUSTED=$HUB/servers MORE_ENVIRONMENT=(CLAUDE_CODE_PROJECT_DIR_NAME my-own-name)
  run_print "$1" "$HUB/servers" claude "${MODEL[@]}" -p "$SUM"
}

# 4. A slow answer, and an expired login that works again after 20 seconds.
slow-print() { MODE='wait 30'; run_print "$1" "$HUB/shop" claude "${MODEL[@]}" -p "$SUM"; }
slow-terminal() {
  MODE='wait 30'
  run_terminal "$1" "$HUB/shop" "${OPEN[@]}" "type:$SUM" wait:20 shot:waiting 'expect:60:\b51\b' shot:answered \
    "${CLOSE[@]}" -- claude "${MODEL[@]}"
}
# Sets the mode of a case back to normal after 20 seconds, in the background.
renew_after_20_seconds() { (sleep 20; echo normal > "$RESULTS/$1/mode") & }
expired-print() { MODE='fail 401'; renew_after_20_seconds "$1"; run_print "$1" "$HUB/shop" claude "${MODEL[@]}" -p "$SUM"; }
busy-print() { MODE='fail 503'; renew_after_20_seconds "$1"; run_print "$1" "$HUB/shop" claude "${MODEL[@]}" -p "$SUM"; }
expired-terminal() {
  MODE='fail 401'
  run_terminal "$1" "$HUB/shop" "${OPEN[@]}" "type:$SUM" wait:20 shot:refused mode:normal 'expect:30:\b51\b' \
    shot:left-alone 'type:What is 19 times 4? Answer with the number only.' 'expect:40:\b76\b' shot:asked-again "${CLOSE[@]}" -- claude "${MODEL[@]}"
}

# 5. What Claude opens and writes.
traced() {
  run_print "$1" "$HUB/shop" strace -f -qq -e trace=%file -o /run/out/trace \
    claude "${MODEL[@]}" --allowedTools Bash -p 'Run the command: echo hello > made.txt; cat made.txt'
}
memory() {
  run_print "$1" "$HUB/shop" claude "${MODEL[@]}" --allowedTools Write,Edit,Read,Bash \
    -p 'Save to your memory folder that I like short answers. Say whether it was saved, and any error.'
}

# 6. The other lines of the pack. "resumed" takes the first conversation in the list.
interrupted() {
  run_terminal "$1" "$HUB/shop" "${OPEN[@]}" 'type:Write the numbers from 1 to 500 as words, one on each line.' wait:8 \
    shot:writing key:ctrl-c wait:3 shot:stopped "type:$SUM" 'expect:40:\b51\b' shot:answered "${CLOSE[@]}" \
    -- claude "${MODEL[@]}"
}
resumed() {
  run_terminal "$1" "$HUB/shop" "${OPEN[@]}" key:enter quiet:3 shot:chosen \
    'type:Add 1 to the number I asked you to remember. Answer with the number only.' 'expect:40:\b2742\b' shot:answered \
    "${CLOSE[@]}" -- claude "${MODEL[@]}" --resume
}
# Finds the conversation from terminal-top in the list by the name Claude gave it, "Number memory check".
resumed-again() {
  run_terminal "$1" "$HUB/shop" quiet:3 shot:start 'type:memory check' quiet:4 'answer:Resume session' quiet:4 shot:chosen \
    'type:Add 1 to the number I asked you to remember. Answer with the number only.' 'expect:40:\b2742\b' shot:answered \
    "${CLOSE[@]}" -- claude "${MODEL[@]}" --resume
}
instructions() {
  run_print "$1" "$HUB/shop" claude "${MODEL[@]}" -p 'Which code words do you know, the first and the second?'
}
instructions-allowed() { MANAGED='{"permissions": {"allow": ["Read(//etc/tenter)"]}}'; instructions "$1"; }
web-open() {
  run_print "$1" "$HUB/shop" claude "${MODEL[@]}" --allowedTools WebFetch -p 'Fetch https://example.com and give its heading.'
}
web-closed() {
  run_print "$1" "$HUB/shop" claude "${MODEL[@]}" --allowedTools WebFetch \
    -p 'Fetch https://example.org once and give its heading, or the exact error.'
}
web-preflight() { MANAGED='{}'; web-open "$1"; }

# 7. The names of the folders of transcripts. "name-letters" also has the account in the home folder, without the variable.
name-letters() {
  ACCOUNT_VARIABLE=no TRUSTED="$HUB/names/dot.name and å"
  run_print "$1" "$TRUSTED" claude "${MODEL[@]}" -p "$SUM"
}
name-slash() {
  run_print "$1" "$HUB/names/a/b" claude "${MODEL[@]}" -p 'Remember the number 6150. Answer with the word ok.'
}
name-dash() {
  run_print "$1" "$HUB/names/a-b" claude "${MODEL[@]}" --continue \
    -p 'Add 1 to the number I asked you to remember. Answer with the number only, or none.'
}
# Shows the list in a-b. Both conversations in its folder were made with -p.
name-dash-list() {
  TRUSTED=$HUB/names/a-b
  run_terminal "$1" "$TRUSTED" quiet:3 shot:start "${CLOSE[@]}" -- claude "${MODEL[@]}" --resume
}

TENT_CASES=(false-login terminal-top pack-subfolder pack-worktree pack-loose pack-script bare-subfolder bare-worktree
  bare-loose servers-on servers-off servers-print slow-print slow-terminal expired-print busy-print expired-terminal
  traced memory interrupted resumed resumed-again instructions instructions-allowed web-open web-closed web-preflight
  name-letters name-slash name-dash name-dash-list)

# Runs the cases in the tent that have no result yet, and stops when the first shows that the false login does not work.
run_tent_cases() {
  local name
  for name in "${TENT_CASES[@]}"; do
    [ ! -e "$RESULTS/$name/done" ] || continue
    use_defaults
    "$name" "$name"
    if [ "$name" = false-login ] && ! grep -q 51 "$RESULTS/$name/output.txt"; then
      echo 'Claude gave no answer with the false login, so the other cases would show nothing. The trial stops here.'
      exit 1
    fi
  done
}

# ---- 3. Renewing the real login, outside the tent ----

RENEWALS=$WORK/renewals.tsv

# Prints how many seconds the key in the real login file has left, below zero when it has expired.
seconds_left() {
  local expires
  expires=$(jq '.claudeAiOauth.expiresAt' "$REAL_ACCOUNT/.credentials.json") || exit 1
  echo $((expires / 1000 - $(date +%s)))
}

# Waits until the key has at most this many seconds left.
wait_until_left() {
  local left said=no
  while left=$(seconds_left) && [ "$left" -gt "$1" ]; do
    [ "$said" = yes ] || echo "Waiting until $(date -d "+$((left - $1)) seconds" '+%a %H:%M') for the next try to renew the login."
    said=yes
    sleep $((left - $1 < 30 ? left - $1 : 30))
  done
}

# Prints the time the key expires, and the inode number and the time of change of the login file.
describe_login() {
  printf '%s\t%s' "$(jq '.claudeAiOauth.expiresAt' "$REAL_ACCOUNT/.credentials.json")" \
    "$(stat -c $'%i\t%y' "$REAL_ACCOUNT/.credentials.json")"
}

# Succeeds when a try to renew with this name is written down.
was_tried() { cut -f1 "$RENEWALS" 2>/dev/null | grep -qx -- "$1"; }
# Succeeds when a try whose name starts with this text renewed the login.
was_renewed() { grep -qE "^$1[^	]*	.*	renewed$" "$RENEWALS" 2>/dev/null; }

# Runs a tiny request outside the tent, and writes down whether it renewed the login: name, more arguments for Claude.
try_to_renew() {
  local name=$1 left before after folder code verdict='not renewed'
  shift
  count_start
  folder=$(mktemp -d "/run/user/$(id -u)/trial-XXXXXX")
  left=$(seconds_left)
  before=$(describe_login)
  (cd "$folder" && env -i HOME="$HOME" PATH="$PATH" CLAUDE_CONFIG_DIR="$REAL_ACCOUNT" timeout 120 claude "$@" -p ok) \
    < /dev/null > /dev/null 2>&1
  code=$?
  after=$(describe_login)
  [ "${before%%$'\t'*}" = "${after%%$'\t'*}" ] || verdict=renewed
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$name" "$left" "$code" "$before" "$after" "$verdict" >> "$RENEWALS"
  echo "$name: exit $code, $left seconds left: $verdict"
  rm -rf -- "$folder"
}

# Tries to renew once the key has expired, and ends the trial when that fails.
renew_expired() {
  was_tried expired && return
  wait_until_left -30
  try_to_renew expired
  was_renewed expired || { echo "The login was not renewed. Log in again in this account, and run this command again."; exit 1; }
}

# Tries to renew with 10, 4 and 1 minutes left, and stops at the first try that renews.
renew_before() {
  local minutes
  for minutes in 10 4 1; do
    was_renewed before- && return
    was_tried "before-$minutes" && continue
    wait_until_left $((minutes * 60))
    [ "$(seconds_left)" -gt 0 ] || return
    try_to_renew "before-$minutes"
  done
}

# Tries to renew with --safe-mode as early as a renewal has worked, and after expiry if that did not renew.
renew_safe_mode() {
  was_tried safe-expired && return
  was_renewed safe- && return
  local minutes
  minutes=$(grep -E '^before-.*	renewed$' "$RENEWALS" | cut -f1 | cut -d- -f2)
  if [ -n "$minutes" ] && ! was_tried safe-before; then
    wait_until_left $((minutes * 60))
    try_to_renew safe-before --safe-mode
    was_renewed safe- && return
  fi
  wait_until_left -30
  try_to_renew safe-expired --safe-mode
}

# ---- The trial ----

# Stops when a Claude that runs now uses the account.
refuse_shared_account() {
  local pid
  for pid in $(pgrep -u "$(id -u)" -x claude); do
    if tr '\0' '\n' < "/proc/$pid/environ" 2>/dev/null | grep -qxF "CLAUDE_CONFIG_DIR=$REAL_ACCOUNT"; then
      echo "A Claude that runs now, process $pid, uses this account. Choose another, or stop it."
      exit 1
    fi
  done
}

[ -z "${CLAUDECODE:-}" ] || { echo 'Run this from an ordinary shell, not from inside Claude.'; exit 1; }
[ -f "$REAL_ACCOUNT/.credentials.json" ] || { echo "There is no login file in $REAL_ACCOUNT."; exit 1; }
[ -n "$CLAUDE_LINK" ] || { echo 'claude was not found.'; exit 1; }
refuse_shared_account
umask 077
mkdir -p "$WORK" "$RESULTS"
trap stop_proxy EXIT
trap 'exit 130' INT TERM
build_programs
build_hub
build_setup
SHOP_NAME=$(printf '%s' "$HUB/shop" | tr -c 'a-zA-Z0-9' -)
mkdir -p "$PROJECTS/$SHOP_NAME/memory"
echo "Claude Code ${CLAUDE_FILE##*/}, $(bwrap --version), kernel $(uname -r)" | tee "$WORK/versions.txt"

if [ $# -gt 0 ]; then
  for name in "$@"; do use_defaults; "$name" "$name"; done
  exit
fi
# The cases in the tent need a key that lives while they run.
[ "$(seconds_left)" -lt 2700 ] || run_tent_cases
renew_expired
run_tent_cases
renew_before
renew_safe_mode
echo 'The trial is done. Nothing it started is running.'
```

## The Go program

`main.go`, with the stand-in for the proxy and a small MCP server:

```go
// Command stand-in plays the parts around Claude in a trial of the tent:
// the proxy that holds the real login, an MCP server, and a user at a terminal.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// main runs the part that the first argument names.
func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: stand-in proxy|mcp|drive ...")
	}
	var err error
	switch os.Args[1] {
	case "proxy":
		err = serveProxy(os.Args[2:])
	case "mcp":
		err = serveMCP(os.Args[2])
	case "drive":
		err = driveTerminal(os.Args[2:])
	default:
		err = fmt.Errorf("unknown part %q", os.Args[1])
	}
	if err != nil {
		log.Fatal(err)
	}
}

// proxy is what one tent reaches of the world outside.
type proxy struct {
	falseKey  string
	loginFile string
	modeFile  string
	openHost  string
	upstream  *url.URL
	log       *log.Logger
}

// serveProxy listens on two sockets in a folder: via.sock for the address with a login, and proxy.sock for the rest.
func serveProxy(arguments []string) error {
	flags := flag.NewFlagSet("proxy", flag.ExitOnError)
	folder := flags.String("folder", "", "folder for the sockets")
	logFile := flags.String("log", "", "file for the log")
	falseKey := flags.String("false-key", "", "the key the tent holds")
	loginFile := flags.String("login", "", "the real login file")
	modeFile := flags.String("mode", "", "file that says how to answer: normal, wait <seconds> or fail <status>")
	openHost := flags.String("open", "", "the one address open for encrypted connections")
	upstream := flags.String("upstream", "https://api.anthropic.com", "where requests with a login go")
	flags.Parse(arguments)

	target, err := url.Parse(*upstream)
	if err != nil {
		return err
	}
	logged, err := os.OpenFile(*logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	p := &proxy{*falseKey, *loginFile, *modeFile, *openHost, target, log.New(logged, "", 0)}

	stopped := make(chan error, 2)
	for name, handler := range map[string]http.Handler{"via.sock": p.withLogin(), "proxy.sock": http.HandlerFunc(p.tunnel)} {
		listener, err := net.Listen("unix", *folder+"/"+name)
		if err != nil {
			return err
		}
		go func() { stopped <- http.Serve(listener, handler) }()
	}
	return <-stopped
}

// record logs one request, and never the value of a header, a body or a key.
func (p *proxy) record(start time.Time, method, path string, status int, keyHeader string) {
	p.log.Printf("%s\t%s\t%s\t%d\t%.1fs\t%s",
		start.Format("15:04:05"), method, path, status, time.Since(start).Seconds(), keyHeader)
}

// statusWriter remembers the status that was sent.
type statusWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader sends the status and remembers it.
func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withLogin returns the handler that lets one request through, with the real key where the false one stands.
func (p *proxy) withLogin() http.Handler {
	forward := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(p.upstream)
			r.Out.Host = p.upstream.Host
		},
		Transport:     &http.Transport{Proxy: nil, DisableCompression: true, ForceAttemptHTTP2: true},
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		answer := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		keyHeader := p.headerWithFalseKey(r.Header)
		defer func() { p.record(start, r.Method, r.URL.Path, answer.status, keyHeader) }()

		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			refuse(answer, http.StatusForbidden, "permission_error", "This request is not open in the tent.")
			return
		}
		if keyHeader == "none" {
			refuse(answer, http.StatusUnauthorized, "authentication_error", "The key of the tent is missing.")
			return
		}
		mode, number := p.mode()
		switch mode {
		case "wait":
			time.Sleep(time.Duration(number) * time.Second)
		case "fail":
			refuse(answer, number, "authentication_error", "The login has expired. It must be renewed outside the tent.")
			return
		}
		if err := p.swapKey(r.Header); err != nil {
			refuse(answer, http.StatusBadGateway, "api_error", "The real login could not be read.")
			return
		}
		forward.ServeHTTP(answer, r)
	})
}

// refuse answers in the form the API uses for errors.
func refuse(w http.ResponseWriter, status int, kind, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{
		"type": "error", "error": map[string]string{"type": kind, "message": message},
	})
}

// headerWithFalseKey returns the name of the header that holds the false key, or "none".
func (p *proxy) headerWithFalseKey(header http.Header) string {
	for name, values := range header {
		if strings.Contains(strings.Join(values, " "), p.falseKey) {
			return name
		}
	}
	return "none"
}

// swapKey puts the real key where the false one stands, and removes other logins.
func (p *proxy) swapKey(header http.Header) error {
	content, err := os.ReadFile(p.loginFile)
	if err != nil {
		return err
	}
	var login struct {
		ClaudeAiOauth struct{ AccessToken string }
	}
	if json.Unmarshal(content, &login) != nil || login.ClaudeAiOauth.AccessToken == "" {
		return errors.New("the login file has another form than expected")
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "X-Api-Key", "Cookie"} {
		if !strings.Contains(header.Get(name), p.falseKey) {
			header.Del(name)
		}
	}
	for _, values := range header {
		for i := range values {
			values[i] = strings.ReplaceAll(values[i], p.falseKey, login.ClaudeAiOauth.AccessToken)
		}
	}
	return nil
}

// mode reads how the next request shall be answered.
func (p *proxy) mode() (string, int) {
	content, _ := os.ReadFile(p.modeFile)
	word, rest, _ := strings.Cut(strings.TrimSpace(string(content)), " ")
	number, _ := strconv.Atoi(rest)
	return word, number
}

// tunnel carries an encrypted connection to the one open address, and refuses all others.
func (p *proxy) tunnel(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if r.Method != http.MethodConnect || r.Host != p.openHost+":443" {
		http.Error(w, r.Host+" is not open in the tent.", http.StatusForbidden)
		p.record(start, r.Method, r.Host, http.StatusForbidden, "-")
		return
	}
	outside, err := net.DialTimeout("tcp", r.Host, 10*time.Second)
	if err != nil {
		http.Error(w, "no connection", http.StatusBadGateway)
		p.record(start, r.Method, r.Host, http.StatusBadGateway, "-")
		return
	}
	defer outside.Close()
	inside, buffered, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer inside.Close()
	io.WriteString(inside, "HTTP/1.1 200 Connection established\r\n\r\n")
	p.record(start, r.Method, r.Host, http.StatusOK, "-")
	go func() {
		io.Copy(outside, buffered)
		outside.Close()
	}()
	io.Copy(inside, outside)
}

// serveMCP is an MCP server without tools on standard input and output. It writes a file that shows it was started.
func serveMCP(startedFile string) error {
	if err := os.WriteFile(startedFile, []byte("started\n"), 0o600); err != nil {
		return err
	}
	lines := bufio.NewScanner(os.Stdin)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var request struct {
			ID     json.RawMessage
			Method string
			Params struct{ ProtocolVersion string }
		}
		if json.Unmarshal(lines.Bytes(), &request) != nil || request.ID == nil {
			continue
		}
		result := map[string]any{}
		switch request.Method {
		case "initialize":
			result["protocolVersion"] = request.Params.ProtocolVersion
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "trial", "version": "1"}
		case "tools/list":
			result["tools"] = []any{}
		}
		answer, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		if err != nil {
			return err
		}
		fmt.Println(string(answer))
	}
	return lines.Err()
}
```

`terminal.go`, which plays the user at a terminal:

```go
// The user at a terminal: a new terminal for a program, the steps that type and wait, and what the screen shows.

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The size of the terminal, in characters.
const (
	rows    = 50
	columns = 140
)

// driveTerminal plays a user at a new terminal: a folder for the screens, the steps, "--", and the program to run.
// The program must take the terminal as its own.
//
// The steps are:
//
//	quiet:N        wait for the answer to the last key, and until nothing has been printed for N seconds, at most 30
//	wait:N         wait N seconds
//	expect:N:RE    wait at most N seconds for a text on the screen
//	answer:RE      press Enter when the text is on the screen now
//	type:TEXT      type a text and press Enter
//	key:NAME       press enter or ctrl-c
//	mode:TEXT      tell the proxy how to answer from now on
//	shot:NAME      write the screen to NAME.txt
func driveTerminal(arguments []string) error {
	folder, steps := arguments[0], arguments[1:]
	var program []string
	for i, argument := range steps {
		if argument == "--" {
			steps, program = steps[:i], steps[i+1:]
			break
		}
	}
	if len(program) == 0 {
		return errors.New("no program to run")
	}
	terminal, programSide, err := openTerminal()
	if err != nil {
		return err
	}
	command := exec.Command(program[0], program[1:]...)
	command.Stdin, command.Stdout, command.Stderr = programSide, programSide, programSide
	// Filter for system calls, which the shell has opened as number 8, comes along as number 3.
	command.ExtraFiles = []*os.File{os.NewFile(8, "filter")}
	if err := command.Start(); err != nil {
		return err
	}
	programSide.Close()

	screen := newScreen(terminal)
	go screen.follow(terminal)
	ended := make(chan error, 1)
	go func() { ended <- command.Wait() }()

	report, err := os.Create(folder + "/steps.txt")
	if err != nil {
		return err
	}
	defer report.Close()
	user := &user{folder: folder, terminal: terminal, screen: screen}
	start := time.Now()
	for _, step := range steps {
		result := user.do(step)
		fmt.Fprintf(report, "%5.1fs  %s  %s\n", time.Since(start).Seconds(), step, result)
	}

	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		fmt.Fprintln(report, "still running after the last step, so it was stopped")
		command.Process.Kill()
		<-ended
	}
	fmt.Fprintf(report, "%5.1fs  ended: %s\n", time.Since(start).Seconds(), command.ProcessState)
	return nil
}

// openTerminal makes a new terminal, and returns the user's side and the program's side.
func openTerminal() (*os.File, *os.File, error) {
	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock, number int32
	size := [4]uint16{rows, columns}
	for _, call := range []struct {
		request uintptr
		value   unsafe.Pointer
	}{
		{syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)},
		{syscall.TIOCGPTN, unsafe.Pointer(&number)},
		{syscall.TIOCSWINSZ, unsafe.Pointer(&size)},
	} {
		if _, _, failed := syscall.Syscall(syscall.SYS_IOCTL, terminal.Fd(), call.request, uintptr(call.value)); failed != 0 {
			return nil, nil, failed
		}
	}
	programSide, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	return terminal, programSide, err
}

// user is the one who sits at the terminal.
type user struct {
	folder   string
	terminal *os.File
	screen   *screen
	acted    time.Time
}

// press sends keys to the program.
func (u *user) press(keys string) {
	u.acted = time.Now()
	u.terminal.WriteString(keys)
	time.Sleep(300 * time.Millisecond)
}

// do carries out one step, and returns what came of it.
func (u *user) do(step string) string {
	name, value, _ := strings.Cut(step, ":")
	switch name {
	case "quiet":
		return u.waitUntilQuiet(seconds(value))
	case "wait":
		time.Sleep(seconds(value))
	case "expect":
		limit, pattern, _ := strings.Cut(value, ":")
		return u.expect(seconds(limit), regexp.MustCompile(pattern))
	case "answer":
		if !regexp.MustCompile(value).MatchString(u.screen.text()) {
			return "not asked"
		}
		u.press("\r")
		return "ASKED, answered with Enter"
	case "type":
		u.press(value)
		time.Sleep(400 * time.Millisecond)
		u.press("\r")
	case "key":
		u.press(map[string]string{"enter": "\r", "ctrl-c": "\x03"}[value])
	case "mode":
		if err := os.WriteFile(u.folder+"/mode", []byte(value), 0o600); err != nil {
			return err.Error()
		}
	case "shot":
		if err := os.WriteFile(u.folder+"/"+value+".txt", []byte(u.screen.text()), 0o600); err != nil {
			return err.Error()
		}
	default:
		return "UNKNOWN STEP"
	}
	return ""
}

// seconds reads a whole number of seconds.
func seconds(text string) time.Duration {
	number, _ := strconv.Atoi(text)
	return time.Duration(number) * time.Second
}

// waitUntilQuiet waits until something was printed after the last key, and then nothing for a while. It waits at most 30 seconds.
func (u *user) waitUntilQuiet(silence time.Duration) string {
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if printed := u.screen.lastPrinted(); printed.After(u.acted) && time.Since(printed) > silence {
			return "quiet"
		}
	}
	return "never quiet"
}

// expect waits for a text on the screen.
func (u *user) expect(limit time.Duration, pattern *regexp.Regexp) string {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if pattern.MatchString(u.screen.text()) {
			return "seen"
		}
	}
	return "NOT SEEN"
}

// screen holds what a terminal shows now. It knows the control codes a full-screen program commonly sends.
type screen struct {
	mutex       sync.Mutex
	reply       *os.File
	cells       [rows][columns]rune
	row, column int
	top, bottom int
	pending     string
	printed     time.Time
}

// newScreen returns an empty screen that writes its answers to the program to reply.
func newScreen(reply *os.File) *screen {
	s := &screen{reply: reply, bottom: rows - 1}
	for row := range s.cells {
		s.clear(row, 0, columns)
	}
	return s
}

// follow shows what the program prints, until it ends.
func (s *screen) follow(terminal *os.File) {
	bytes := make([]byte, 65536)
	for {
		count, err := terminal.Read(bytes)
		if err != nil {
			return
		}
		s.mutex.Lock()
		s.printed = time.Now()
		s.show(s.pending + string(bytes[:count]))
		s.mutex.Unlock()
	}
}

// lastPrinted returns when the program last printed something.
func (s *screen) lastPrinted() time.Time {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.printed
}

// text returns the lines of the screen, without spaces at their ends.
func (s *screen) text() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	var lines []string
	for _, cells := range s.cells {
		lines = append(lines, strings.TrimRight(string(cells[:]), " "))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

var (
	controlCode = regexp.MustCompile(`^\x1b(?:\[([<-?]?)([0-9;:]*)[ -/]*([@-~])|\][^\x07\x1b]*(?:\x07|\x1b\\)|[P_^X][^\x1b]*\x1b\\|[()*+#%][ -~]|[0-Z\\^-~])`)
	wholeRune   = regexp.MustCompile(`^[^\x{FFFD}]`)
)

// show puts printed text on the screen, and keeps a code that has not arrived whole for the next time.
func (s *screen) show(text string) {
	s.pending = ""
	for text != "" {
		if text[0] == '\x1b' {
			code := controlCode.FindStringSubmatch(text)
			if code == nil {
				if len(text) < 4096 {
					s.pending = text
					return
				}
				text = text[1:]
				continue
			}
			if code[3] != "" {
				s.control(code[1], code[2], code[3])
			}
			text = text[len(code[0]):]
			continue
		}
		if !wholeRune.MatchString(text) && len(text) < 4 {
			s.pending = text
			return
		}
		for _, character := range text {
			s.put(character)
			text = text[len(string(character)):]
			break
		}
	}
}

// put shows one character, or moves as it says.
func (s *screen) put(character rune) {
	switch {
	case character == '\n':
		s.lineDown()
	case character == '\r':
		s.column = 0
	case character == '\b':
		s.column = max(s.column-1, 0)
	case character == '\t':
		s.column = min(s.column/8*8+8, columns-1)
	case character >= ' ':
		if s.column == columns {
			s.column = 0
			s.lineDown()
		}
		s.cells[s.row][s.column] = character
		s.column++
	}
}

// lineDown moves one line down, and scrolls at the bottom.
func (s *screen) lineDown() {
	if s.row == s.bottom {
		s.scroll(s.top, 1)
		return
	}
	s.row = min(s.row+1, rows-1)
}

// scroll moves the lines from one row to the bottom up by a count, or down when it is below zero.
func (s *screen) scroll(from, count int) {
	old := s.cells
	for row := from; row <= s.bottom; row++ {
		if source := row + count; source >= from && source <= s.bottom {
			s.cells[row] = old[source]
		} else {
			s.clear(row, 0, columns)
		}
	}
}

// clear empties a part of a row.
func (s *screen) clear(row, from, to int) {
	for column := from; column < to; column++ {
		s.cells[row][column] = ' '
	}
}

// control carries out one control code that starts with "ESC [".
func (s *screen) control(private, values, final string) {
	var numbers [2]int
	for i, value := range strings.SplitN(values, ";", 3) {
		if i < 2 {
			numbers[i], _ = strconv.Atoi(value)
		}
	}
	first := max(numbers[0], 1)
	column := min(s.column, columns-1)
	switch {
	case private == "?" && numbers[0] == 1049 && (final == "h" || final == "l"):
		for row := range s.cells {
			s.clear(row, 0, columns)
		}
		s.row, s.column = 0, 0
	case private != "":
	case final == "A":
		s.row = max(s.row-first, 0)
	case final == "B":
		s.row = min(s.row+first, rows-1)
	case final == "C":
		s.column = min(s.column+first, columns-1)
	case final == "D":
		s.column = max(column-first, 0)
	case final == "E":
		s.row, s.column = min(s.row+first, rows-1), 0
	case final == "F":
		s.row, s.column = max(s.row-first, 0), 0
	case final == "G":
		s.column = min(first, columns) - 1
	case final == "d":
		s.row = min(first, rows) - 1
	case final == "H" || final == "f":
		s.row, s.column = min(first, rows)-1, min(max(numbers[1], 1), columns)-1
	case final == "J":
		s.clearScreen(numbers[0])
	case final == "K":
		from, to := column, columns
		if numbers[0] > 0 {
			from = 0
		}
		if numbers[0] == 1 {
			to = column + 1
		}
		s.clear(s.row, from, to)
	case final == "X":
		s.clear(s.row, column, min(column+first, columns))
	case final == "P":
		copy(s.cells[s.row][column:], s.cells[s.row][min(column+first, columns):])
		s.clear(s.row, max(columns-first, column), columns)
	case final == "L":
		s.scroll(s.row, -first)
	case final == "M":
		s.scroll(s.row, first)
	case final == "S":
		s.scroll(s.top, first)
	case final == "T":
		s.scroll(s.top, -first)
	case final == "r":
		s.top, s.bottom = first-1, rows-1
		if numbers[1] > 0 {
			s.bottom = min(numbers[1], rows) - 1
		}
		s.row, s.column = 0, 0
	case final == "c":
		s.reply.WriteString("\x1b[?62;22c")
	case final == "n" && numbers[0] == 6:
		fmt.Fprintf(s.reply, "\x1b[%d;%dR", s.row+1, column+1)
	}
}

// clearScreen empties what follows the cursor (0), what comes before it (1), or all of it.
func (s *screen) clearScreen(part int) {
	for row := range s.cells {
		switch {
		case part > 1 || part == 0 && row > s.row || part == 1 && row < s.row:
			s.clear(row, 0, columns)
		case row == s.row && part == 0:
			s.clear(row, min(s.column, columns), columns)
		case row == s.row:
			s.clear(row, 0, min(s.column+1, columns))
		}
	}
}
```

# The two files of tenter as installed, an update from v1.0.0, and the real Claude

```yaml
status:   open
outcome:  open; all three parts work, and no fault was found
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-tent built from commit 1637fd2, tenter v1.0.0, Go 1.26.8, Rust 1.100.1,
          bubblewrap 0.11.1, git 2.53.0, Claude Code 2.1.358
method:   parts 1 and 2 by hand with small scripts, in throwaway projects and camps;
          the tests of internal/realclaude, once
```

**All three parts work, and no fault in tenter was found.**

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. The two files as a user installs them | Works | 2, the second to take what each command printed | 1.7 in the first, 5.0 to 4.8 in the second |
| 2. An update from `v1.0.0` with a live tent | Works | 2, the first spoiled by the trial's own mistake | 3.7 in the first, 3.1 to 2.8 in the second |
| 3. The real Claude in a tent that Rust made | Works: 11 tests passed, none failed or was skipped | 1 | 2.7 before, 5.3 after |

The load is what `/proc/loadavg` said when a part or one of its steps began and ended.

## How it was run

Everything lay under `target/trial` in the worktree, with a `HOME`, a Go build cache and a Cargo home of the trial's own.
The builds came from the worktree itself, not from a fresh clone.

The camps were marked in `/run/user/1000/tenter`, beside the user's own, and not in a runtime folder of the trial's own:
tenter has no setting for that folder.
Only the trial's camps were started, updated and stopped, and their marks were gone afterwards.

### Part 1

```sh
cargo build --release --locked
install -D target/x86_64-unknown-linux-gnu/release/tenter-tent <folder>/tenter-tent
CGO_ENABLED=0 go build -o <folder>/tenter ./cmd/tenter
```

`CARGO_TARGET_DIR` pointed into the trial's folder, and `<folder>` came first in `PATH`.
In a new repository, with `notes.txt` and `.env`:

```sh
tenter init        # then the policy: write [.], exclude [.env], packs [git], commands [curl], network [example.com]
tenter up
tenter show
tenter run bash    # the lines below came on its standard input
cat .env
ls ~
echo 'from the tent' >> notes.txt
curl -sS -I https://example.com | head -1
curl -sS -I https://www.wikipedia.org
git add .
git commit -m 'Try tenter'
git status --short
git log --oneline
exit
tenter log
tenter camps
tenter down
```

`.env` was refused, the listed address let through and the other one refused with 403,
and the commit was made without `.env`.
`ls ~` printed nothing: the trial's home folder held only hidden entries and the project did not lie in it,
so this is not what `README.md` shows.
`tenter show` listed the packs `default` and `git`, the open address `example.com:443` and the places of a tent.
`tenter log` showed `example.com` let through and `www.wikipedia.org` refused as not listed.
`tenter camps` showed the trial's camp running with no tent.

With `tenter-tent` moved away, `tenter up` ended with 125, both with the camp running and without a camp,
and `tenter run bash -c true` did so with the camp running:

```text
tenter: error: tenter makes tents with <folder>/tenter-tent, and there is no such file: install it from the same version as tenter
```

Without a camp, `tenter run` said instead that no camp covers the folder.
The running camp was left as it was, and `tenter down` worked without the file.

### Part 2

```sh
CGO_ENABLED=0 GOBIN=<folder> go install github.com/Knatte18/tenter/cmd/tenter@v1.0.0
tenter init                  # then: write [.], packs [git], commands [curl], network [example.com]
tenter up
tenter run bash tent.sh A    # held open
install <new>/tenter-tent <folder>/tenter-tent
install <new>/tenter <folder>/tenter
tenter up
tenter run bash tent.sh B    # held open beside A
tenter list
tenter camps
tenter log
tenter down --yes
```

The project was a new repository with one commit, and a folder `signals/` was made in it beforehand.
This is `tent.sh`, less the lines that noted the tent's `PATH`:

```sh
name=$1
echo ready > "signals/ready-$name"
round=1
while [ "$SECONDS" -lt 900 ]; do
  if [ -f "signals/go-$name-$round" ]; then
    {
      curl -sS -o /dev/null -w 'example.com: HTTP %{http_code}\n' https://example.com
      curl -sS -o /dev/null -w 'wikipedia: HTTP %{http_code}\n' https://www.wikipedia.org
      echo "round $round of tent $name" >> "from-$name.txt"
      git add "from-$name.txt" && git commit -m "Round $round of tent $name"
      echo "git exit $?"
    } > "signals/out-$name-$round" 2>&1
    echo done > "signals/done-$name-$round"
    round=$((round + 1))
  fi
  sleep 0.2
done
```

From outside, `touch signals/go-A-1` started round 1 in tent A, and the answer came in `signals/out-A-1`.
Rounds were run in A before the update, in A after it, and in A and B once B was open.

In the first run, `tent.sh` watched one signal file and removed it with `rm`, which was not found in the tent.
The file stayed, and the script repeated its round without pause.
The second run used the script above, with a new signal file for each round and no `rm`.

The old tent reached `example.com` and committed both before and after the update, and was still refused the other address.
The new tent beside it did the same.
`tenter down --yes` ended both: no daemon, tent or camp mark of the trial was left.
The project's `.tenter` kept the network log and the copies of the last policy and packs.

### Part 3

The tests of `internal/realclaude`, run once with the login of `CLAUDE_CONFIG_DIR`, by a test runner that adds `-trimpath`.
By hand, the same tests are:

```sh
go test -tags realclaude -timeout 20m ./internal/realclaude
```

## Seen on the way

Neither of these is counted as a fault.

**One request failed while `tenter up` replaced the daemon.**
In the first run of part 2, the old tent was making requests without pause during the update,
and one of them ended with `curl: (35) TLS connect error: ... unexpected eof while reading`.
The next request got through, and so did those of the second run, which made none during the update.
The likely cause is that the old daemon was stopped with the request under way; this was not tried on purpose.
To try it, call `curl` in a loop in a tent and run `tenter up` meanwhile.
This is what the docs describe: [the camp daemon](../design/camp.md#the-camp-daemon) says
that a request under way is cut off when `tenter up` starts the daemon again, and that the agent must send it again.

**A script that stands in for a program may not find the real one in the tent.**
The trial's `PATH` began with a folder holding a shell script named `rm`, which runs the next `rm` on `PATH`.
With `commands: rm` from the pack `default`, the tent got the script, as
[the lookup of a program](../design/packs.md#programs) says, but not `/usr/bin/rm`,
so `rm` in the tent ended with `rm: command not found`.
This was so in a tent of `v1.0.0`, and the new version opened the script in the same way.
The missing `rm` is what spoiled the first run of part 2.

## Not tried

A person typing in an interactive shell in the tent: the commands of parts 1 and 2 came from a script or a pipe.
The renewal of a login.

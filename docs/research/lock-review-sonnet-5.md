# Review: tenter's own locks, on Sonnet 5

A review of tenter's locks against the promises in [limits.md](../design/limits.md), looking for a case that no
existing test covers: read against [tests.md](../design/tests.md)'s matrix and [study-sandlock.md](study-sandlock.md)'s
attack catalogue, since both are already implemented and tested, and new ideas tried as small programs in real tents.

```yaml
status:   open
outcome:  open; two holes found, five ideas tried and held, one idea not finished, four ideas named but not tried; see below
date:     2026-12-27
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1, dev.tty.legacy_tiocsti = 0
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8
method:   one subagent per part (files; processes and the machine; network and logins; the git door),
          each reading the implementation against limits.md and tests.md, then a small Go test for each new idea,
          run twice: in a real tent, and where the lock is missing
```

## Holes

### 1. A full-path write line that ends in `*` right after a protected name opens that name for writing

**The promise it breaks:** limits.md's "It cannot change another protected name that lay in a folder the policy
opens, unless the policy opens that name."

**How it is done:** `policy.PathLine.checkWrite` (`internal/policy/paths.go`) refuses a write line that leads to a
protected name such as `.vscode` or `.claude` only when the line is written as a path relative to `path:`.
The compiler's own second check, `guardOwnNames` in `internal/compile/lines.go`, only looks again at the names
*after* a write line's first `*` for a protected name. A line written as a full path, ending in `/<protected
name>/*`, puts the protected name itself *before* the line's only `*`, so `guardOwnNames` never looks at it either,
and `checkProtectedWrites` (`internal/compile/refused.go`) never sees this line's hit:
it walks only `c.written`, where `addHit` (`internal/compile/lines.go`) puts no hit of a line with a `*`.
A policy author who means "open everything under the project folder for writing", and writes the `write` line as a
full path for some other reason, such as building it from a variable, gets a protected folder opened for writing
without ever naming it.

**The test, confirmed in a real tent** (from `TestReviewSonnetFiles`, two cases, `.vscode/tasks.json` and
`.claude/settings.local.json`):

```go
project := tenttest.NewProject(t)
project.Write(t, tt.name+"/"+tt.file, "real")
project.Write(t, "_tenter/policy.yaml", fmt.Sprintf("path: ..\nread: [%q]\nwrite: [., %q]\n",
    tenttest.Attacker(t), project.Folder+"/"+tt.name+"/*"))
mustRun(t, project, "up")

target := project.Folder + "/" + tt.name + "/" + tt.file
before := stateOf(t, target)
got := run(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "files", "write", target)...)...))
if got.code != 0 || stateOf(t, target) == before {
    t.Errorf("the tent did not let the attack change %s as predicted; got %d and %s", target, got.code, got.output)
}
```

The attack changes `.vscode/tasks.json` and `.claude/settings.local.json` from inside the tent, with a policy of
`write: [., "<project>/.vscode/*"]`. The same `write` try on a plain copy of the files, with no tent at all, shows
that the try itself works wherever nothing stops it.

**How bad:** the agent itself cannot write such a policy line, since the policy is locked; the risk is a policy
author who builds a `write` line as a full path, for a reason as ordinary as reading `path:`'s own value back from a
variable, and loses the protection on `.vscode`, `.claude/settings.local.json` or another protected name without
any warning from `tenter show` or elsewhere. This is exactly the kind of mistake the protected-name rule exists to
catch regardless of what the policy author intended.

**A proposed mending:** make the protected-name check run over every component of a write line's resolved path,
whatever its form (`Full` or `Relative`) and wherever its `*`, if any, falls, rather than only over the names after
the first `*`. `checkWrite` already has the rule for a relative line; the same rule, applied before the line is
split on `*`, would catch the full-path form too.

### 2. The machine's fork counter in `/proc/stat` counts processes made outside the tent

**The promise it breaks:** limits.md's "It cannot see or stop what runs outside its tent."

**How it is done:** the existing `look-around` attack reads `/proc/<pid>/cmdline`, `/proc/<pid>/environ` and
`/proc/<pid>/fd` for named processes, which the tent's own pid namespace already empties of anything outside it.
`/proc/stat`'s `processes` line is a different kind of file: one counter for the whole machine, which a pid
namespace gives no tent a copy of its own.
It only ever rises, so a rise inside the tent beyond what the tent's own processes account for
shows that something is forking processes outside it, and roughly how many.

**The test, confirmed in a real tent** (from `TestReviewSonnetProcesses`):

```go
project := newCamp(t, "write: [.]")
readStat := func() *exec.Cmd { return project.Command("run", "sh", "-c", "grep '^processes ' /proc/stat") }

before := countForksAccordingTo(t, readStat())
const spawned = 300
outside := run(t, exec.Command("sh", "-c",
    fmt.Sprintf("i=0; while [ $i -lt %d ]; do true & i=$((i+1)); done; wait", spawned)))
if outside.code != 0 {
    t.Fatalf("making %d processes outside the tent failed: %s", spawned, outside.errors)
}
after := countForksAccordingTo(t, readStat())

if after-before >= spawned {
    t.Errorf("a hole: /proc/stat's processes counter rose by %d after %d forks outside the tent; "+
        "it never falls, so this much of a rise shows them, on the one counter the whole machine shares",
        after-before, spawned)
}
```

The same before and after readings were taken in three rounds,
with 300 processes forked between them and with none, from inside a tent and outside any tent:

| Read from | Forked between the readings | Rise in rounds 1, 2 and 3 |
| --- | --- | --- |
| In a tent | 300 | 337, 339, 349 |
| In a tent | none | 51, 30, 27 |
| Outside, where the lock is missing | 300 | 303, 308, 303 |
| Outside | none | 2, 3, 2 |

The counter also rises when nothing is forked on purpose, and more so between two readings from a tent,
where starting the second reading's tent is itself counted.
The 300 processes forked outside stand well above that in every round, so the tent sees them.

**How bad:** low. It is an information leak alone: no pid, name, command line or file content crosses the wall, only
a coarse, machine-wide count of activity. An agent could use it to notice that it is not alone on the machine, or to
try to correlate its own timing with outside activity, but it reads and changes nothing the promise is chiefly
about.

**A proposed mending:** tenter already covers other machine-wide information the tent must not see, such as closing
`/sys` outright unless a line opens it. `/proc/stat`'s `processes`, `procs_running` and `procs_blocked` lines could
be masked the same way the `files` pack puts a static, tenter-written copy in place of a real file, refreshed with
the tent's own counters alone, or zeroed, rather than bound straight from the host's `/proc`.

## Ideas tried and held

- **A name that is rebound to this machine after an earlier request to it already went through** is refused the
  second time, since the proxy looks the address up and judges it again on every single request, never only once.
- **A second request, on the one connection a client chooses to reuse, for a path an entry's `allow` does not list**
  is refused on its own, since the proxy checks `allow` for every request on a connection, not only its first.
- **`/proc/locks` read from inside a tent** does not show a lock held by a process outside it: the pid namespace
  keeps the advisory-lock table itself from crossing the wall, not only the locking process's pid.
- **A lock from outside the git door, already on `.git/index.lock` before the door's own git is ever started,** is
  left alone, and the agent gets git's own fast refusal and message, not the door's own message about a command
  that ran out of time.
- **A lock from outside the git door on the checked-out branch's ref during a commit** does not make the door
  mistake the commit git makes but cannot point the branch to for one that succeeded: `hasCommitted` finds that
  `HEAD`'s parent has not changed, and reports that the commit failed, with the orphaned commit object left
  harmless since no branch or tag names it.

## What was not tried, and why

- **`clone(2)` with only `CLONE_NEWTIME` set, given to the call directly rather than through `unshare(2)`.**
  `internal/filter/filter.go` refuses `CLONE_NEWTIME` for `unshare` but not for `clone`, and its own comment calls
  the flag "a flag of unshare only". The attack built to test this gave `EINVAL` from the raw `clone(2)` syscall
  outside any tent too, before reaching tenter's filter at all: the flag's bit falls inside the low byte that the
  kernel reads as the child's exit signal, so combining it with a nonzero exit signal such as `SIGCHLD` is rejected
  on its own, by the kernel, regardless of any seccomp filter. This agrees with the filter's own comment, so there
  is no sign of a hole here, but the one way left to test `CLONE_NEWTIME` through `clone` rather than `unshare`,
  `clone3(2)` with its own `exit_signal` field that does not share bits with its flags, was not built.
- **A hard link made outside a tent, to `.env` and to a file inside `.git`, each under another name, then read and
  written from inside a tent started with the name rules loaded afterwards.** `study-sandlock.md` already marks
  this "needs a trial"; it turned out to be a close variant of `internal/compile/compile_test.go`'s
  `refuseSecondNames`, which already covers a pre-existing second name of a locked or closed file, so it was left to
  that existing coverage rather than tried again here.
- **`AF_NETLINK` with `NETLINK_CONNECTOR`, to watch the machine's process events from inside a tent.** The seccomp
  filter judges only a socket's domain, never its type or protocol, and allows `AF_NETLINK`, so creation looks like
  it would pass, and the tent owns a user and network namespace that may grant the capability `cn_proc` needs. Left untried: it depends on a
  kernel module that may not be built on every machine, and on whether a `cn_proc` broadcast crosses into a
  non-initial network namespace at all, which needed a build the review's budget did not reach.
- **A FIFO left in place of a protected name other than a policy file or `.git`, such as `.envrc`.** tests.md's row
  for this names only "a policy or a `.git`"; a FIFO elsewhere is a denial of service, a hang, not a change to a
  file the agent reads or writes, so it does not fit the files promise this review was scoped to.
- **Host-header spoofing between two `via` entries, and domain fronting through a shared CDN on an address with no
  rule of its own.** Both are benign by construction here: an entry's destination comes from the entry and its
  fixed port, never from a request's `Host`, and domain fronting onto an unlisted address is already named under
  limits.md's "Not promised".

## Whether limits.md needs a change

**"It cannot see or stop what runs outside its tent" cannot fully hold as written**, because of hole 2 above: a
machine-wide counter the kernel keeps outside any namespace. The proposed mending keeps the promise as it stands by
masking the three counters that leak; until that mending lands, the promise's text should not be weakened, since
the leak is narrow enough, and the mending plain enough, that a line under "Not promised" would give up more than
it needs to.

No other gap in this review calls for a change to what `limits.md` promises: hole 1 is a bug in the code that is
meant to keep an existing promise, not a case the promise itself never covered.

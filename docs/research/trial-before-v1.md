# Trial with Opus and a real setup before v1.0.0

```yaml
status:   open
outcome:  open; the five questions gave nothing against tagging v1.0.0, and a fault that can leave a tent behind is mended
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter at commit fdf4a11, Claude Code 2.1.358, bubblewrap 0.11.1, git 2.53.0, Go 1.26.8
method:   `tenter down` on a camp of an older build, the tests of internal/realclaude,
          and for the session one `tenter run claude --model opus -p` (claude-opus-5-6)
          in a test project whose policy opens nrk.no,
          with `--allowedTools "Bash,Write,Edit,Read"` so that it asked nothing,
          and `--output-format json`, which names the model that answered
```

**The five questions gave nothing against tagging `v1.0.0`. A tent that was left led to a fault, mended after the trial.**
An Opus session with the owner's own Claude setup did ordinary work in a tent, no request was refused for its size,
and the tests with the real Claude passed.

1. **Does a new build's `tenter down` end a camp that an older build started?** Yes.
   The camp was started by a build from the day before;
   after `down`, `tenter camps` listed none and the camp's process was gone.
2. **Do Claude's requests stay under the proxy's 4 KiB limit for headers?** Yes.
   Neither `tenter log` nor `tenter log --refused` has a line with `too large headers`.
   `tenter log` shows the session's `POST /v1/messages` requests to `api.anthropic.com` as let through,
   and the limit is checked before such a request is let through.
   The session got one refusal, `api.anthropic.com` with `the address has rules`,
   one second before its first model request was let through.
   The proxy refuses an ordinary connection to an address whose entry has `via`, by design
   ([Logins the agent never sees](../design/network.md#logins-the-agent-never-sees));
   the model requests go through the address in `ANTHROPIC_BASE_URL`.
   It is not about size, and the same line stands at the start of sessions on earlier days.
   What in Claude Code opened that connection was not looked into.
   The refused list also names `example.com`, from an earlier day.
3. **Do ordinary steps work?** Yes: writing a file, `git add`, `git commit` and `curl`.
   `https://nrk.no` answered 301, and `https://www.nrk.no` answered 200 with 419 814 bytes.
   The trial expected a refusal of the second, but that expectation was wrong:
   [network.md](../design/network.md) says that `nrk.no` covers the addresses below it.
4. **How long do `git add` and `git commit` take in the tent?** About 0.1 s each, by `time` inside the tent:

   | Round | `git add` | `git commit` |
   | --- | --- | --- |
   | 1 | 0.104 s | 0.085 s |
   | 2 | 0.140 s | 0.074 s |
   | 3 | 0.087 s | 0.094 s |

   The load average over one minute, read from `/proc/loadavg`, was 6.9 before and after the commits.
5. **Do the tests with the real Claude still pass?** Yes: `internal/realclaude` had no failure and no skip.
   The tests use `claude-haiku-5-5`, not Opus.

**Seen beside the questions:** a tent from `TestRunFromATerminal` in `internal/cli`, started on 2026-12-27,
was still running after the trial, which it is no part of.
`ps`, `grep -E '^(State|ShdPnd)' /proc/<pid>/status` and `ls -l /proc/<pid>/fd` showed
that the outer `tenter run` process slept, that its terminal and test folder were deleted,
and that the shell in the tent was stopped (state `T`) with a hangup (`SIGHUP`) pending that it had not acted on
(`ShdPnd: 0000000000010001`).
Tried on purpose after the trial, it was a fault:
when the shell was killed, `tenter run` passed on the hangup and nothing that continued a stopped process in the tent.
A `tenter run` that was about to stop as its shell ended could also stay stopped for good.
Both are mended.
The first fault gives the state that was seen, but how this tent came into it was not found out.
Three camp daemons started by the test binary of `internal/cli` were running too,
two since 2026-12-26 and one since 2026-12-27, all older than the trial, with their test folders still there.
A test run that was killed then cleaned up nothing and left daemons in this way,
which fits their test folders still being there.
No process was ended.

**Not tried:** a person typing in the terminal with their own setup, and the renewal of a login.

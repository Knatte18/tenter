# Trial with Opus and a real setup, again, before v1.0.0

```yaml
status:   open
outcome:  open; the seven questions gave nothing against tagging v1.0.0, and no fault was found
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter built from this worktree at commit 2a22f1e and from fdf4a11, both with CGO_ENABLED=0,
          Claude Code 2.1.358, bubblewrap 0.11.1, git 2.53.0, Go 1.26.8
method:   a new build's `tenter down` on a camp of the fdf4a11 build;
          one `tenter run claude --model opus -p` (claude-opus-5-6) and one `--resume` of it,
          in a throwaway project whose policy opens nrk.no, with the packs claude and git and the command curl,
          each run with `--allowedTools "Bash,Write,Edit,Read"` and `--output-format json`, which names the model;
          the commands around a tent, once each; and the tests of internal/realclaude (claude-haiku-5-5), once
```

**The seven questions gave nothing against tagging `v1.0.0`, and no fault was found.**
An Opus session with the owner's own Claude setup did ordinary work in a tent, nothing was refused that should have gone through,
the commands behaved as the docs say, a camp of the older build was stopped by the new one,
the tests with the real Claude passed, and nothing of the trial was left behind.

1. **Does a new build's `tenter down` end a camp that an older build started?** Yes.
   A camp started by the `fdf4a11` build was stopped by the new build's `tenter down`:
   afterwards `tenter camps` listed it no more, and its daemon was gone.
2. **Does an Opus session do ordinary work in a tent?** Yes.
   `claude-opus-5-6` wrote and changed files, made three rounds of `git add` and `git commit` (the third through `git -C`),
   ran `git status` and `git log`, and fetched an open address. It asked the operator for no permission, and nothing was refused that should have gone through.
   `curl https://www.nrk.no` answered HTTP 200 with 417 475 bytes.
   `git add -A` also committed the `_tenter` folder, which belongs in git, the pack's false login included;
   that is by design, not a fault. `git status` was refused `.tenter`, which is closed, as it should be.
3. **How long do `git add` and `git commit` take in the tent?** About 0.05 to 0.08 s each, by `time` inside the tent:

   | Round | `git add` | `git commit` |
   | --- | --- | --- |
   | 1 | 0.075 s | 0.056 s |
   | 2 | 0.049 s | 0.064 s |
   | 3 (`git -C`) | 0.065 s | 0.063 s |

   The load average over one minute was 6.9 when the session began and 4.7 when it ended.
4. **Does `--resume` continue the session in a tent?** Yes.
   `tenter run claude --resume` added one more commit. The load average over one minute was 3.9.
5. **Do the commands around a tent behave as the docs say?** Yes.
   `tenter show` listed the open paths and addresses; `tenter list` showed the running tent;
   `tenter camps` showed the camp with its tent; `tenter log` showed the network requests
   and `tenter log --refused` only the refused ones; `tenter down` stopped the camp while a tent ran;
   and a misspelt command ended with an error that named the likely command and exit code 125.
   As in the first trial, `tenter log` shows `api.anthropic.com` refused once, "the address has rules",
   and then let through for `POST /v1/messages`. That refusal is by design — the proxy refuses an ordinary
   connection to an address that carries a login — and is not about the trial.
6. **Do the tests with the real Claude still pass?** Yes.
   The tests of `internal/realclaude` ran once against the real Claude (`claude-haiku-5-5`):
   eleven passed, none failed and none was skipped.
7. **Is anything of the trial left behind?** No.
   After `down` there was no camp, no daemon and no tent of the trial,
   and the project's `.tenter` held no `faults` file.
   The operator's own camp and `~/.local/bin/tenter` were untouched throughout.

**Not tried:** a person typing in the terminal with their own setup, and the renewal of a login — the same two as the first trial.
The temporary build folder `/tmp/tenter-trial` was left in place; it holds only the trial's builds and throwaway projects, and no process of it runs.

# Measurement: the memory of the Rust programs that wait for a tent and run a camp

For as long as a tent lives, one process waits for it outside.
How much memory of its own does that process hold when it is [the program in Rust](../design/rust.md),
and how much when it is `tenter run`?
And how much do [the camp daemon](../design/rust.md#the-camp-daemon) and the proxy hold,
before and after the daemon moved to Rust and the proxy became a program of its own?

```yaml
status:   answered 2026-12-28 for the first piece of the program that waits for a tent, and 2026-12-29 for the camp daemon and the proxy
outcome:  a waiting process holds 0.2 MB with a short list and 0.3 MB with as many places as tenter run has, against 4.0 MB for tenter run. With eight tents the daemon in Rust and the proxy hold 1.6 and 3.0 MB, against 7.2 MB for the daemon in Go, with the proxy in it, and its git guard
date:     2026-12-28; 2026-12-29 for the camp daemon and the proxy
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory, processor governor powersave
tools:    on 2026-12-28, tenter at 3b42236 and tenter-tent from the change that added this report; on 2026-12-29, all programs at 735b1b7, at 1363e0c and of v1.1.0; bubblewrap 0.11.1, Go 1.26.8, Rust 1.100.1
method:   three idle tents of each kind at a time, in two rounds; for the camp, one camp of each build by turns, in three rounds; on a machine that was busy with other work
```

## The camp daemon and the proxy

This is `RssAnon` in kB, with one camp and eight tents, each of which had sent a request through the proxy before the reading:

| Build | Process | Round 1 | Round 2 | Round 3 | Mean |
| --- | --- | --- | --- | --- | --- |
| Before, 735b1b7 | The daemon, with the proxy in it | 6036 | 6292 | 6024 | 6117 |
| | The git guard | 1088 | 1084 | 1084 | 1085 |
| After, 1363e0c | The daemon, with the git guard in it | 1396 | 1512 | 1972 | 1627 |
| | The proxy | 2852 | 2912 | 3220 | 2995 |

The process of each figure, and the file it ran from, in the folder where each build was made:

| Build | Process | Round 1 | Round 2 | Round 3 | File |
| --- | --- | --- | --- | --- | --- |
| Before, 735b1b7 | The daemon | 1071382 | 1144530 | 1162295 | `tenter-735b1b7/target/programs/tenter` |
| | The git guard | 1071390 | 1144540 | 1162347 | `tenter-735b1b7/target/programs/tenter-tent` |
| After, 1363e0c | The daemon | 1072121 | 1146010 | 1171461 | `camp-daemon-to-rust/target/programs/tenter-tent` |
| | The proxy | 1072122 | 1146011 | 1171462 | `camp-daemon-to-rust/target/programs/tenter-proxy` |

- **A camp with eight tents holds 4.6 MB of its own, against 7.2 before.** That is 36 % less.
- **The proxy is the larger part of what is left.** It stays in Go, and its share before cannot be told from the daemon's.
- **All that is resident went down too**, from 18.6-18.8 to 14.8-15.7 MB with eight tents.
  This counts the files that the programs run from once for each process.

With fewer tents, and for `v1.1.0`, where one process was the daemon, the proxy and the git guard,
the memory of its own in kB was, over the three rounds:

| Tents | `v1.1.0` | 735b1b7, daemon + guard | 1363e0c, daemon + proxy |
| --- | --- | --- | --- |
| None | 1468-1720 | 1768-2004 + 180-188 | 244-248 + 1212-1304 |
| One | 2292-2392 | 3228-3356 + 480-484 | 508-512 + 1768-1956 |
| Eight | 5832-6008 | 6024-6292 + 1084-1088 | 1396-1972 + 2852-3220 |

The daemon's figure with eight tents rose from round to round, though each round had a new daemon. The cause was not looked for.

### How the camp was measured

- **The programs** were release builds, `tenter` and `tenter-proxy` with `CGO_ENABLED=0`, as the README says.
- **The camp** was a throwaway project with a throwaway home folder.
  The policy was `write: [.]` with the pack `git`, the program `curl` and the address `example.com`.
- **Each tent** ran `curl https://example.com`, which got the code 200 in all of them, and then `sleep`.
  The figures were read three seconds after the last answer.
- **With no tent**, they were read two seconds after `tenter up`.
- **The load average** over one minute was 6 to 13.

## The process that waits for a tent

Memory of its own is `RssAnon` in `/proc/<pid>/status`, in kB, for each of the three tents:

| Who waits | Places | Round 1 | Round 2 | Mean of the six |
| --- | --- | --- | --- | --- |
| `tenter run sleep` | 251 | 3916, 4204, 4148 | 3832, 4184, 4016 | 4050 |
| `tenter-tent make`, short list | 6 | 212, 212, 212 | 248, 248, 248 | 230 |
| `tenter-tent make`, long list | 253 | 308, 344, 308 | 340, 344, 344 | 331 |

- **The Rust program holds about 3.7 MB less for each tent**, with nearly the same places.
- **The number of places matters little.** 247 more of them take about 0.1 MB.
- **`tenter run` already gives memory back before its tent starts**, as it does since commit `2a22f1e`.
  That commit is in the Go code that was measured here. Without it, `tenter run` held about 7 MB, by the figures in its message.

The load average over one minute was 8.4 to 9.2.

### What the figures leave out

- The Rust program was not finished then. It had no terminal, passed on no signals, checked no mounts and wrote no outcome,
  and [the later pieces](../design/rust.md#the-pieces) add to what it holds.
  At 1363e0c it held 452 kB in each of the three rounds, for one tent of the camp above.
- Its first program becomes the program in the tent, where that of `tenter run` stays beside it.
  Neither the memory of that process nor that of `bwrap` was measured.
- The file that a program runs from is shared between all that run it, and is not counted.
  `RssFile` was about 8 MB for `tenter run` and 1.7 MB for `tenter-tent`.

### How it was measured

- **The process** is the one that has a live `bwrap` as its child. For each, `sleep` was seen running in the tent of that `bwrap`.
  The figure was read three seconds after the start.
- **`tenter`** was built with `CGO_ENABLED=0`, as the README says.
  It ran in a throwaway project and camp, with a throwaway home folder.
  The policy was `write: [.]` with the pack `git`, and `default` is always in.
- **`tenter-tent`** was the release build. Its lists were written by hand, with the system call filter that Go makes.
- **The short list** held `/usr` for reading, the project for writing, and the links `/bin`, `/lib`, `/lib64` and `/sbin`.
- **The long list** held the places for reading and the links that `tenter show` printed for the same project,
  among them one for each program, with the project and the same four links of the system.
  It left out the closed `.tenter` and the locked `_tenter`, since those kinds are not built yet.
- **Input** was `/dev/null`, so the thread that copies it had ended.

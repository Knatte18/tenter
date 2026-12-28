# Measurement: the memory of the Rust program that waits for a tent

For as long as a tent lives, one process waits for it outside.
How much memory of its own does that process hold when it is [the program in Rust](../design/rust.md),
and how much when it is `tenter run`?

```yaml
status:   answered 2026-12-28, for the first piece of the program
outcome:  0.2 MB with a short list and 0.3 MB with as many places as tenter run has, against 4.0 MB for tenter run
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory, processor governor powersave
tools:    tenter at 3b42236, tenter-tent from the change that adds this report, bubblewrap 0.11.1, Go 1.26.8, Rust 1.100.1
method:   three idle tents of each kind at a time, in two rounds, on a machine that was busy with other work
```

## Answer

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

## What the figures leave out

- The Rust program is not finished. It has no terminal, passes on no signals, checks no mounts and writes no outcome,
  and [the later pieces](../design/rust.md#the-pieces) will add to what it holds.
- Its first program becomes the program in the tent, where that of `tenter run` stays beside it.
  Neither the memory of that process nor that of `bwrap` was measured.
- The file that a program runs from is shared between all that run it, and is not counted.
  `RssFile` was about 8 MB for `tenter run` and 1.7 MB for `tenter-tent`.

## How it was measured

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

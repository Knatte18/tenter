# Measurement: the time of the git shim in Rust and in Go

Every git command that an agent runs in a tent goes through [the git shim](../design/git.md#what-happens-to-a-command) first.
How long does a command wait for the shim of `tenter`,
and how long for [the one of `tenter-tent`](../design/rust.md#the-git-shim)?

```yaml
status:   open
outcome:  open; the Rust shim takes 1.0 to 1.4 ms less for each command; for git status in a small repository that is 38 to 41 % of the whole. From the file that holds all of tenter it takes 0.08 to 0.10 ms more
date:     2026-12-28; 2026-12-30 for the file that holds all of tenter
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, processor governor powersave
tools:    on 2026-12-28, tenter and tenter-tent, both at 6bbbfa2; on 2026-12-30, tenter-tent at 6bbbfa2 and tenter at 43c526d; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1
method:   200 runs of each command with each shim, in turn, in each of three rounds, on a machine that was busy with other work
```

## Answer

- **The Rust shim is 1.0 to 1.4 ms faster in every case and every round**, by the medians.
- **It holds the 0.7 to 0.9 ms that a small trial shim in Rust took before.**
  A command that only asks took 0.49 to 0.74 ms, with `true` in the place of git.
- **A whole `git status` takes 1.7 to 2.4 ms with it, and 2.8 to 3.8 ms with the Go shim.**
  The difference is 38 to 41 % of the time with the Go shim.
- **From the file that holds all of tenter, the Rust shim starts 0.08 to 0.10 ms later**
  than from the smaller file of the figures above, as [a later run](#from-the-file-that-holds-all-of-tenter) shows.

## From the file that holds all of tenter

On 2026-12-30 the Rust program did everything but the proxy, and was the file `tenter`.
Its shim was timed at 43c526d against that of `tenter-tent` at 6bbbfa2, the build of the figures below.
This is case 1, a command that only asks, with `true` as git. All times are in milliseconds:

| Round | Load | 6bbbfa2 | 43c526d | Difference | Directly |
| --- | --- | --- | --- | --- | --- |
| 1, median | 2.60 | 0.60 | 0.68 | 0.08 | 0.38 |
| 2, median | 2.60 to 2.55 | 0.64 | 0.72 | 0.08 | 0.39 |
| 3, median | 2.55 | 0.61 | 0.71 | 0.10 | 0.38 |
| 1, 95th percentile | 2.60 | 0.82 | 0.94 | 0.12 | 0.54 |
| 2, 95th percentile | 2.60 to 2.55 | 0.84 | 0.92 | 0.08 | 0.57 |
| 3, 95th percentile | 2.55 | 0.78 | 0.92 | 0.14 | 0.53 |

The files that were mounted as `git`:

| Commit | Size in bytes | SHA-256 |
| --- | --- | --- |
| 6bbbfa2 | 2477816 | `9685c2d1e3fc7c7047d254f6aa65c47c53d4eca9ac67baa42a14d56a9c4ed90e` |
| 43c526d | 6344840 | `3f478f46423353d4eab646b256c51aa9252ca4540f8ef2b038206f57ddded417` |

- **The runs** were 200 of each in each round, by turns, and what went first changed each time.
  The tent was made by hand as [below](#how-it-was-measured), with a new and empty repository.
- **The shim ran each time.** In a round that was not timed, a stand-in at `/run/tenter/git` counted its starts.
  200 runs of each shim started it 200 times.
- The two runs of this report are not compared with each other, since the load was another.

## The figures

All times are in milliseconds. "Directly" is the program in the place of the real git, started without a shim.
The difference is Go less Rust.

**Medians:**

| Case | Round | Go | Rust | Difference | Directly |
| --- | --- | --- | --- | --- | --- |
| 1. A command that only asks, `true` as git | 1 | 1.61 | 0.52 | 1.09 | 0.29 |
| | 2 | 1.51 | 0.49 | 1.01 | 0.29 |
| | 3 | 2.17 | 0.74 | 1.42 | 0.42 |
| 2. `git status`, the real git | 1 | 2.96 | 1.76 | 1.20 | 1.50 |
| | 2 | 2.85 | 1.71 | 1.14 | 1.43 |
| | 3 | 3.76 | 2.35 | 1.41 | 1.95 |
| 3. A command that the shim waits for, `true` as git | 1 | 1.87 | 0.73 | 1.15 | 0.30 |
| | 2 | 1.71 | 0.68 | 1.03 | 0.30 |
| | 3 | 2.25 | 0.89 | 1.36 | 0.40 |
| 4. `git add` to a stand-in for the git guard | 1 | 2.29 | 1.10 | 1.19 | |
| | 2 | 2.67 | 1.28 | 1.39 | |
| | 3 | 2.62 | 1.28 | 1.34 | |

**95th percentiles:**

| Case | Round | Go | Rust | Difference | Directly |
| --- | --- | --- | --- | --- | --- |
| 1. A command that only asks, `true` as git | 1 | 2.26 | 0.76 | 1.51 | 0.45 |
| | 2 | 1.89 | 0.66 | 1.23 | 0.41 |
| | 3 | 2.80 | 0.96 | 1.84 | 0.62 |
| 2. `git status`, the real git | 1 | 3.69 | 2.25 | 1.45 | 1.95 |
| | 2 | 3.37 | 2.10 | 1.26 | 1.84 |
| | 3 | 5.09 | 3.20 | 1.90 | 2.67 |
| 3. A command that the shim waits for, `true` as git | 1 | 2.30 | 0.99 | 1.30 | 0.39 |
| | 2 | 2.24 | 0.91 | 1.33 | 0.43 |
| | 3 | 2.86 | 1.16 | 1.71 | 0.53 |
| 4. `git add` to a stand-in for the git guard | 1 | 3.09 | 1.56 | 1.53 | |
| | 2 | 3.33 | 1.65 | 1.68 | |
| | 3 | 3.51 | 1.82 | 1.70 | |

The load average over one minute was 6.8 to 6.5 in round 1, 6.5 to 6.1 in round 2 and 6.1 in round 3.
The cases of round 3 with `true` or `git status` were slower for both shims and for the program without a shim.
The load average does not show why, and the cause was not looked for.

## What the shim adds

This is the median with the shim less the median without it, over the three rounds:

| Case | Go | Rust |
| --- | --- | --- |
| 1. A command that only asks | 1.2 to 1.7 ms | 0.2 to 0.3 ms |
| 2. `git status` | 1.4 to 1.8 ms | 0.3 to 0.4 ms |
| 3. A command that the shim waits for | 1.4 to 1.9 ms | 0.4 to 0.5 ms |

- **Against the trial shims:** they were timed with `true` too, and took 0.65 to 0.68 ms as a static program in Rust,
  0.88 to 0.91 ms with a shared C library, and 2.14 to 2.22 ms for `tenter`.
  `true` alone took 0.37 to 0.39 ms then, so the static one added about 0.3 ms.
  The real shim in Rust is static as well, and adds about as much, though it does more.
  The trial was a separate run on a machine with as many processors and the same kernel version,
  with `tenter` at commit 7799aa8 and a load average of 1.3 to 2.2.
  Both the Go shim and `true` alone took less time in rounds 1 and 2 here than they did then,
  so the two runs compare only roughly.
  Round 3, where the Go shim took 2.17 ms and so was closest to the trial,
  had the Rust shim at 0.74 ms, above the static trial shim but within 0.7 to 0.9.
- **The gain is nearly the same in every case.** That fits a cost of starting the program, and not of what the shim does.
  In case 1, seen once with `strace`, the Go shim made more than 200 system calls before it became git,
  and the Rust shim fewer than 40.
  Most of those of Go set up signals, memory and threads.
- **A larger repository makes the share smaller**, since git then takes longer and the shim does not.

## What the figures leave out

- The way of a real commit through the git guard and its rooms.
  Case 4 ends at a stand-in that does nothing, so it holds only the shim's part and one question to git about the git folder.
- The system call filter, Landlock and the many mounts of a real tent. Both shims were timed without them.
- The start of the tent.

## How it was measured

- **The shims** were built from the same commit, with `CGO_ENABLED=0 go build` and `cargo build --release --locked`.
  The files are 14.9 MB and 2.5 MB.
- **The tent** was made by hand with `bwrap`, with namespaces of its own, `/usr` for reading
  and only a few variables in its environment.
  Both shims lay in the same tent, each as a file called `git` in a folder of its own, with the same `/run/tenter/git`.
  That was the real git for cases 2 and 4, and `/usr/bin/true` for cases 1 and 3.
- **The repository** was made for this, with 300 text files in 20 folders, 1.3 MB in all, and one commit.
  Its files could be written in the tent, and its git folder could not.
- **The commands** were `git status` in cases 1 and 2, `git merge` with a name in case 3, and `git add` of one file in case 4.
- **The timer** was a small Go program inside the tent.
  It took the time from right before it started the command until the command had ended, so starting a process is in every figure.
  Input, output and errors were `/dev/null`.
  It ran the shims and the direct start one after the other, and changed who went first each time.
- **The stand-in for the guard** was a process in the tent that read each request to its end and sent a fixed answer at once.
- **Before the timing**, each command ran once with each shim. `git status` said the same as without a shim,
  and `git add` wrote the answer of the stand-in. Every timed run ended with exit code 0.
- **The 95th percentile** is the 190th of the 200 times in order.

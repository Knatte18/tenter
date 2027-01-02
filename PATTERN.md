# The rules for the code

`(test)` marks a rule that a test enforces.

## Commands

- `PATTERN-one-command-table` — every command: it stands in the one table of the Rust module `cli`, and has a one-line help text. What tenter is started for in a camp, or when a tent is gone, runs before that table is read. Errors are plain text. (test)

## What a tent opens

- `PATTERN-closed-until-opened` — anything a tent of a camp can reach: only the policy and the packs it uses open it. Code opens nothing on its own beyond [what every tent has](docs/design/camp.md#what-every-tent-has) and [the camp's `_tenter`](docs/design/paths.md#tenters-own-folders). Only the one tent of [`tenter learn`](docs/design/packs.md#making-a-pack-with-tenter-learn) has more: all of `/usr` for reading and every address, and in return no login, no command under `outside` and no git door.
- `PATTERN-general` — code outside the tests: what one program needs, such as Claude, lies in a pack. The code may know only git, the programs tenter itself starts, the protected names, the list of shipped packs, the places that `tenter learn` never proposes since logins often lie there, the folders that many programs share, and names in help and examples.
- `PATTERN-decide-then-build` — making a tent of a camp: the Rust module `decide` makes the finished list from the policy and its packs, and starts no program. The module `tent` builds what the list says, never reads the policy, and decides nothing about what is open. (test)
- `PATTERN-one-form` — what Go and Rust both read or decide: it stands in `docs/design/rust.md`, with examples in one folder that the tests of both languages read. Nothing else is kept in both. (test)

## What runs unseen

- `PATTERN-nothing-forgotten` — a process, thread or goroutine in the background: it has one owner and a clear end. A camp has [one daemon](docs/design/camp.md#the-camp-daemon), and the daemon has one proxy, which ends with it. A camp with commands that run outside also has [one door process](docs/design/doors.md#the-door-process), which stops the commands it started when it ends, and `tenter down` ends both.

## Secrets and text

- `PATTERN-secrets-and-text` — a real key the proxy puts in is never written to a log, a screen or a tent. Text from an agent goes through the Rust module `escape` before tenter prints it or writes it in a file to be read. The network log has a question mark for each sign that is not visible ASCII or a space.

## Tests

- `PATTERN-attacked-locks` — every lock: a test tries to break it, and shows that [the same attack succeeds without it](docs/design/tests.md#how-a-test-is-made). A test that cannot run fails, and is never skipped.

## Rust

- `PATTERN-unsafe-in-one-file` — Rust code: `unsafe` stands only in `rust/src/kernel.rs`, with its reason beside each block. It is for calls between fork and exec, taking over an open file by its number, setting what a signal does or blocking one in a thread, and having the C library give freed memory back to the kernel.

## Libraries

- `PATTERN-few-dependencies` — a new library, in Go or in Rust: choose a known and well kept one without asking, and say in the change description which you added and why. Ask the owner of the repository first only about a doubtful one, such as one that is little known or no longer kept. The tests hold the lists of the direct ones, and a new one goes into its list in the same change. (test)

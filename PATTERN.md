# The rules for the code

`(test)` marks a rule that a test enforces.

## Commands

- `PATTERN-cobra` — every command: it is in the one table in `rust/src/cli/commands.rs`, and has a one-line help text, as `rust/tests/commands.rs` tests. The help and the completion scripts are made from that table. A command that Go still does is also in the one Cobra tree in `internal/cli`, the only package that imports Cobra, with the same line and options, as `examples/commands.json` holds both sides to. What tenter is started for in a camp, or when a tent is gone, runs before Cobra. Errors are plain text. (test)

## What a tent opens

- `PATTERN-closed-until-opened` — anything a tent of a camp can reach: only the policy and the packs it uses open it. Code opens nothing on its own beyond [what every tent has](docs/design/camp.md#what-every-tent-has) and [the camp's `_tenter`](docs/design/paths.md#tenters-own-folders).
- `PATTERN-general` — code outside the tests, in Go and in Rust: what one program needs, such as Claude, lies in a pack. Code may know only git, the programs tenter itself starts, the protected names in `rust/src/policy`, the list of shipped packs in `rust/src/packs`, and names in help and examples.
- `PATTERN-decide-then-build` — making a tent of a camp: the Rust module `decide` makes the finished list from the policy and its packs, and starts no program. The module `tent` builds what the list says, never reads the policy, and decides nothing about what is open. (test)
- `PATTERN-one-form` — what Go and Rust both read or decide: it stands in `docs/design/rust.md`, with examples in one folder that the tests of both languages read. Nothing else is kept in both. (test)

## What runs unseen

- `PATTERN-nothing-forgotten` — a process, thread or goroutine in the background: it has one owner and a clear end. A camp has [one daemon](docs/design/camp.md#the-camp-daemon), and the daemon has one proxy, which ends with it.

## Secrets and text

- `PATTERN-secrets-and-text` — real keys and text from an agent: a real key that the proxy puts in is never written to a log, a screen or a tent. Text from an agent goes through `internal/escape` before it stands in what tenter itself prints or writes in a file for someone to read, and through `rust/src/escape.rs` before the program in `rust/` prints it. The network log instead has a question mark for each sign that is not visible ASCII or a space.

## Tests

- `PATTERN-attacked-locks` — every lock: a test tries to break it, and shows that [the same attack succeeds without it](docs/design/tests.md#how-a-test-is-made). A test that cannot run fails, and is never skipped.

## Rust

- `PATTERN-unsafe-in-one-file` — Rust code: `unsafe` stands only in `rust/src/kernel.rs`, with its reason beside each block. It is for calls between fork and exec, taking over an open file by its number, and setting what a signal does or blocking one in a thread.

## Libraries

- `PATTERN-few-dependencies` — a new library, in Go or in Rust: choose a known and well kept one without asking, and say in the change description which you added and why. Ask the owner of the repository first only about a doubtful one, such as one that is little known or no longer kept. The tests hold the lists of the direct ones, and a new one goes into its list in the same change. (test)

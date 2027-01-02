# Updating tenter

The [README](../README.md#install-it) says how to update.
This page is for those who come from an earlier version.

## Coming from an earlier version

`tenter camps` lists your camps.
Once `tenter up` has been run for each of them, you can delete the file `tenter-tent`, which `v1.2.0` and `v1.1.0` had.

- `tenter up` names these running tents, which you must start again:
  - Tents of `v1.1.0` or older have no network and no commits after the update.
  - Tents of `v1.2.0` to `v1.6.0` keep their network, but the commands of the git door fail in them, such as `git commit`.
    One without `git` loses nothing, and is not named for this.
    Nor is one that was started with an empty line `git`, such as `git: []`.
- `tenter outside` works in tents of `v1.6.0` or newer, and `tenter ask` in those of `v1.3.0` or newer.
- `tenter list`, run in a project, shows when each of its tents was started, so you can find those from before the update.
- An entry under `outside` with `run` or `arguments`, as `v1.6.0` had it, is refused in a policy and in a pack.
  The message shows the same entry in the new form. `testdb: {run: testdb, arguments: any}` is now:

  ```yaml
  outside:
    testdb: {doorman: testdb}
  ```

  An entry with `run` alone is now a fixed command, such as `start-db: docker start testdb`.
- An entry under `outside` with the name `git` now [takes the place of tenter's git door](design/git.md#a-doorman-of-your-own),
  and `tenter up` asks for a new yes to it. Give it another name to keep the git door.
- In a tent from before the update, a command under `outside` is called only with `tenter outside`, and not by its name alone.
- An entry under `outside` with the name `tenter` is refused. Give it another name.
- **A policy with the pack `git` and no line `git` no longer lets the agent commit.**
  Run `tenter add git` in the project, which adds `git: [add, commit]`. `tenter up` names a policy that lacks the line.

## Building an old release

The releases `v1.2.0` and `v1.1.0` are `tenter` and `tenter-tent`, without `tenter-proxy`.
Build both from a clone of the release you want, here `v1.2.0`:

```sh
git clone --branch v1.2.0 https://github.com/Knatte18/tenter.git
cd tenter
cargo build --release --locked
install -D target/x86_64-unknown-linux-gnu/release/tenter-tent ~/.local/bin/tenter-tent
CGO_ENABLED=0 go build -o ~/.local/bin/tenter ./cmd/tenter
```

The release `v1.0.0` is `tenter` alone, which makes the tents itself and needs no Rust:

```sh
CGO_ENABLED=0 GOBIN=~/.local/bin go install github.com/Knatte18/tenter/cmd/tenter@v1.0.0
```

## Before tenter v1

The earlier tenter lives in [tenter-legacy](https://github.com/Knatte18/tenter-legacy), and is kept for reference only.
Its releases, `v0.1.0` to `v0.17.0`, were published under the module path `github.com/Knatte18/tenter`,
which this repository keeps.

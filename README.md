# tenter

tenter runs a program on Linux in a tent: the program sees only the folders, commands and network addresses you list.
Nothing else on the machine exists for it.

It is for running code you do not fully trust, such as a coding agent or the tests it wrote, on your own machine under your own user.

## Status

This is a new tenter, written from scratch.
Its tents work, with the folders, programs and network addresses you list.
Your real logins stay outside them, and are renewed there.
[The pack `claude`](docs/design/claude.md) runs Claude Code this way, but has so far been tried only with a stand-in for it.

`git add` and `git commit -m` work in the tent, also where tenter locks `.git`.
There, `git commit` takes what is staged, and `git add` still refuses all when it meets a closed file,
a file that needs a filter, or another repository.

There is no release. With Go and `bwrap` installed, build it from a clone:

```sh
CGO_ENABLED=0 go build -o ~/.local/bin/tenter ./cmd/tenter
```

[docs/design](docs/design/README.md) holds the design,
and [the plan](docs/design/plan.md#built-in-this-order) says what is built and what comes next.

The earlier tenter lives in [tenter-legacy](https://github.com/Knatte18/tenter-legacy), and is kept for reference only.
Its releases, `v0.1.0` to `v0.17.0`, were published under the module path `github.com/Knatte18/tenter`, which this repository keeps.

## License

Apache License 2.0, see [LICENSE](LICENSE).

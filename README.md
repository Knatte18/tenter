# tenter

tenter runs a program on Linux in a tent: the program sees only the folders, commands and network addresses you list.
Nothing else on the machine exists for it.

It is for running code you do not fully trust, such as a coding agent or the tests it wrote, on your own machine under your own user.

## Status

This is a new tenter, written from scratch.
Its tents work, with the folders, programs and network addresses you list.

These do not work yet:

- The proxy puts in a login that you keep up to date yourself, but renews none: `expires` and `renew` are refused.
  `tenter up` does not ask about the logins that a pack uses, so read a pack with a `login` before you use it.
- There is no log of the network, and no limit on how much of the proxy one tent can use.
- `git add` and `git commit` do not work in a repository that was there when the tent started.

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

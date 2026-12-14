# Starting tenter on a kernel without Landlock ABI 9

This study drives `tenter run` where Landlock is missing or older than ABI 9:
what tenter says, what the start still confines, and whether anything reports a confinement it does not have.
The status of its two gaps is `open`.

## What ran, and what did not

No kernel without Landlock ABI 9 was available, so **no check ran on such a kernel**.
The machine used is Linux 7.3.0-1007-oem on amd64, which reports Landlock ABI 11 and enforces every layer.

The missing kernel is simulated at the report alone:
`approval.LandlockABIForTests` answers the report's ABI request, and only test code sets it.
From there a start takes its real path: the report names `landlock` missing,
and the confined child installs the seccomp filter without a Landlock ruleset.
The kernel of the machine still has Landlock, so these runs do not show
how the rest of a start behaves on an older kernel, such as its namespaces, mounts and seccomp filter.

The simulated answers are ABI 8 and Landlock absent (`ENOSYS`).
The tests live in `cli/landlock_missing_linux_test.go` and ran with `GOFLAGS=-trimpath`,
with and without `TENTER_REQUIRE_LANDLOCK=1`.

## What tenter does

`TestStartOnAKernelWithoutLandlockRefusesOrStartsSayingWhatIsMissing` covers each row for both answers.

| Start | Result |
| --- | --- |
| Approved without `landlock` | Starts with less, printing `tenter: not enforced: landlock (<why>; ...)` |
| Approved with `landlock` | Refused with 125: `landlock was enforced when config <dir> was approved and is missing now; run tenter approve` |
| `required: true` | Refused with 125, naming why |
| A `git_check` section | Refused with 125, naming why |

The dropped-layer refusal does not say why Landlock is missing; `tenter approve`, which it names, shows the report.

On this machine's own kernel the first two starts print nothing and succeed.

## What still holds

`TestStartWithoutLandlockKeepsTheMountsTheNetworkNamespaceAndTheFilter` drives one start told of ABI 8.

| Check | Result |
| --- | --- |
| Write to a read-only file, create in a read-only directory | held, `EROFS` |
| Write to the config directory, which lies under a `write` grant | held, `EROFS` |
| Write outside every grant | held, `EROFS` |
| Rename of a pinned directory, above a read-only path and above a forbidden name | held, `EBUSY` |
| A `missing: forbid` path that appears | held: the start ends with 125 and the path is renamed aside |
| Network namespace: `lo` alone, no route out, no connect to a listener of the host | held |
| Seccomp filter: the confinement probe finds a restriction | held |

Lost, as [what a missing layer lets through](../limits.md#what-a-missing-layer-lets-through) states:
a file outside every grant is readable.
Lost, and not stated there: under `local_tcp: deny` the program binds and connects on its own loopback.

## Gaps

Both are pinned by a test that skips with the reason, and neither is fixed.

1. **A nested start claims Landlock.**
   A nested start without `landlock` prints its not-enforced line and then
   `this start adds its grants under Landlock and seccomp`.
   The second line reports a confinement the start does not have.
   Pinned by `TestNestedStartWithoutLandlockClaimsNoLandlock`.
2. **The lost TCP fence goes unsaid.**
   `network.local_tcp: deny` is Landlock's TCP layer.
   With the namespaces enforced, a start without `landlock` leaves the program's loopback open,
   and neither its line nor [limits.md](../limits.md) says so.
   Pinned by `TestNotEnforcedLineNamesTheLocalTCPFenceItLoses`.

The network namespace still keeps the program from the host's loopback, so the second gap reaches
only what runs inside the start.

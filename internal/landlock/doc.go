// Package landlock judges whether the kernel can run a restriction and applies it to the calling process.
// Restrict applies a Landlock ruleset with the signal and abstract-socket scopes and an optional TCP layer.
// The TCP layer may let the process connect to chosen ports.
// A static seccomp filter follows the ruleset, and the restriction holds every process the caller starts.
// The filter kills a process that calls prctl with ProbeOption, the confinement probe's call.
// A Filter can have it refuse io_uring_setup too.
// RestrictWithoutLandlock installs the filter without a ruleset.
// The package holds the Landlock ABI 9 filesystem rights, the Rule type a ruleset is built from and the TCP fence.
package landlock

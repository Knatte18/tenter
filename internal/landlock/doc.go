// Package landlock judges whether the kernel can run a restriction and applies it to the calling process.
// The restriction is a Landlock ruleset with the signal and abstract-socket scopes, followed by a static seccomp filter,
// and it holds every process the caller starts.
// The package holds the Landlock ABI 9 filesystem rights and the Rule type a ruleset is built from.
package landlock

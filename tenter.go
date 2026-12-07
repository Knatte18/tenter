// Package tenter confines a process tree on Linux with Landlock.
//
// CheckKernel and CheckLegacyTIOCSTI judge whether the kernel can run a restriction safely.
// LoadGrants reads the default grant list and merges a caller's grants file over it by name.
// ResolvePathGrants resolves the grants on the machine, and RulesFromPathGrants turns them into Landlock rules.
// Restrict applies the rules, with a seccomp filter, to the calling process and every process it starts.
// ContractOf states a ruleset as what a restricted process may do.
package tenter

// Version is tenter's release version in semantic-version form, without a leading v.
const Version = "0.0.0-dev"

// Package tenter confines a process tree on Linux with Landlock.
//
// CheckKernel and CheckLegacyTIOCSTI judge whether the kernel can run a restriction safely.
// LoadGrants reads the caller's grants file, the only source of what a restriction allows;
// tenter grants nothing of its own.
// ResolvePathGrants resolves the grants on the machine, and RulesFromPathGrants turns them into Landlock rules.
// Restrict applies the rules, with a seccomp filter, to the calling process and every process it starts.
// ContractOf states a ruleset as what a restricted process may do.
// OpenBeneath and OpenRegularBeneath open a path under a root and follow no symbolic link on the way.
//
// The package is the module's one public surface over the implementation under internal/:
// its types are aliases for the internal types, and its functions delegate to the internal ones unchanged.
package tenter

// Version is tenter's release version in semantic-version form, without a leading v.
const Version = "0.0.0-dev"

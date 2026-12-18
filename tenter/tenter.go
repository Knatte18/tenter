// Package tenter confines a process tree on Linux with Landlock.
//
// CheckKernel and CheckLegacyTIOCSTI judge whether the kernel can run a restriction safely.
// LoadPolicy reads the caller's grants file, the only source of what a restriction allows;
// tenter grants nothing of its own.
// ParsePolicy checks the file's content once read.
// The file's grants list the paths a program reaches.
// Its env section lists the environment variables the program keeps or is given.
// Its network section names the network the program reaches, with the proxy that serves it under network.access proxy.
// CheckEnv and CheckNetwork check those two sections for a caller that builds them itself.
// FillPlaceholders gives the file's placeholders their values for one start.
// KeptEnvironment, ExpandEnvSet and ProgramEnvironment build the environment a program gets.
// ResolvePathGrants resolves the grants on the machine, and RulesFromPathGrants turns them into Landlock rules.
// ResolveGitCheckTrees resolves the file's git_check entries into the trees a start checks.
// SnapshotGitPlaces records those trees' git places before a start.
// CheckGitPlaces renames aside what the program wrote or changed there after it.
// JudgeGitPlaces judges the trees whole for a caller that freezes starts.
// LocateGitRepository finds a directory's repository, and ReadGitIndexGitlinks reads an index's gitlinks.
// JudgeGitChange judges one change to those trees.
// WalkWatchedGitDirectory walks one directory with its watches armed.
// Both serve a watcher that renames what the program made while it runs:
// each answers a GitJudgment, which the watcher renames once it has ended the start.
// ProtectedFiles lists the files a policy protects.
// CheckProtectedFiles refuses a grant that lets the program write or remove one, or open a lock or credential file.
// CheckApprovalStore refuses a write or socket grant over or inside the approval store ApprovalStorePath names.
// CheckDevptsWithoutNamespaces refuses a grant that reaches /dev/pts, for a process restricted without namespaces.
// ReadCredential reads a trusted route's credential.
// Restrict applies the rules, with a seccomp filter, to the calling process and every process it starts;
// RestrictWithTCPFence adds Landlock's TCP layer.
// Neither confines the rest of the network: the network namespace a program runs in comes from `tenter run` alone.
// Confined reports whether the caller already runs restricted.
// CheckApproval answers whether the config directory's approval lets a start run.
// NewProxyServer serves the proxy, its trusted routes included, on listeners the caller holds;
// NewEventWriter records its events, and ListenProxyUnix binds its unix listener.
// ProxyUnixLockPath names the lock file that listener's bind holds.
// NewBudgetCounter and NewDailyCounter count the program's uploads against its budgets under log or enforce;
// the daily budget is shared across starts through a state file, in leases of DailyLeaseBytes.
// ContractOf states a ruleset and a network policy as what a program `tenter run` starts may do.
// OpenBeneath and OpenRegularBeneath open a path under a root and follow no symbolic link on the way.
//
// The package is the module's one public surface over the implementation under internal/:
// its types are aliases for the internal types,
// and its functions but Restrict and CheckApproval delegate to the internal ones unchanged.
// Restrict passes no TCP layer, and CheckApproval composes the internal calls of a start's approval check.
package tenter

// Version is tenter's version in semantic-version form, without a leading v.
// On main it is the next release's version with a -dev suffix;
// in the commit a release tag points at, it is that release's own version.
const Version = "0.15.0-dev"

// facade.go names the implementation's types and functions for importers outside the module:
// each type is an alias for an internal type, and each function but Restrict delegates to an internal one unchanged.
// Restrict passes no TCP layer.

package tenter

import (
	"os"

	"github.com/Knatte18/tenter/internal/beneath"
	"github.com/Knatte18/tenter/internal/contract"
	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
)

// Rule is one Landlock path rule of a ruleset: a path, the rights granted on it and a label naming its source.
type Rule = landlock.Rule

// TCPFence is the Landlock TCP layer of a restriction: unfenced, or fenced against every TCP bind and connect.
type TCPFence = landlock.TCPFence

// Grant is one entry of a grants file: a kind, a path and the access names granted on it.
type Grant = grants.Grant

// GrantPlaces carries the directories the placeholders of a grant's path stand for.
type GrantPlaces = grants.GrantPlaces

// PathGrant is a path grant resolved on the machine: one existing path and the Landlock rights it takes.
type PathGrant = grants.PathGrant

// Policy is a checked grants file: its grants by name, and the environment and network its program gets.
type Policy = grants.Policy

// EnvPolicy is a grants file's env section: the names of the environment variables the program keeps from its caller.
type EnvPolicy = grants.EnvPolicy

// NetworkPolicy is a grants file's network section: what the program reaches over the network.
// Its TCPFence method answers the Landlock TCP layer the section asks for.
type NetworkPolicy = grants.NetworkPolicy

// Contract is a ruleset stated as what a process restricted by it may do, for a reader who knows no Landlock.
type Contract = contract.Contract

// InsideContract lists each path a ruleset grants once, under the widest of read, execute and write it allows.
type InsideContract = contract.InsideContract

// OutsideContract lists what a restricted process reaches beyond the paths its ruleset grants.
type OutsideContract = contract.OutsideContract

const (
	// AccessResolveUnix is the Landlock right to connect to a unix socket file.
	AccessResolveUnix = landlock.AccessResolveUnix
	// HandledAccess is every filesystem right Landlock ABI 9 defines, the rights a restriction handles.
	HandledAccess = landlock.HandledAccess
	// GrantKindPath is the kind of a grant that grants its access on its path, the one kind a grant may have.
	GrantKindPath = grants.GrantKindPath
	// TCPUnfenced handles no network right, so the ruleset leaves every TCP bind and connect open.
	TCPUnfenced = landlock.TCPUnfenced
	// TCPFenced handles binding and connecting TCP sockets and grants neither,
	// so a restricted process binds and connects no TCP port, on loopback included.
	TCPFenced = landlock.TCPFenced
	// NetworkAccessNone is the network.access that keeps the program on a loopback interface of its own.
	NetworkAccessNone = grants.NetworkAccessNone
	// LocalTCPDeny is the network.local_tcp that lets the program bind and connect no TCP port, on loopback included.
	LocalTCPDeny = grants.LocalTCPDeny
	// LocalTCPAllow is the network.local_tcp that lets the program bind and connect TCP ports on its own loopback.
	LocalTCPAllow = grants.LocalTCPAllow
)

// CheckKernel judges the answer of LandlockABI, refusing a kernel without Landlock or with an ABI below 9.
// Each refusal names the way forward: boot a kernel of Linux 7.1 or later.
func CheckKernel(abi int, err error) error {
	return landlock.CheckKernel(abi, err)
}

// LandlockABI asks the kernel for its Landlock ABI version.
// It answers the errno the kernel returns when Landlock is disabled or absent.
// It answers errors.ErrUnsupported everywhere but Linux amd64 and arm64.
func LandlockABI() (int, error) {
	return landlock.LandlockABI()
}

// CheckLegacyTIOCSTI judges the trimmed content of the kernel's `dev.tty.legacy_tiocsti` setting, refusing all but 0.
// A restricted program shares its caller's controlling terminal, so any other value lets it type into that terminal.
// The refusal names the way forward: set the setting to 0 as root.
func CheckLegacyTIOCSTI(value string) error {
	return landlock.CheckLegacyTIOCSTI(value)
}

// Restrict puts the calling process and all its threads under a restriction granting rules, which no process can lift.
// It first closes every descriptor the process inherited above standard error.
// A descriptor keeps the rights it was opened with after the restriction.
// It sets no_new_privs and applies a Landlock ruleset granting rules, with the signal and abstract-socket scopes.
// It then installs a seccomp filter, which refuses clone3 and every system call of a foreign ABI.
// It confines no network: the ruleset handles no network right, for a caller that confines the network itself.
// It fails naming the path of a rule whose path cannot be opened.
// It refuses with errors.ErrUnsupported everywhere but Linux amd64 and arm64.
func Restrict(rules []Rule) error {
	return landlock.Restrict(rules, landlock.TCPUnfenced)
}

// RestrictWithTCPFence restricts the calling process and all its threads as Restrict does, with the TCP layer tcp.
// Under TCPFenced the process and every process it starts bind and connect no TCP port.
// The layer confines TCP alone.
// The network namespace that keeps the program off the machine's network is the caller's to set up.
// It refuses with errors.ErrUnsupported everywhere but Linux amd64 and arm64.
func RestrictWithTCPFence(rules []Rule, tcp TCPFence) error {
	return landlock.Restrict(rules, tcp)
}

// LoadPolicy answers the checked policy of the grants file at path, which is all a start built from it allows.
// It refuses an empty path, a file it cannot read, and one that is not valid YAML.
// It refuses a file holding more than one YAML document.
// It refuses an unknown key at any level, a key of a network section this tenter does not serve included.
// It refuses a file that holds no grant, and a grant that is not valid, naming the grant.
// It refuses a file without an env or a network section, and a section CheckEnv or CheckNetwork refuses.
func LoadPolicy(path string) (Policy, error) {
	return grants.LoadPolicy(path)
}

// LoadGrants answers the grant list of the grants file at path by name, which is all a restriction built from it allows.
// It refuses every file LoadPolicy refuses.
func LoadGrants(path string) (map[string]Grant, error) {
	return grants.LoadGrants(path)
}

// CheckEnv refuses an env section that keeps a name which is empty or holds `=`, since neither names a variable.
// The refusal reads as a predicate on the section's file, such as `lists "A=B" under env.keep, ...`.
func CheckEnv(env EnvPolicy) error {
	return grants.CheckEnv(env)
}

// CheckNetwork refuses a network section whose access is not none, proxy included, which this tenter does not serve.
// It refuses one whose local_tcp is neither deny nor allow.
// An empty value counts as a key the section does not set.
// The refusal reads as a predicate on the section's file, such as `sets no network.access; must be none`.
func CheckNetwork(network NetworkPolicy) error {
	return grants.CheckNetwork(network)
}

// KeptEnvironment answers the NAME=value entries of environ, a process's environment, whose names keep lists.
// The entries follow keep's order, and a name keep lists twice is kept once.
// A name environ does not set is skipped, and one environ sets twice keeps its first value, as getenv answers it.
func KeptEnvironment(environ, keep []string) []string {
	return grants.KeptEnvironment(environ, keep)
}

// GrantsOf answers the grants of grantList whose kind is kind, in the order of their names.
func GrantsOf(grantList map[string]Grant, kind string) []Grant {
	return grants.GrantsOf(grantList, kind)
}

// ResolvePathGrants resolves grantList on this machine in the order of its names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches, in sorted order.
// A path that does not exist gets no grant, so a grant naming a file this machine lacks grants nothing.
// A grant carries the path with every symbolic link resolved, which is what its rule covers.
func ResolvePathGrants(grantList map[string]Grant, places GrantPlaces) ([]PathGrant, error) {
	return grants.ResolvePathGrants(grantList, places)
}

// RulesFromPathGrants answers one Landlock rule per resolved path grant, in their order, labelled with the grant's name.
// A rule on a single file drops the rights Landlock refuses on a path that is not a directory.
func RulesFromPathGrants(resolved []PathGrant) []Rule {
	return grants.RulesFromPathGrants(resolved)
}

// ExpandGrantPath answers path with its opening `~` replaced by the home directory places names.
// It fails for a path that is empty, or that is neither absolute nor opens with `~` as a whole path element.
func ExpandGrantPath(path string, places GrantPlaces) (string, error) {
	return grants.ExpandGrantPath(path, places)
}

// GrantAccess answers the Landlock rights the access names grant together.
func GrantAccess(names []string) uint64 {
	return grants.GrantAccess(names)
}

// ContractOf answers the contract of the Landlock rules rules, which keeps their order, under the network policy network.
// A rule that grants write lands in Write, else one that grants execute in Execute, else one that grants read in Read.
// A rule that grants only making sockets lands in Sockets, and one that grants connecting lands in Connect as well.
// The network reach follows network's access and local_tcp, and is never open.
// It holds only for a program `tenter run` starts, which runs in a network namespace of its own;
// a process that Restrict or RestrictWithTCPFence restricts gets no such namespace.
// The signals are the same for every ruleset the restriction applies.
// It panics on a network policy CheckNetwork refuses.
func ContractOf(rules []Rule, network NetworkPolicy) Contract {
	return contract.ContractOf(rules, network)
}

// OpenBeneath opens rel under root with flags and mode, and follows no symbolic link on the way.
// A link anywhere on the path, or a rel that leaves root, fails with the kernel's error, which names root and rel.
// It fails everywhere but Linux.
func OpenBeneath(root, rel string, flags int, mode uint32) (*os.File, error) {
	return beneath.OpenBeneath(root, rel, flags, mode)
}

// OpenRegularBeneath opens the regular file at path, which lies under root, for reading.
// A symbolic link at root, at path or between them fails the open, and so does a file that is not regular.
// An absent file is an error matching fs.ErrNotExist.
// It fails everywhere but Linux.
func OpenRegularBeneath(root, path string) (*os.File, error) {
	return beneath.OpenRegularBeneath(root, path)
}

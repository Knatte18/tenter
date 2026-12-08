// facade.go names the implementation's types and functions for importers outside the module:
// each type is an alias for an internal type, and each function delegates to an internal one unchanged.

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

// Grant is one entry of a grants file: a kind, a path and the access names granted on it.
type Grant = grants.Grant

// GrantPlaces carries the directories the placeholders of a grant's path stand for.
type GrantPlaces = grants.GrantPlaces

// PathGrant is a path grant resolved on the machine: one existing path and the Landlock rights it takes.
type PathGrant = grants.PathGrant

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
// It fails naming the path of a rule whose path cannot be opened.
// It refuses with errors.ErrUnsupported everywhere but Linux amd64 and arm64.
func Restrict(rules []Rule) error {
	return landlock.Restrict(rules)
}

// LoadGrants answers the grant list of the grants file at path by name, which is all a restriction built from it allows.
// It refuses an empty path, and a file that holds no grant.
// It refuses a file it cannot read, one that is not valid YAML, and one holding an unknown key at any level.
// It refuses a file holding more than one YAML document.
// It refuses a grant that is not valid, naming the grant.
func LoadGrants(path string) (map[string]Grant, error) {
	return grants.LoadGrants(path)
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

// ContractOf answers the contract of the Landlock rules rules, which keeps their order.
// A rule that grants write lands in Write, else one that grants execute in Execute, else one that grants read in Read.
// A rule that grants only making sockets lands in Sockets, and one that grants connecting lands in Connect as well.
// The network and the signals are the same for every ruleset the restriction applies.
func ContractOf(rules []Rule) Contract {
	return contract.ContractOf(rules)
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

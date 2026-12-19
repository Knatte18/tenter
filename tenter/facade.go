// facade.go names the implementation's types and functions for importers outside the module:
// each type is an alias for an internal type.
// Each function but Restrict and CheckApproval delegates to an internal one unchanged.
// Restrict passes no TCP layer, and CheckApproval composes the internal calls of a start's approval check.

package tenter

import (
	"io"
	"net"
	"os"
	"time"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/beneath"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/internal/contract"
	"github.com/Knatte18/tenter/internal/gitcheck"
	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/internal/proxy"
)

// Rule is one Landlock path rule of a ruleset: a path, the rights granted on it and a label naming its source.
type Rule = landlock.Rule

// FileIdentity names a file by its device and inode, which a rule may hold to grant that file alone.
type FileIdentity = landlock.FileIdentity

// TCPFence is the Landlock TCP layer of a restriction:
// unfenced, or fenced against every TCP bind and every connect but those a port rule allows.
type TCPFence = landlock.TCPFence

// Grant is one entry of a grants file: a kind, a path, the access names granted on it,
// and the names of a directory's children it leaves out.
type Grant = grants.Grant

// GrantPlaces carries the directories the placeholders of a grant's path stand for:
// the home directory, and the value each declared placeholder takes in a start.
type GrantPlaces = grants.GrantPlaces

// Placeholder is a grants file's declaration of a placeholder: its kind, and whether the start root fills it by default.
// The path of a grant, a read-only path or a git_check entry, or a trusted route's token file, may open with it.
type Placeholder = grants.Placeholder

// PathGrant is a path grant resolved on the machine: one existing path and the Landlock rights it takes.
type PathGrant = grants.PathGrant

// Policy is a checked grants file: its grants, read-only paths, git_check entries and placeholders by name.
// It also holds its required key.
// It also holds the environment and network its program gets.
type Policy = grants.Policy

// PrivatePolicy is a grants file's private section: the private /tmp and private home a start mounts, each optional.
type PrivatePolicy = grants.PrivatePolicy

// PrivatePlacePolicy is one place of a private section: the access its Landlock rule grants on its tmpfs.
type PrivatePlacePolicy = grants.PrivatePlacePolicy

// ReadOnlyPath is an entry of a grants file's read_only section: a path that stays read-only inside a start.
// It stays read-only even where a write grant covers it, and its missing value says what a path matching nothing does.
// Its type, when set to file, limits it to a path that is a regular file.
// A read-only path holds only for a start through `tenter run`, which mounts it read-only.
type ReadOnlyPath = grants.ReadOnlyPath

// ReadOnlyMount is a read-only path resolved on the machine.
// It holds the entry's name and the resolved path a start mounts read-only.
type ReadOnlyMount = grants.ReadOnlyMount

// SkippedReadOnlyPath is a path of a read_only entry that a start mounts nothing on, so nothing keeps it read-only.
type SkippedReadOnlyPath = grants.SkippedReadOnlyPath

// ForbiddenPath is the element a start keeps from appearing for the read-only paths under MissingForbid that share it:
// the first name on the way to their path that does not exist at the start.
// It names those entries, and whether the start watches the element's directory.
type ForbiddenPath = grants.ForbiddenPath

// ReadOnlyPlan is what a start mounts and watches to keep its read-only paths in place.
// It holds the read-only mounts and the pins on the directories above them that a write grant could let the program move.
// It also holds the skipped entries, and the forbidden elements with their nearest existing ancestors among the pins.
type ReadOnlyPlan = grants.ReadOnlyPlan

// GitCheckEntry is an entry of a grants file's git_check section: a tree whose git places `tenter run` checks.
type GitCheckEntry = grants.GitCheckEntry

// GitCheckTree is a git_check entry resolved on the machine: the entry's name and its directory, every link resolved.
type GitCheckTree = grants.GitCheckTree

// GitRecord is what SnapshotGitPlaces recorded of a start's git_check trees, for CheckGitPlaces to compare with.
type GitRecord = gitcheck.Record

// GitWatchKind is what a watch SnapshotGitPlaces arms asks to be told of.
type GitWatchKind = gitcheck.WatchKind

// GitWatchNames asks for a directory's name events: names created, moved in, moved out or removed.
const GitWatchNames = gitcheck.WatchNames

// GitWatchWrites asks for a file's writes and attribute changes.
const GitWatchWrites = gitcheck.WatchWrites

// GitAddWatch adds one watch on a path for a kind and answers its descriptor.
// It fails with the kernel's error.
// That is ENOENT or ENOTDIR for a path gone or no longer a directory.
// It is EACCES for a directory it cannot read, and ENOSPC for a limit reached.
type GitAddWatch = gitcheck.AddWatch

// GitFinding is a path CheckGitPlaces renamed aside or could not settle.
// It names the entry, the path, and the path's new name or the failure.
// An index renamed for a gitlink entry it gained also names the entry's path and the git place it leads to.
// An index renamed because it cannot be read also names why.
type GitFinding = gitcheck.Finding

// GitRename renames a path aside in its directory and answers the new path.
// root is the path of the git_check entry's tree the path belongs to.
type GitRename = gitcheck.Rename

// GitChange is one inotify event on a watch SnapshotGitPlaces armed.
type GitChange = gitcheck.Change

// GitJudgment is what JudgeGitChange or WalkWatchedGitDirectory found, before anything is renamed.
// Its Found method reports whether its Rename method would answer a finding.
// Rename renames what it found as CheckGitPlaces renames, and records the new names in the record.
type GitJudgment = gitcheck.Judgment

// EnvPolicy is a grants file's env section: the names of the environment variables the program keeps from its caller,
// and the variables it is given with their values.
type EnvPolicy = grants.EnvPolicy

// NetworkPolicy is a grants file's network section: what the program reaches over the network.
// Its TCPFence method answers the Landlock TCP layer the section asks for,
// and its TCPConnectPorts method the ports that layer still lets the program connect to.
type NetworkPolicy = grants.NetworkPolicy

// ProxyPolicy is a network section's proxy: its loopback port, its events file and its optional unix listener.
// It also holds what the proxy lets the program reach through CONNECT tunnels and trusted routes.
type ProxyPolicy = grants.ProxyPolicy

// TrustedRoute is a proxy section's trusted route: an upstream host the proxy forwards plain HTTP to over TLS.
// It holds the route's credential, the headers it forwards, its allow patterns and its body selectors,
// and the files of the tokens the program's own Authorization may carry.
// A route with such token files may hold no credential, and then adds no header.
type TrustedRoute = grants.TrustedRoute

// TokenFile is a file holding a token the program's own Authorization header may carry on a trusted route.
// It names the JSON field path of the token in the file, or none for the whole file.
type TokenFile = grants.TokenFile

// CredentialPolicy is a trusted route's credential: the header the route sets and the file holding its value.
type CredentialPolicy = grants.CredentialPolicy

// UntrustedPolicy is what a proxy lets a program reach through CONNECT tunnels:
// the ports a CONNECT may name, and the optional list of hosts it may name.
// It also holds the budget mode, the upload budgets and the daily section the daily_bytes budget is shared through.
type UntrustedPolicy = grants.UntrustedPolicy

// BudgetPolicy is an untrusted section's upload budgets: host_bytes, session_bytes, new_hosts and daily_bytes.
// A budget the section does not set is nil and bounds nothing, under enforce too; a budget of 0 allows nothing.
type BudgetPolicy = grants.BudgetPolicy

// DailyPolicy is where an untrusted section's daily_bytes budget is counted across starts: its key and state file.
type DailyPolicy = grants.DailyPolicy

// ProtectedFile is a file tenter trusts and the program must not write or remove, such as the events file.
// One whose AnyAccess is set, such as a lock file, the program must not open at all.
type ProtectedFile = grants.ProtectedFile

// ProxyServer serves the proxy: CONNECT tunnels to vetted addresses and the trusted routes' requests over TLS.
// It answers 403 to every other request.
// Its Serve method serves the TCP listener, where a request reaches a route by its path's first segment.
// Its ServeByHost method serves a second listener, such as the unix listener, where a request reaches one by its Host.
type ProxyServer = proxy.Server

// ProxyConfig is what a proxy serves by: its ports, trusted routes, network, event writer, budget counter and clock.
// A nil budget counter counts against no budget.
type ProxyConfig = proxy.Config

// ProxyRoute is a trusted route as a proxy serves it: its name, its upstream and its credential header and value.
// It also holds the headers it forwards, its allow patterns, its body selectors,
// and the sources of the tokens the program's own Authorization may carry.
type ProxyRoute = proxy.Route

// ProxyCredentialSource is a JSON file a proxy reads a trusted route's credential from at each request.
// It names the field path of the credential in the file and the scheme that opens the header's value.
type ProxyCredentialSource = proxy.CredentialSource

// ProxyTokenSource is a file a proxy reads at each request for a token the program's own Authorization may carry.
// It names the JSON field path of the token in the file, or none for the whole file.
type ProxyTokenSource = proxy.TokenSource

// ProxyHostList is the hosts an untrusted tunnel may name: exact names, the names below a suffix, and IP addresses.
// Under enforce the proxy refuses a CONNECT to a host the list does not match, and under log marks its connect event.
type ProxyHostList = proxy.HostList

// ProxyBudgets are the upload budgets a proxy counts per start, and whether it enforces them.
// A nil budget is unlimited, so it bounds nothing even under enforce.
type ProxyBudgets = proxy.Budgets

// BudgetCounter counts one start's bytes to untrusted hosts against its budgets and its daily budget.
// It writes a budget event for each budget passed, and the proxy refuses what would pass one under enforce.
// Its ReturnLease method gives the daily lease's unspent rest back once the proxy has stopped.
type BudgetCounter = proxy.BudgetCounter

// DailyBudget is a daily_bytes budget: the state file it is counted in, its key, its limit and whether it is enforced.
type DailyBudget = proxy.DailyBudget

// DailyCounter spends one start's bytes from a daily_bytes budget shared through a locked state file, in leases.
// Its Spend method spends from its lease, its Return method gives the lease's rest back,
// and its Day method answers the UTC day of its last spend.
type DailyCounter = proxy.DailyCounter

// ProxyNetwork is how a proxy reaches the machine's network: its resolver, dialer, interface list and TLS roots.
// A test replaces each.
type ProxyNetwork = proxy.Network

// EventWriter writes one start's proxy events, each a JSON object on one line, written in one write.
type EventWriter = proxy.EventWriter

// Contract is a ruleset stated as what a process restricted by it may do, for a reader who knows no Landlock.
type Contract = contract.Contract

// InsideContract lists each path a ruleset grants once among Read, Execute and Write, under the widest it allows.
// A path the process may make sockets in without write lands in Sockets as well, or alone when it allows none of those.
// A directory the process may list and nothing more lands in List.
// The right to list it reaches every directory beneath it too.
// Each path granted below such a directory lands by its own access.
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
	// TCPFenced handles binding and connecting TCP sockets and grants neither but the connects a port rule allows,
	// so a restricted process binds no TCP port and connects to none but those, on loopback included.
	TCPFenced = landlock.TCPFenced
	// NetworkAccessNone is the network.access that gives the program no network but loopback.
	// The loopback is the program's own while the machine enforces the namespaces layer.
	NetworkAccessNone = grants.NetworkAccessNone
	// NetworkAccessProxy is the network.access that adds, to loopback, the proxy network.proxy sets up.
	NetworkAccessProxy = grants.NetworkAccessProxy
	// LocalTCPDeny is the network.local_tcp that lets the program bind no TCP port and connect to none but the proxy's.
	LocalTCPDeny = grants.LocalTCPDeny
	// LocalTCPAllow is the network.local_tcp that lets the program bind and connect TCP ports on its own loopback.
	LocalTCPAllow = grants.LocalTCPAllow
	// UntrustedModeLog is the untrusted mode that counts, logs each budget passed and forwards.
	UntrustedModeLog = grants.UntrustedModeLog
	// UntrustedModeEnforce is the untrusted mode that refuses the bytes, tunnels and host names that would pass a budget.
	UntrustedModeEnforce = grants.UntrustedModeEnforce
	// MissingRefuse is the read-only path's missing that refuses a start whose path matches no existing path.
	MissingRefuse = grants.MissingRefuse
	// MissingSkip is the read-only path's missing that starts without a path that matches no existing path.
	MissingSkip = grants.MissingSkip
	// MissingForbid is the read-only path's missing that keeps a path that does not exist at the start from appearing:
	// `tenter run` ends a start where it appears and renames it aside.
	MissingForbid = grants.MissingForbid
	// ReadOnlyTypeFile is the read-only path's type that limits the entry to a path that is a regular file.
	ReadOnlyTypeFile = grants.ReadOnlyTypeFile
	// PlaceholderKindDir is the kind of a placeholder whose value is a directory.
	PlaceholderKindDir = grants.PlaceholderKindDir
	// PlaceholderKindFile is the kind of a placeholder whose value is a regular file.
	PlaceholderKindFile = grants.PlaceholderKindFile
	// PlaceholderDefaultStartRoot is the default that fills a placeholder given no value with the start root.
	PlaceholderDefaultStartRoot = grants.PlaceholderDefaultStartRoot
	// DailyLeaseBytes is the size of the lease a start reserves from the day's daily_bytes budget at a time.
	// Under enforce a lease is never more than the day's remainder.
	DailyLeaseBytes = proxy.DailyLeaseBytes
	// MaxGuardedBodyBytes bounds the body of a request on a trusted route with body selectors, which the proxy reads whole.
	MaxGuardedBodyBytes = proxy.MaxGuardedBodyBytes
)

// ErrDailyBudgetSpent is the failure of a daily spend under enforce that the day's daily_bytes budget cannot cover.
var ErrDailyBudgetSpent = proxy.ErrDailyBudgetSpent

// ErrUndeclaredPlaceholder is the failure of FillPlaceholders for a value given to a placeholder no declaration names.
var ErrUndeclaredPlaceholder = grants.ErrUndeclaredPlaceholder

// ErrNotApproved matches the refusal of a config directory that has no approval, or whose files differ from it.
var ErrNotApproved = approval.ErrNotApproved

// ErrLayerDropped matches the refusal of a start that lacks a layer its approval had.
var ErrLayerDropped = approval.ErrLayerDropped

// legacyTIOCSTIPath is the file holding the kernel's `dev.tty.legacy_tiocsti` setting.
const legacyTIOCSTIPath = "/proc/sys/dev/tty/legacy_tiocsti"

// Confined reports whether the calling process runs under a tenter restriction, one Restrict applied included.
// It learns this from a probe child: the caller's own binary, run again through commandPath.
// commandPath names the commands from the host root's child down to the `tenter` command.
// It is empty for a binary whose root is that command.
// An error means the probe told neither, and is never to be read as unconfined.
// A restriction that does not let the caller execute its own binary yields an error, not true.
func Confined(commandPath []string) (bool, error) {
	return approval.Confined(commandPath)
}

// CheckApproval answers the approval check a `tenter run` from workDir, an absolute path, makes before it starts.
// It reads the config directory TENTER_CONFIG_DIR or the start root of workDir names, and writes nothing.
// commandPath names the commands from the host root's child down to the `tenter` command.
// It is empty for a binary whose root is that command.
// The check runs the caller's own binary again through it;
// a path reaching no probe counts `namespaces` and `proc` as missing.
// Nested in another tenter start, it counts `namespaces` and `proc` as provided by the outer start, as `tenter run` does.
// A standing approval passes changed files, and this check neither logs the change nor moves the approval.
// A refusal of the check matches ErrNotApproved or ErrLayerDropped, and its text is the line a start prints.
// An approval the caller may not open counts as none.
// A config directory or any other approval that cannot be read fails with an error matching neither.
func CheckApproval(commandPath []string, workDir string) error {
	directory, err := configdir.Find(workDir, os.Getenv(configdir.Variable))
	if err != nil {
		return err
	}
	store, err := approval.StorePath()
	if err != nil {
		return err
	}
	report := approval.CurrentReport(commandPath, legacyTIOCSTIPath)
	if approval.Nested(commandPath) {
		report = report.WithOuterStartLayers()
	}
	_, err = approval.Check(store, directory.Path, directory.Files, report)
	return err
}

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
// The filter kills a process that makes the confinement probe's prctl call.
// It confines no network: the ruleset handles no network right, for a caller that confines the network itself.
// It fails naming the path of a rule whose path cannot be opened.
// It fails the same way for a NoLinks rule whose path has since come to name another entry.
// A Listed rule whose path is gone or names another entry adds nothing instead.
// It refuses with errors.ErrUnsupported everywhere but Linux amd64 and arm64.
func Restrict(rules []Rule) error {
	return landlock.Restrict(rules, landlock.TCPUnfenced, landlock.Filter{})
}

// RestrictWithTCPFence restricts the calling process and all its threads as Restrict does, with the TCP layer tcp.
// Under TCPFenced the process and every process it starts bind no TCP port and connect to none but connectPorts;
// under TCPUnfenced connectPorts change nothing.
// The layer confines TCP alone.
// The network namespace that keeps the program off the machine's network is the caller's to set up.
// It refuses with errors.ErrUnsupported everywhere but Linux amd64 and arm64.
func RestrictWithTCPFence(rules []Rule, tcp TCPFence, connectPorts ...uint16) error {
	return landlock.Restrict(rules, tcp, landlock.Filter{}, connectPorts...)
}

// LoadPolicy answers the checked policy of the grants file at path, which is all a start built from it allows.
// It refuses an empty path and a file it cannot read, and every file ParsePolicy refuses.
func LoadPolicy(path string) (Policy, error) {
	return grants.LoadPolicy(path)
}

// ParsePolicy answers the checked policy of data, the content of the grants file at path, which names it in a refusal.
// It refuses data that is not valid YAML, and data holding more than one YAML document.
// It refuses an unknown key at any level, a key of a network section this tenter does not serve included.
// It refuses a `${` anywhere but at the opening of a path of a grant, read-only path, git_check entry or token file.
// It refuses one in a key too, and a placeholder declaration that is not valid.
// It refuses a file that holds no grant, and a grant that is not valid, naming the grant.
// It refuses a read-only path or a git_check entry that is not valid, naming the entry.
// It refuses a file without an env or a network section, and a section CheckEnv or CheckNetwork refuses.
// It refuses a network.proxy.untrusted.hosts key with no value.
func ParsePolicy(path string, data []byte) (Policy, error) {
	return grants.ParsePolicy(path, data)
}

// FillPlaceholders answers the value of each placeholder declared declares for one start, by name.
// A placeholder takes its value from set, else startRoot under the default start-root;
// otherwise the start is refused naming the placeholder.
// It refuses a name set gives that declared does not declare, with an error matching ErrUndeclaredPlaceholder.
// A value is checked and answered cleaned, its links unresolved.
// It refuses a value that is not absolute, holds `${` or a line break, or is `/` or resolves to it.
// It refuses one holding `*`, `?`, `[` or `\`, which a path pattern reads.
// It refuses one that does not resolve through every link to an existing entry of the placeholder's kind.
func FillPlaceholders(declared map[string]Placeholder, set map[string]string, startRoot string) (map[string]string, error) {
	return grants.FillPlaceholders(declared, set, startRoot)
}

// ExpandEnvSet answers env with the `~` of some values of its set expanded to the home directory places names.
// It expands a value opening with `~/`, and one opening with `file://~/`.
// In a `file://~/` value it writes the home directory escaped as a URL path, `,` and `|` included.
// The rest of a `file://~/` value is kept as written, since it may run on past the path, as a GOPROXY list does.
// Any other value is kept as it is.
func ExpandEnvSet(env EnvPolicy, places GrantPlaces) EnvPolicy {
	return grants.ExpandEnvSet(env, places)
}

// ApprovalStorePath answers the directory of the approval store: .local/state/tenter/approved under the user's home.
// The home directory is the one the password database gives the user, read with no environment variable.
func ApprovalStorePath() (string, error) {
	return grants.ApprovalStorePath()
}

// CheckApprovalStore refuses a resolved grant that reaches the approval record of store, the approval store's directory.
// A grant with write or socket must not cover the store or the change log beside it.
// Nor may it lie inside the store or a directory beside it that a writer builds an entry in.
// No grant may cover the writers' lock file beside the store, though listing its directory alone does not count.
// No link on the path of the store or the change log may lie in a directory a write or socket grant covers.
// None of these need exist: their links are resolved as far as their paths exist.
func CheckApprovalStore(resolved []PathGrant, store string) error {
	return grants.CheckApprovalStore(resolved, store)
}

// CheckDevptsWithoutNamespaces refuses a resolved grant that reaches /dev/pts, for a process without namespaces.
// A grant reaches it when its path lies at, beneath or above /dev/pts with read-file, write-file or device ioctl rights.
// /dev/pts is compared with its own links resolved.
// A grant on /dev/pts/ptmx does not reach it.
// Without a mount namespace no private devpts instance can be shown,
// and a rule on /dev/pts or above it covers every pseudo-terminal of the user.
func CheckDevptsWithoutNamespaces(resolved []PathGrant) error {
	return grants.CheckDevptsWithoutNamespaces(resolved)
}

// LoadGrants answers the grant list of the grants file at path by name, which is all a restriction built from it allows.
// It refuses every file LoadPolicy refuses.
func LoadGrants(path string) (map[string]Grant, error) {
	return grants.LoadGrants(path)
}

// CheckEnv refuses an env section that keeps or sets a name which is empty or holds `=`, since neither names a variable.
// A kept name may end in `*`, and is then checked without it.
// It refuses a kept name holding `*` anywhere else, and a bare `*`, which keeps no prefix.
// It refuses a name the section both keeps and sets; a set name a kept prefix matches is no such name.
// The refusal reads as a predicate on the section's file, such as `lists "A=B" under env.keep, ...`.
func CheckEnv(env EnvPolicy) error {
	return grants.CheckEnv(env)
}

// CheckNetwork refuses a network section whose access is neither none nor proxy.
// It refuses one whose local_tcp is neither deny nor allow.
// It refuses a proxy section under access none, and access proxy without one.
// It refuses a proxy section without a port or an events path, and a port outside 1 to 65535.
// It refuses an events path that is neither absolute nor opens with `~`.
// It refuses an untrusted section whose mode is neither log nor enforce, and a negative budget.
// It refuses daily_bytes without a daily section, a daily section without daily_bytes,
// and a daily section without a key or a state path that is absolute or opens with `~`.
// It refuses a unix_socket path that is neither absolute nor opens with `~`.
// It refuses a trusted route whose name is not letters, digits, `.`, `_` and `-`.
// It refuses a route without an upstream host name or an allow pattern.
// It refuses one without a credential header and file, unless it sets authorization_tokens and no credential at all.
// It refuses a route holding a header name that is no HTTP token, or a malformed allow pattern or body selector.
// It refuses authorization_tokens on a route that does not forward the program's own Authorization,
// and a token entry with a malformed field path.
// It refuses one without a file that is absolute or opens with `~` or a placeholder declared declares.
// It refuses two trusted routes naming one upstream in a proxy section that sets unix_socket.
// An empty value counts as a key the section does not set.
// The refusal reads as a predicate on the section's file, such as `sets no network.access; must be one of [none proxy]`.
func CheckNetwork(network NetworkPolicy, declared map[string]Placeholder) error {
	return grants.CheckNetwork(network, declared)
}

// ReadCredential answers the credential the file at path holds: the file's content, trimmed of its final newline.
// It fails for a file it cannot read, a file holding no credential, and a credential holding a line break.
// No failure shows the credential.
func ReadCredential(path string) (string, error) {
	return grants.ReadCredential(path)
}

// KeptEnvironment answers the NAME=value entries of environ, a process's environment, whose names keep lists.
// A name keep lists ending in `*` stands for every name environ sets with the prefix before the `*`, in name order.
// The entries follow keep's order, and a name keep lists twice, or matches twice, is kept once.
// A name environ does not set is skipped, and one environ sets twice keeps its first value, as getenv answers it.
func KeptEnvironment(environ, keep []string) []string {
	return grants.KeptEnvironment(environ, keep)
}

// ProgramEnvironment answers the NAME=value entries of a program's environment under env and network.
// It builds them from environ, the caller's environment, and holds the entries KeptEnvironment keeps under env.
// The variables env sets follow them in the order of their names, their values taken as they are;
// each replaces a value a kept prefix keeps under its name.
// Under NetworkAccessProxy it sets HTTP_PROXY, HTTPS_PROXY, http_proxy and https_proxy to the proxy's URL on 127.0.0.1.
// There it also sets NO_PROXY and no_proxy to the loopback names;
// each of the six replaces a value kept or set under its name.
func ProgramEnvironment(environ []string, env EnvPolicy, network NetworkPolicy) []string {
	return grants.ProgramEnvironment(environ, env, network)
}

// ProtectedFiles answers the files of policy that a grant must not reach, none without a proxy.
// The `~` of a path stands for the home directory places names.
// The program must not write or remove the events file or the daily state file.
// It must not write or remove a file holding a token a trusted route accepts either.
// It must not open the daily lock file, the unix socket's lock file or a trusted route's credential file at all.
// A route without a credential has no credential file.
// The grants file is not among them: `tenter run` keeps the config directory read-only by a mount and an approval.
func ProtectedFiles(policy Policy, places GrantPlaces) ([]ProtectedFile, error) {
	return grants.ProtectedFiles(policy, places)
}

// CheckProtectedFiles refuses a resolved grant that covers one of files with write.
// It refuses a directory's grant that covers one with the right to remove files, as socket does.
// A removed events or state file loses what it recorded.
// It refuses a grant that covers a file whose AnyAccess is set with any access.
// A grant of listing a directory alone does not count for a file beneath it, since listing opens no file.
// A grant covers a file when the file, with every link of its path resolved, lies at or beneath the grant's path.
// A file the grant reaches through a hard link or a bind mount under another path is not seen.
// It fails for a file whose path does not resolve.
// It takes no read-only path, so a read-only path over a file lifts none of its refusals;
// a process that Restrict restricts gets no read-only mount.
func CheckProtectedFiles(resolved []PathGrant, files []ProtectedFile) error {
	return grants.CheckProtectedFiles(resolved, files)
}

// CheckProtectedFilesUnderReadOnlyPaths refuses what CheckProtectedFiles refuses, for a start that mounts mounts.
// It lifts the write and removal refusal for a file that lies at or beneath a mount once its links are resolved.
// The refusal stays when a link on the file's path lies in a directory a write or socket grant covers.
// The refusal stays for a file whose AnyAccess or RenamedByTenter is set, such as a lock file or the daily state file.
// It holds only for a start that mounts mounts before the program starts, as `tenter run` does.
func CheckProtectedFilesUnderReadOnlyPaths(resolved []PathGrant, files []ProtectedFile, mounts []ReadOnlyMount) error {
	return grants.CheckProtectedFilesUnderReadOnlyPaths(resolved, files, mounts)
}

// ResolveReadOnlyPaths resolves a policy's read-only paths on this machine against resolved, its resolved grants.
// It takes the entries in the order of their names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches; a name created later is not covered.
// A path that matches no existing path refuses under MissingRefuse, and is skipped under MissingSkip.
// Under MissingForbid it yields its element, which entries sharing it share, and the element's nearest ancestor is a pin.
// An entry of ReadOnlyTypeFile whose existing path is no regular file yields nothing.
// The mount sits on the path with every symbolic link resolved.
// It refuses a path that passes through a link lying in a directory a write or socket grant covers.
// A directory above a mount or above a forbidden element's ancestor is a pin where a write grant covers its parent.
func ResolveReadOnlyPaths(readOnly map[string]ReadOnlyPath, places GrantPlaces, resolved []PathGrant) (ReadOnlyPlan, error) {
	return grants.ResolveReadOnlyPaths(readOnly, places, resolved, nil, nil)
}

// ResolveGitCheckTrees resolves a policy's git_check entries on this machine against resolved, its resolved grants.
// It answers one tree per entry in the order of their names, with places for the `~` of a path.
// It refuses a path that does not exist, and one that is no directory.
// It refuses one that passes through a link lying in a directory a write grant covers.
// Each refusal names the entry.
func ResolveGitCheckTrees(entries map[string]GitCheckEntry, places GrantPlaces, resolved []PathGrant) ([]GitCheckTree, error) {
	return grants.ResolveGitCheckTrees(entries, places, resolved)
}

// SnapshotGitPlaces walks trees before a start's program starts and records their git places.
// It records each .git entry and bare layout, the git directories they name and each one's redirect paths.
// resolved and mounts are the start's resolved grants and read-only mounts.
// It records a path only where the start can write it.
// It fails at a tree's root it cannot read, a path it cannot read and a config file it cannot parse.
// It also fails at a config file larger than 16 MiB and a `~<user>/` path naming an unknown user.
// So does an include chain that loops or is more than 10 includes deep.
// So do one git directory's includes that name more than 10000 files or hold more than 64 MiB.
// Each failure names the entry.
// A directory below a tree's root that it cannot read is not walked.
// It refuses one where the start can write it or a write grant lies at or below it, since the watch cannot see below it.
// It refuses a link whose target the start can write outside every tree.
// So does it refuse one whose writable target lies under a .git or inside a directory renamed aside.
// Each such refusal is a line of its own.
// It records the gitlink entries of the index of each git directory that is a place's own.
// It refuses an index holding the split-index or sparse-index extension, and one of a version other than 2, 3 or 4.
// It refuses one larger than 256 MiB and one it cannot parse too, in a line naming the file and the way forward.
// A non-nil addWatch arms a watch on each path the watch judges, each before it lists or reads what the watch covers.
// A failure of addWatch stops the snapshot and is answered as addWatch gave it.
// A path gone or no longer a directory, or a directory it cannot read below a tree, is no such failure.
// The record encodes to bytes with its MarshalBinary and UnmarshalBinary methods.
func SnapshotGitPlaces(
	trees []GitCheckTree, resolved []PathGrant, mounts []ReadOnlyMount, addWatch GitAddWatch,
) (*GitRecord, error) {
	return gitcheck.Snapshot(trees, resolved, mounts, addWatch)
}

// CheckGitPlaces walks record's trees again once the start has ended and compares them with record.
// It then renames aside, through rename, each place and redirect path the start can write that is new or changed.
// It passes rename the path of the entry's tree beside each path it renames.
// handed holds the new names of paths renamed during the start; the check passes over a path at or below one.
// A directory below a tree's root that it cannot read is renamed where the start can write it.
// So is a link the start can write that leads where the snapshot refuses one.
// An index it cannot read is renamed, and so is a git place a gitlink entry the index gained leads to.
// Where that place cannot be renamed, the index is renamed in its place.
// A hook directory it cannot list is renamed where the start can write it.
// Includes past the snapshot's bounds on their number and size are a finding that renames nothing.
// It answers a finding for each path renamed, and for each it could not read or rename.
func CheckGitPlaces(record *GitRecord, handed []string, rename GitRename) []GitFinding {
	return gitcheck.Check(record, handed, rename)
}

// JudgeGitChange judges change against record as CheckGitPlaces judges the trees, and renames nothing.
// It answers the judgment, and the directories the caller is to walk with WalkWatchedGitDirectory.
// A name an earlier rename of a judgment made is not judged again; record holds those names.
// It exists for a watcher that judges each change as it happens and ends the start before it renames.
func JudgeGitChange(record *GitRecord, change GitChange, addWatch GitAddWatch) (GitJudgment, []string) {
	return gitcheck.JudgeChange(record, change, addWatch)
}

// JudgeGitPlaces judges record's trees as CheckGitPlaces judges them, and renames nothing.
// It answers the judgment, whose Rename renames what it found and records the new names in the record.
// It exists for a watcher that freezes a start and checks it before a caller's command runs.
func JudgeGitPlaces(record *GitRecord) GitJudgment {
	return gitcheck.Judge(record)
}

// GitRepository is the repository a directory lies in: its work tree, git directory and common directory.
type GitRepository = gitcheck.Repository

// LocateGitRepository finds the repository dir lies in without running git.
// It answers the zero GitRepository where none does.
// It exists for a verb that matches starts against the repository a command runs in.
func LocateGitRepository(dir string) (GitRepository, error) {
	return gitcheck.Locate(dir)
}

// ReadGitIndexGitlinks answers the paths of the gitlink entries of the index at path, and none for a missing index.
// It fails at an index the git check refuses.
// It exists for a verb that matches starts against the nested repositories an index names.
func ReadGitIndexGitlinks(path string) ([]string, error) {
	return gitcheck.ReadIndexGitlinks(path)
}

// WalkWatchedGitDirectory walks dir as the snapshot walks, arming each directory through addWatch before it lists it.
// It judges each place and recorded git directory it finds as JudgeGitChange does, and renames nothing.
// It answers the judgment so far with any failure of addWatch other than a path gone or no longer a directory.
// It exists for a watcher that judges each change as it happens and ends the start before it renames.
func WalkWatchedGitDirectory(record *GitRecord, dir string, addWatch GitAddWatch) (GitJudgment, error) {
	return gitcheck.WalkWatched(record, dir, addWatch)
}

// NewProxyServer answers a proxy that serves listener by config once its Serve method is called.
// The proxy tunnels a CONNECT to a port among config's ports, dialling one resolved address it has vetted:
// global unicast, not the machine's own, and inside none of its interfaces' on-link prefixes.
// It forwards an origin-form request on a trusted route to the route's upstream over TLS, with the route's credential.
// The request must first match an allow pattern by its method and path, and its JSON body pass the route's selectors.
// On a route with token sources its Authorization must carry a token one of them holds, read at each request.
// The proxy streams the upstream's answer back.
// It refuses every other request with 403, and records each tunnel, request and refusal through config's event writer.
// Once session_bytes is spent under enforce, it refuses every request without an event of its own.
// A trusted route still forwards the requests it allows and records each with its bytes, and records its 502.
// Once an event cannot be written, it closes every connection it holds, open tunnels included.
// It cancels the lookups, tunnel dials and forwarded requests in flight, and refuses every later connection.
// It counts every byte the program sends to untrusted hosts through config's budget counter, refused heads included.
// Its Shutdown method closes the listeners and every connection, and returns once each has written its last event.
// It panics on a route holding a malformed allow pattern or body selector.
func NewProxyServer(listener net.Listener, config ProxyConfig) *ProxyServer {
	return proxy.NewServer(listener, config)
}

// ListenProxyUnix listens on a pathname unix socket at path whose file has mode 0700, for the caller's uid alone.
// From its probe of path to its listen it holds an exclusive flock on the lock file beside path.
// It creates the lock file with mode 0600.
// It removes a socket file at path whose connect is refused, as one a killed start left.
// It refuses a socket at path that accepts a connect, and a file at path that is no socket.
// Closing the listener removes the socket file.
// It refuses with errors.ErrUnsupported everywhere but Linux.
func ListenProxyUnix(path string) (net.Listener, error) {
	return proxy.ListenUnix(path)
}

// ProxyUnixLockPath answers the path of the lock file beside the unix socket at socket.
// The bind of the socket holds an exclusive flock on it, so two starts cannot both remove a stale socket file and bind.
func ProxyUnixLockPath(socket string) string {
	return proxy.UnixLockPath(socket)
}

// SystemProxyNetwork answers the machine's own network for a proxy:
// the system resolver, a TCP dialer and the addresses of the machine's interfaces.
func SystemProxyNetwork() ProxyNetwork {
	return proxy.SystemNetwork()
}

// NewEventWriter answers a writer of a start's proxy events to out, stamped with clock's time and a new random start id.
// Each event carries label as its `label`, and an empty label leaves the field out.
// Once a write fails, every later write fails without writing.
func NewEventWriter(out io.Writer, clock func() time.Time, label string) *EventWriter {
	return proxy.NewEventWriter(out, clock, label)
}

// NewProxyHostList answers the host list entries write, refused under enforce and marked under log.
// An entry is a host name, `*.` and a host name for the names below it, or an IP address; names match in any case.
// It panics on a malformed entry, which the grants file's load refuses.
func NewProxyHostList(entries []string, enforce bool) *ProxyHostList {
	return proxy.NewHostList(entries, enforce)
}

// NewBudgetCounter answers a counter of budgets, spending from daily when it is not nil, that writes through events.
func NewBudgetCounter(budgets ProxyBudgets, daily *DailyCounter, events *EventWriter) *BudgetCounter {
	return proxy.NewBudgetCounter(budgets, daily, events)
}

// NewDailyCounter answers a counter that spends from budget, on the UTC days clock's time falls on.
func NewDailyCounter(budget DailyBudget, clock func() time.Time) *DailyCounter {
	return proxy.NewDailyCounter(budget, clock)
}

// DailyLockPath answers the path of the lock file beside the state file at state.
// Every update of the state file holds an exclusive flock on it.
func DailyLockPath(state string) string {
	return proxy.DailyLockPath(state)
}

// GrantsOf answers the grants of grantList whose kind is kind, in the order of their names.
func GrantsOf(grantList map[string]Grant, kind string) []Grant {
	return grants.GrantsOf(grantList, kind)
}

// ResolvePathGrants resolves grantList on this machine in the order of its names, with places for the `~` of a path.
// A path whose last element holds a `*` stands for every path it matches, in sorted order.
// A path that does not exist gets no grant, so a grant naming a file this machine lacks grants nothing.
// A grant carries the path with every symbolic link resolved, which is what its rule covers.
// A grant with except on a directory resolves into one grant on each child the directory holds now.
// It leaves out the excepted names, every further name of an excepted file and every link.
// It adds a grant of listing alone on the directory.
// It refuses a grant with except on an existing path that is no directory, and on a directory it cannot list.
// It refuses a grant whose path passes through a link lying in a directory a write or socket grant covers.
func ResolvePathGrants(grantList map[string]Grant, places GrantPlaces) ([]PathGrant, error) {
	return grants.ResolvePathGrants(grantList, places)
}

// RulesFromPathGrants answers one Landlock rule per resolved path grant, in their order, labelled with the grant's name.
// A rule on a single file drops the rights Landlock refuses on a path that is not a directory.
// A single file left with no right, such as one granted socket alone, gets no rule.
func RulesFromPathGrants(resolved []PathGrant) []Rule {
	return grants.RulesFromPathGrants(resolved)
}

// ExpandGrantPath answers path with its opening `~` replaced by the home directory places names.
// An opening placeholder `${<name>}`, alone or followed by `/` and more path, is replaced by the value places gives it.
// It fails for an empty path, and for one that is not absolute and opens with neither a placeholder nor a whole `~`.
// It fails for a `${` anywhere but at the path's opening, and for a placeholder places gives no value.
// It fails for a `.` or `..` element after a placeholder.
func ExpandGrantPath(path string, places GrantPlaces) (string, error) {
	return grants.ExpandGrantPath(path, places)
}

// GrantAccess answers the Landlock rights the access names grant together.
func GrantAccess(names []string) uint64 {
	return grants.GrantAccess(names)
}

// ContractOf answers the contract of the Landlock rules rules, which keeps their order, under the network policy network.
// placeholders are the grants file's declared placeholders, which a token file's path may open with.
// A rule that grants write lands in Write and one that grants execute in Execute, a rule that grants both in each.
// A rule that grants neither and reads a file lands in Read.
// A directory rule that grants listing and none of those lands in List.
// A rule that grants making sockets without write lands in Sockets as well.
// A rule that grants device ioctl lands in Ioctl, and one that grants connecting in Connect.
// The network reach follows network's access and local_tcp;
// under access proxy it names the ports a tunnel may reach and the hosts of the trusted routes.
// It holds only for a program `tenter run` starts with every layer enforced;
// a process that Restrict or RestrictWithTCPFence restricts gets no network namespace of its own.
// Without the namespaces layer the program runs on the host's network, and UDP to the host and the internet is open.
// Under access proxy its TCP connects then reach the proxy's port on any address,
// and a policy with local_tcp allow refuses such a start.
// Inside, Connect, the TCP clauses of Network and Signals hold only while the landlock layer is enforced.
// It reads the rules alone, so a path under a read-only path of a start shows under Write when a rule grants write there.
// The signals are the same for every ruleset the restriction applies.
// It panics on a network policy CheckNetwork refuses.
func ContractOf(rules []Rule, network NetworkPolicy, placeholders map[string]Placeholder) Contract {
	return contract.ContractOf(rules, network, placeholders)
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

// ruleset.go holds the Landlock ABI 9 filesystem rights and the Rule type a restriction is built from.
// It also builds the rules of resolved path grants.

package tenter

// The Landlock ABI 9 filesystem rights, with the kernel header's bit for each.
const (
	accessExecute    uint64 = 1 << 0
	accessWriteFile  uint64 = 1 << 1
	accessReadFile   uint64 = 1 << 2
	accessReadDir    uint64 = 1 << 3
	accessMakeSocket uint64 = 1 << 9
	accessIoctlDev   uint64 = 1 << 15

	// AccessResolveUnix is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, the right to connect to a unix socket file.
	// golang.org/x/sys defines no constant for it, so it carries the kernel header's value.
	AccessResolveUnix uint64 = 1 << 16

	// HandledAccess is every filesystem right Landlock ABI 9 defines, AccessResolveUnix included.
	// The ruleset handles no right of a later ABI, so a restriction behaves the same on every kernel from ABI 9.
	HandledAccess uint64 = 1<<17 - 1

	// accessDirectoryOnly is every right that Landlock refuses on a rule whose path is not a directory.
	accessDirectoryOnly uint64 = (1<<14 - 1) &^ (accessExecute | accessWriteFile | accessReadFile)

	accessRead     = accessReadFile | accessReadDir
	accessReadExec = accessRead | accessExecute
)

// Rule is one Landlock path rule of a ruleset.
type Rule struct {
	// Path is the absolute path the rule covers.
	Path string
	// Access is the mask of Landlock ABI 9 filesystem rights the rule grants.
	Access uint64
	// Source is a free-form label naming where the rule comes from; a rule built from a grant carries the grant's name.
	Source string
	// Dir reports whether Path is a directory, and not a single file.
	Dir bool
}

// RulesFromPathGrants answers one Landlock rule per resolved path grant, in their order, labelled with the grant's name.
// A rule on a single file drops the rights Landlock refuses on a path that is not a directory.
func RulesFromPathGrants(grants []PathGrant) []Rule {
	rules := make([]Rule, 0, len(grants))
	for _, grant := range grants {
		access := grant.Access
		if !grant.Dir {
			access &^= accessDirectoryOnly
		}
		rules = append(rules, Rule{Path: grant.Path, Access: access, Source: grant.Name, Dir: grant.Dir})
	}
	return rules
}

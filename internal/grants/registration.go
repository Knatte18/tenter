// registration.go refuses the grants that would let a git_check start's program reach the freeze registration directory.

package grants

import "fmt"

// CheckRegistrationGrants refuses a resolved grant, with any access, that lies at, above or below dir.
// dir is the directory that holds a git_check start's registration file, lock file and socket.
// A program with such a grant could reach the sockets of every git_check start.
// dir need not exist: its links are resolved as far as its path exists.
func CheckRegistrationGrants(resolved []PathGrant, dir string) error {
	target, err := resolveExistingLinks(dir)
	if err != nil {
		return fmt.Errorf("tenter: resolve the registration directory %s: %w", dir, err)
	}
	for _, grant := range resolved {
		if liesAtOrBeneath(target, grant.Path) || liesAtOrBeneath(grant.Path, target) {
			return fmt.Errorf("tenter: the grant %s lies at, above or below the registration directory %s, "+
				"so the program could reach the freeze sockets of every git_check start; "+
				"way forward: drop or narrow the grant, or drop git_check", grant.Name, dir)
		}
	}
	return nil
}

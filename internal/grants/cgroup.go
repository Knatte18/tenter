// cgroup.go refuses the grants that would let a git_check start's program leave the cgroup its start runs it in.

package grants

import "fmt"

// CheckCgroupGrants refuses a resolved grant through which a program could leave the cgroup a git_check start makes.
// A process leaves a cgroup by writing the cgroup.procs of the cgroup it moves to, an open of that file alone.
// It refuses a grant with any access at or below own, the directory of tenter's own cgroup, the start's cgroup included.
// It refuses a grant with write at, above or below one of mounts, the cgroup v2 mount points.
// A grant without write above a mount point, such as a read grant on `/`, passes.
// own and mounts are compared with their links resolved as far as they exist.
func CheckCgroupGrants(resolved []PathGrant, own string, mounts []string) error {
	ownTarget, err := resolveExistingLinks(own)
	if err != nil {
		return fmt.Errorf("tenter: resolve tenter's own cgroup %s: %w", own, err)
	}
	mountTargets := make([]string, 0, len(mounts))
	for _, mount := range mounts {
		target, err := resolveExistingLinks(mount)
		if err != nil {
			return fmt.Errorf("tenter: resolve the cgroup v2 mount %s: %w", mount, err)
		}
		mountTargets = append(mountTargets, target)
	}
	for _, grant := range resolved {
		if liesAtOrBeneath(grant.Path, ownTarget) {
			return fmt.Errorf("tenter: the grant %s lies at or below tenter's own cgroup %s, which holds the cgroup "+
				"a git_check start runs the program in, so the program could leave that cgroup; "+
				"way forward: drop the grant, or drop git_check", grant.Name, own)
		}
		if !grant.Writes() {
			continue
		}
		for i, target := range mountTargets {
			if liesAtOrBeneath(grant.Path, target) || liesAtOrBeneath(target, grant.Path) {
				return fmt.Errorf("tenter: the grant %s gives write at, above or below the cgroup v2 mount %s, "+
					"so the program of a git_check start could move itself into another cgroup; "+
					"way forward: narrow the grant, or drop git_check", grant.Name, mounts[i])
			}
		}
	}
	return nil
}

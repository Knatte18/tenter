// cgroup_test.go covers how the own cgroup's directory and the cgroup v2 mounts are read from /proc's files.

package cgroup

import (
	"slices"
	"testing"
)

// mountinfoLines is a mountinfo holding a cgroup v1 mount and a cgroup v2 mount of the whole hierarchy.
// It also holds a cgroup v2 mount of a subtree at a point holding a space, and a tmpfs.
const mountinfoLines = "25 30 0:23 / /sys/fs/cgroup/cpu rw,nosuid - cgroup cgroup rw,cpu\n" +
	"38 30 0:32 / /sys/fs/cgroup rw,nosuid,nodev,noexec,relatime shared:8 - cgroup2 cgroup2 rw,nsdelegate\n" +
	"41 30 0:32 /user.slice /mnt/user\\040cgroups rw,relatime - cgroup2 cgroup2 rw\n" +
	"42 30 0:40 / /tmp rw,nosuid,nodev shared:9 - tmpfs tmpfs rw\n"

func TestOwnDirectoryJoinsTheFirstMountShowingTheCgroupWithItsPathBeneathThatMountsRoot(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		membership string
		mountinfo  string
		want       string
		wantErr    string
	}{
		{
			name:       "ACgroupBelowTheHierarchysRootLiesBelowTheWholeHierarchysMount",
			membership: "0::/user.slice/user-1000.slice/app.slice/pane.scope\n",
			mountinfo:  mountinfoLines,
			want:       "/sys/fs/cgroup/user.slice/user-1000.slice/app.slice/pane.scope",
		},
		{
			name:       "TheHierarchysRootIsTheMountPointItself",
			membership: "0::/\n",
			mountinfo:  mountinfoLines,
			want:       "/sys/fs/cgroup",
		},
		{
			name:       "ACgroupOnlyASubtreeMountShowsLiesBelowThatMountWithItsPointDecoded",
			membership: "1:cpu:/\n0::/user.slice/pane.scope\n",
			mountinfo:  "41 30 0:32 /user.slice /mnt/user\\040cgroups rw,relatime - cgroup2 cgroup2 rw\n",
			want:       "/mnt/user cgroups/pane.scope",
		},
		{
			name:       "AProcessInNoCgroupV2Fails",
			membership: "1:cpu:/\n",
			mountinfo:  mountinfoLines,
			wantErr:    "/proc/self/cgroup names no cgroup v2",
		},
		{
			name:       "ACgroupNoCgroupV2MountShowsFails",
			membership: "0::/system.slice\n",
			mountinfo:  "42 30 0:40 / /tmp rw - tmpfs tmpfs rw\n",
			wantErr:    "no cgroup v2 mount in /proc/self/mountinfo shows the cgroup /system.slice",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ownDirectory(tt.membership, tt.mountinfo)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != tt.want || gotErr != tt.wantErr {
				t.Errorf("ownDirectory() = %q, %q; want %q, %q", got, gotErr, tt.want, tt.wantErr)
			}
		})
	}
}

func TestCgroup2MountsAnswersEachCgroupV2MountInOrderAndNoOtherType(t *testing.T) {
	t.Parallel()
	var points []string
	for _, found := range cgroup2Mounts(mountinfoLines) {
		points = append(points, found.point)
	}
	if want := []string{"/sys/fs/cgroup", "/mnt/user cgroups"}; !slices.Equal(points, want) {
		t.Errorf("the cgroup v2 mount points are %q; want %q", points, want)
	}
}

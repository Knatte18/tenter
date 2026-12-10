//go:build linux

// probe_linux_test.go covers the reading of the namespaces probe's end, with no probe child started.

package approval

import (
	"fmt"
	"os"
	"testing"
)

func TestNamespacesProbeEndAnswersEachLayer(t *testing.T) {
	t.Parallel()
	made := NamespacesProbeLine + "\n"
	tests := []struct {
		name           string
		stdout, stderr string
		wantNamespaces string
		wantProc       string
	}{
		{
			name: "BothLinesMakeBothLayers", stdout: made + ProcProbeLine + "\n",
			wantNamespaces: "<nil>", wantProc: "<nil>",
		},
		{
			name: "ARefusedMountLeavesTheNamespaces", stdout: made, stderr: "mount /proc: operation not permitted\n",
			wantNamespaces: "<nil>", wantProc: "mount /proc: operation not permitted",
		},
		{
			name: "ARefusedMountWithNoLineStillHasAReason", stdout: made,
			wantNamespaces: "<nil>", wantProc: "tenter: the namespaces probe mounted no private /proc and wrote no reason",
		},
		{
			name:           "NoLineFailsBothLayers",
			wantNamespaces: "tenter: the namespaces probe failed with exit status 0",
			wantProc:       "tenter: no mount namespace to mount a private /proc in",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The zero state is that of a child that exited 0.
			namespaces, proc := readNamespacesProbe(&os.ProcessState{}, tt.stdout, tt.stderr)

			if got := fmt.Sprint(namespaces); got != tt.wantNamespaces {
				t.Errorf("namespaces error = %q; want %q", got, tt.wantNamespaces)
			}
			if got := fmt.Sprint(proc); got != tt.wantProc {
				t.Errorf("proc error = %q; want %q", got, tt.wantProc)
			}
		})
	}
}

// nested_test.go covers the reading of a uid map for the nested-start decision,
// and the report of a nested start, which counts the outer start's layers.

package approval

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestBelowInitialUserNamespaceReadsTheUIDMap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		uidMap string
		want   bool
	}{
		{"InitialMapAsTheKernelPadsIt", "         0          0 4294967295\n", false},
		{"MapOfAStart", "      1000       1000          1\n", true},
		{"MapOfAnUnshareRoot", "         0       1000          1\n", true},
		{"MapOfANamespaceBelowThat", "         0          0          1\n", true},
		{"InitialMapAmongOtherLines", "0 0 4294967295\n1 1 1\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := belowInitialUserNamespace(tt.uidMap); got != tt.want {
				t.Errorf("belowInitialUserNamespace(%q) = %t; want %t", tt.uidMap, got, tt.want)
			}
		})
	}
}

func TestWithOuterStartLayersCountsNamespacesAndProcAsEnforced(t *testing.T) {
	t.Parallel()
	report := Report{Layers: []Layer{
		{Name: LayerLandlock, Enforced: true},
		{Name: LayerNamespaces, Reason: "the namespaces probe failed"},
		{Name: LayerProc, Reason: "no mount namespace"},
		{Name: LayerTerminal, Reason: "legacy_tiocsti is 1"},
	}}
	given := Report{Layers: append([]Layer(nil), report.Layers...)}

	got := report.WithOuterStartLayers()

	want := Report{Layers: []Layer{
		{Name: LayerLandlock, Enforced: true},
		{Name: LayerNamespaces, Enforced: true},
		{Name: LayerProc, Enforced: true},
		{Name: LayerTerminal, Reason: "legacy_tiocsti is 1"},
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("WithOuterStartLayers() mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(given, report); diff != "" {
		t.Errorf("WithOuterStartLayers() changed its report (-before +after):\n%s", diff)
	}
}

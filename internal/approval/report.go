// report.go holds the enforcement report: the layers of a start's confinement, each enforced or missing.
// It also builds the report of this machine.

package approval

import (
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/landlock"
)

// The names of a report's layers, in the order a report lists them.
const (
	LayerLandlock   = "landlock"
	LayerNamespaces = "namespaces"
	LayerProc       = "proc"
	LayerTerminal   = "terminal"
)

// Layer is one layer of the confinement and whether a machine enforces it.
type Layer struct {
	Name     string `json:"name"`
	Enforced bool   `json:"enforced"`
	// Reason says why the layer is missing, and is empty when it is enforced.
	Reason string `json:"reason"`
}

// Report states what a machine enforces.
// Layers holds LayerLandlock, LayerNamespaces, LayerProc and LayerTerminal, in that order.
type Report struct {
	Layers []Layer `json:"layers"`
}

// What a start without a layer lets through, as the layer's reason says after the failed check.
const (
	withoutLandlock = "; the program reaches every file you can, the approval store included, " +
		"and can approve its own change"
	// withoutLandlockUnderNamespaces follows withoutLandlock when the namespaces are enforced.
	// The namespace keeps the host's loopback out, and Landlock alone fences the program's own.
	withoutLandlockUnderNamespaces = ", and network.local_tcp: deny is not enforced: " +
		"the program binds and connects TCP ports on its own loopback"
	// withoutLandlockOrNamespaces follows withoutLandlock when the namespaces are missing as well.
	withoutLandlockOrNamespaces = ", and every TCP connect and bind to the host and the internet is open, " +
		"and it can signal every process you run and connect to every abstract unix socket of this machine"
	withoutNamespaces = "; the program runs without namespaces of its own: it can change the times, mode, group " +
		"and extended attributes of every file you own outside its grants, no read-only path is mounted, " +
		"the config directory included, so a grant that writes it lets the program change it, " +
		"and, while landlock keeps the approval store, the next start refuses until you approve the change, " +
		"unless the program put a link to another approved config directory in its place, " +
		"its processes can outlive tenter, UDP to the host and the internet is open, " +
		"its TCP connects reach the proxy's port on any address, " +
		"and the proxy listens on the host's 127.0.0.1 where every local process reaches it and its trusted routes; "
	withoutProc = "; the program's /proc is the host's: it lists every process of this machine " +
		"and the descriptor numbers each holds, and a pid from getpid or `$$` names another process's entry"
	withoutTerminal = "; the program can push input into your shell through TIOCSTI"
)

// procWayForward opens the way past a kernel that refuses a private /proc where the namespaces are made.
const procWayForward = "; the kernel refuses a new proc mount in a user namespace whose /proc is partly overmounted, " +
	"as a container runtime leaves it; way forward: run tenter where /proc is not overmounted"

// namespacesWayForward opens the way past a machine that refuses the namespaces.
const namespacesWayForward = "way forward: allow unprivileged user namespaces"

// namespaceSettings names the settings that namespacesWayForward goes through.
const namespaceSettings = " through `kernel.unprivileged_userns_clone`, `user.max_user_namespaces` " +
	"and `kernel.apparmor_restrict_unprivileged_userns`, and mount namespaces through `user.max_mnt_namespaces`"

// ReadLegacyTIOCSTI answers the trimmed content of the file path, which holds the `dev.tty.legacy_tiocsti` setting.
// A setting it cannot read answers empty, which the terminal check refuses.
func ReadLegacyTIOCSTI(path string) string {
	content, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(content))
}

// LandlockABIForTests, when not nil, answers in place of the kernel when a report asks for its Landlock ABI.
// The report then names the `landlock` layer as a kernel giving that answer would have it.
// Only test code sets it.
var LandlockABIForTests func() (int, error)

// CurrentReport answers the report of what this machine enforces now.
// It tries the namespaces and a private /proc in a probe child reached through commandPath.
// It reads the `dev.tty.legacy_tiocsti` setting from the file settingPath.
// A missing layer's reason names the failed check and what a start without the layer lets through.
func CurrentReport(commandPath []string, settingPath string) Report {
	namespacesError, procError := ProbeNamespaces(commandPath)
	landlockABI := landlock.LandlockABI
	if LandlockABIForTests != nil {
		landlockABI = LandlockABIForTests
	}
	landlockConsequence := withoutLandlock + withoutLandlockUnderNamespaces
	procConsequence := withoutProc + procWayForward
	if namespacesError != nil {
		landlockConsequence = withoutLandlock + withoutLandlockOrNamespaces
		// The namespaces layer's reason holds the way forward.
		procConsequence = withoutProc
	}
	layer := func(name string, failed error, consequence string) Layer {
		if failed == nil {
			return Layer{Name: name, Enforced: true}
		}
		return Layer{Name: name, Reason: strings.TrimPrefix(failed.Error(), "tenter: ") + consequence}
	}
	return Report{Layers: []Layer{
		layer(LayerLandlock, landlock.CheckKernel(landlockABI()), landlockConsequence),
		layer(LayerNamespaces, namespacesError, withoutNamespaces+namespacesWayForward+namespaceSettings),
		layer(LayerProc, procError, procConsequence),
		layer(LayerTerminal, landlock.CheckLegacyTIOCSTI(ReadLegacyTIOCSTI(settingPath)), withoutTerminal),
	}}
}

// WithOuterStartLayers answers r with LayerNamespaces and LayerProc enforced and their reasons cleared.
// A start nested in another tenter start counts both as provided by the outer start:
// for its approval check, its not-enforced line and required: true.
func (r Report) WithOuterStartLayers() Report {
	layers := slices.Clone(r.Layers)
	for i, layer := range layers {
		if layer.Name == LayerNamespaces || layer.Name == LayerProc {
			layers[i] = Layer{Name: layer.Name, Enforced: true}
		}
	}
	return Report{Layers: layers}
}

// Missing answers the layers that are not enforced, in the report's order.
func (r Report) Missing() []Layer {
	var missing []Layer
	for _, layer := range r.Layers {
		if !layer.Enforced {
			missing = append(missing, layer)
		}
	}
	return missing
}

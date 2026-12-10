// probe.go names the probe roles and the lines each writes on standard output when it succeeds.

package approval

import "errors"

// The arguments that make the running binary a probe child.
const (
	NamespacesProbeRole  = "__tenter-namespaces-probe"
	ConfinementProbeRole = "__tenter-confinement-probe"
)

// The lines the probe roles write before they exit 0.
// The namespaces probe writes NamespacesProbeLine, then ProcProbeLine once it has mounted a private /proc.
// A caller takes an exit 0 without the lines as a failed probe, since its command path then reached no probe role.
const (
	NamespacesProbeLine  = "tenter namespaces probe: namespaces made"
	ProcProbeLine        = "tenter namespaces probe: private /proc mounted"
	ConfinementProbeLine = "tenter confinement probe: unconfined"
)

// errNoMountNamespace is why no private /proc is mounted where the namespaces cannot be made.
var errNoMountNamespace = errors.New("tenter: no mount namespace to mount a private /proc in")

// probe.go names the probe roles and the line each writes on standard output when it succeeds.

package approval

// The arguments that make the running binary a probe child.
const (
	NamespacesProbeRole  = "__tenter-namespaces-probe"
	ConfinementProbeRole = "__tenter-confinement-probe"
)

// The line each probe role writes before it exits 0.
// A caller takes an exit 0 without the line as a failed probe, since its command path then reached no probe role.
const (
	NamespacesProbeLine  = "tenter namespaces probe: namespaces made"
	ConfinementProbeLine = "tenter confinement probe: unconfined"
)

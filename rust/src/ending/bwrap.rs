//! Says what a machine lacks on which `bwrap` makes no tents.

/// Returns what the user can do on a machine whose `bwrap` said this, when the machine is to blame.
/// The words are safe to print.
pub fn advice_for_machine(said: &[u8]) -> Option<&'static str> {
    let said = String::from_utf8_lossy(said);
    let says = |text: &str| said.contains(text);
    if says("Unknown option") {
        return Some(
            "this bwrap lacks an option that version 0.10 and newer have, so install a newer one",
        );
    }
    // Both messages also name a new namespace, and no profile helps with them.
    if says("ENOSPC") || says("kernel does not support user namespaces") {
        return Some(
            "this machine has no namespace left for bwrap, or its kernel supports no user namespaces: \
             look at the limits in /proc/sys/user/max_*_namespaces, \
             and at whether namespaces are nested too deeply here",
        );
    }
    (says("new namespace") || says("uid map") || says("RTM_NEWADDR")).then_some(
        "this machine does not let bwrap make tents without sudo. \
         On Ubuntu 24.04, an administrator allows it once by turning on Ubuntu's own profile for bwrap, \
         which the package apparmor-profiles holds: \
         sudo apt install apparmor-profiles && \
         sudo cp /usr/share/apparmor/extra-profiles/bwrap-userns-restrict /etc/apparmor.d/ && \
         sudo apparmor_parser -r /etc/apparmor.d/bwrap-userns-restrict",
    )
}

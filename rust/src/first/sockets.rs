//! Keeps the programs in a tent from the sockets of programs outside, with the part of Linux named Landlock.

use std::error::Error;
use std::io;

use landlock::{
    AccessError, AccessFs, CompatError, CompatLevel, Compatible, Errno, HandleAccessError,
    HandleAccessesError, PathBeneath, PathFd, Ruleset, RulesetAttr, RulesetCreatedAttr,
    RulesetError,
};

/// How the lock on sockets went.
pub enum SocketLock {
    /// Only a socket that was made under the same lock can be used by its path.
    Set,
    /// This Linux has no such lock, and nothing was changed.
    Missing,
}

/// Closes every socket outside for this process and all it starts. This process must have only one thread.
pub fn close_those_outside() -> io::Result<SocketLock> {
    let rules = Ruleset::default()
        .set_compatibility(CompatLevel::HardRequirement)
        .handle_access(AccessFs::ResolveUnix | AccessFs::Refer);
    let rules = match rules {
        Err(error) if is_missing(&error) => return Ok(SocketLock::Missing),
        rules => rules.map_err(from_landlock)?,
    };
    // Landlock always refuses to move a file to another folder, unless a rule allows it.
    let top = PathFd::new("/").map_err(from_landlock)?;
    let moves =
        PathBeneath::new(top, AccessFs::Refer).set_compatibility(CompatLevel::HardRequirement);
    rules
        .create()
        .and_then(|rules| rules.add_rule(moves))
        .and_then(|rules| rules.restrict_self())
        .map_err(from_landlock)?;
    Ok(SocketLock::Set)
}

/// Reports whether the error means that this Linux lacks a right that was asked for.
fn is_missing(error: &RulesetError) -> bool {
    matches!(
        error,
        RulesetError::HandleAccesses(HandleAccessesError::Fs(HandleAccessError::Compat(
            CompatError::Access(
                AccessError::Incompatible { .. } | AccessError::PartiallyCompatible { .. }
            )
        )))
    )
}

/// Returns the error that the kernel gave.
fn from_landlock(error: impl Error) -> io::Error {
    io::Error::from_raw_os_error(*Errno::from(error))
}

//! Keeps the programs in a tent from the sockets of programs outside, with the part of Linux named Landlock.

use std::error::Error;
use std::ffi::OsStr;
use std::io;
use std::os::unix::ffi::OsStrExt;

use landlock::{
    AccessError, AccessFs, CompatError, CompatLevel, Compatible, Errno, HandleAccessError,
    HandleAccessesError, PathBeneath, PathFd, Ruleset, RulesetAttr, RulesetCreatedAttr,
    RulesetError,
};

use crate::list::FullPath;

/// How the lock on sockets went.
pub enum SocketLock {
    /// Only a socket in an open folder, or one that was made under the same lock, can be used by its path.
    Set,
    /// This Linux has no such lock, and nothing was changed.
    Missing,
}

/// Closes every socket outside for this process and all it starts, but for those that lie in the `open` folders.
/// A folder that is gone is passed over.
/// This process must have only one thread.
pub fn close_those_outside(open: &[FullPath]) -> io::Result<SocketLock> {
    let rules = Ruleset::default()
        .set_compatibility(CompatLevel::HardRequirement)
        .handle_access(AccessFs::ResolveUnix | AccessFs::Refer);
    let rules = match rules {
        Err(error) if is_missing(&error) => return Ok(SocketLock::Missing),
        rules => rules.map_err(from_landlock)?,
    };
    // Landlock always refuses to move a file to another folder, unless a rule allows it.
    let moves = below(OsStr::new("/"), AccessFs::Refer)?;
    let mut rules = rules
        .create()
        .and_then(|rules| rules.add_rule(moves))
        .map_err(from_landlock)?;
    for folder in open {
        let sockets = match below(OsStr::from_bytes(folder.as_bytes()), AccessFs::ResolveUnix) {
            // The kernel removes a mount when the folder under it is removed outside.
            Err(error) if error.kind() == io::ErrorKind::NotFound => continue,
            sockets => sockets?,
        };
        rules = rules.add_rule(sockets).map_err(from_landlock)?;
    }
    rules.restrict_self().map_err(from_landlock)?;
    Ok(SocketLock::Set)
}

/// Returns the rule that gives the right in the folder and all below it.
fn below(folder: &OsStr, right: AccessFs) -> io::Result<PathBeneath<PathFd>> {
    let folder = PathFd::new(folder).map_err(from_landlock)?;
    Ok(PathBeneath::new(folder, right).set_compatibility(CompatLevel::HardRequirement))
}

/// Reports whether the error means that this Linux lacks a right that was asked for.
pub fn is_missing(error: &RulesetError) -> bool {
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
pub fn from_landlock(error: impl Error) -> io::Error {
    io::Error::from_raw_os_error(*Errno::from(error))
}

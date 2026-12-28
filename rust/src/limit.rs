//! The limit on how many files a process has open.

use std::io;

use rustix::process::{Resource, Rlimit, getrlimit, setrlimit};

/// Raises the soft limit of this process to the hard one, and returns the soft limit it had. `None` is no limit.
pub fn raise() -> io::Result<Option<u64>> {
    let had = getrlimit(Resource::Nofile);
    set_soft(had.maximum)?;
    Ok(had.current)
}

/// Gives this process, and the programs it starts from now on, the soft limit given.
pub fn set_soft(soft: Option<u64>) -> io::Result<()> {
    let limit = Rlimit {
        current: soft,
        maximum: hard(),
    };
    Ok(setrlimit(Resource::Nofile, limit)?)
}

/// Raises the soft limit of this process to `least`, or to the hard one when that is lower. A higher one stays.
pub fn raise_to(least: u64) -> io::Result<()> {
    let has = getrlimit(Resource::Nofile);
    let wanted = has.maximum.map_or(least, |most| most.min(least));
    if has.current.is_some_and(|soft| soft < wanted) {
        set_soft(Some(wanted))?;
    }
    Ok(())
}

/// Returns the hard limit of this process. `None` is no limit.
pub fn hard() -> Option<u64> {
    getrlimit(Resource::Nofile).maximum
}

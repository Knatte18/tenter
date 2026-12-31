//! The limits on how many files a process has open, and on what the kernel writes when it crashes.

use std::io;

use rustix::process::{
    DumpableBehavior, Resource, Rlimit, getrlimit, set_dumpable_behavior, setrlimit,
};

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

/// Gives this process, and the programs it starts from now on, a limit of 0 on the size of a core dump.
/// None of them can raise it again without rights over the whole machine.
pub fn allow_no_core_dumps() -> io::Result<()> {
    let nothing = Rlimit {
        current: Some(0),
        maximum: Some(0),
    };
    Ok(setrlimit(Resource::Core, nothing)?)
}

/// Keeps the kernel from writing the memory of this process anywhere when it crashes.
pub fn turn_off_core_dumps() -> io::Result<()> {
    allow_no_core_dumps()?;
    // The limit does not hold where the kernel gives core dumps to a program, such as systemd-coredump.
    Ok(set_dumpable_behavior(DumpableBehavior::NotDumpable)?)
}

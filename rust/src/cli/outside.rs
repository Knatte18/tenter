//! Does `tenter outside`, which an agent runs in its tent to have a command run outside it.

use std::ffi::OsString;
use std::process::ExitCode;

use super::Machine;
use crate::doors::outside_door::caller::run_outside;
use crate::refusal::Refusal;

/// Has the command run outside this tent, and returns its exit code.
/// The first argument is the name that the policy lists the command by.
pub fn outside(machine: &Machine, arguments: &[OsString]) -> Result<ExitCode, Refusal> {
    if !machine.is_tent()? {
        return Err(Refusal::new(
            "tenter outside works only in a tent: outside, run the command itself",
        ));
    }
    run_outside(arguments.iter().cloned()).map(ExitCode::from)
}

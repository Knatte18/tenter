//! Starts the library as the released program.

use std::env;
use std::ffi::OsString;
use std::process::ExitCode;

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let arguments: Vec<OsString> = env::args_os().collect();
    tenter_tent::run(&arguments)
}

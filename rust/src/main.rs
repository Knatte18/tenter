//! Starts the library as the released program.

use std::env;
use std::ffi::OsString;
use std::process::ExitCode;
use std::time::Duration;

use tenter_tent::Settings;
use tenter_tent::cli::Machine;
use tenter_tent::guard::serve;
use tenter_tent::login::Limits;

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let arguments: Vec<OsString> = env::args_os().collect();
    let settings = Settings {
        renewal: Limits {
            asked_after: Duration::from_mins(5),
            killed_after: Duration::from_secs(10),
        },
        guard: serve::Settings {
            command_limit: Duration::from_mins(1),
            settings_limit: Duration::from_secs(5),
            maker: None,
        },
        machine: Machine::real(),
    };
    tenter_tent::run(&arguments, &settings)
}

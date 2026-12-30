//! Starts the library as the released program.

use std::env;
use std::ffi::OsString;
use std::process::ExitCode;
use std::time::Duration;

use tenter::cli::Machine;
use tenter::guard::serve;
use tenter::helper::Waits;
use tenter::login::Limits;
use tenter::{Settings, daemon};

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let arguments: Vec<OsString> = env::args_os().collect();
    let settings = Settings {
        renewal: Limits {
            asked_after: Duration::from_mins(5),
            killed_after: Duration::from_secs(10),
        },
        daemon: daemon::Settings {
            guard: serve::Settings {
                command_limit: Duration::from_mins(1),
                settings_limit: Duration::from_secs(5),
                maker: None,
            },
            proxy: None,
            waits: Waits {
                answer: Duration::from_secs(20),
                end: Duration::from_secs(8),
            },
        },
        machine: Machine::real(),
    };
    tenter::run(&arguments, &settings)
}

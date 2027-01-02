//! Starts the library as the released program.

use std::env;
use std::ffi::OsString;
use std::process::ExitCode;
use std::time::Duration;

use tenter::cli::Machine;
use tenter::doors::git_door::doorman::serve;
use tenter::login::Limits;
use tenter::{Settings, daemon};

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let arguments: Vec<OsString> = env::args_os().collect();
    let machine = Machine::real();
    let settings = Settings {
        renewal: Limits {
            asked_after: Duration::from_mins(5),
            killed_after: Duration::from_secs(10),
        },
        daemon: daemon::Settings {
            doorman: serve::Settings {
                command_limit: Duration::from_mins(1),
                push_limit: Duration::from_mins(10),
                settings_limit: Duration::from_secs(5),
                maker: None,
            },
            proxy: None,
            waits: machine.proxy_waits,
        },
        // It is shorter than what tenter up and tenter down wait for the process that stops the command.
        command_grace: Duration::from_secs(5),
        machine,
    };
    tenter::run(&arguments, &settings)
}

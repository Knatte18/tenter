//! Starts the library as the tests of `tenter` need it, with times that a test can shorten. It is in no release.
//!
//! A project of such a test has a folder with a machine of its own, where the runtime folder is `run/tenter`.
//! What the test sets lies in files in that folder.

use std::env;
use std::ffi::OsString;
use std::fs;
use std::io::ErrorKind;
use std::path::Path;
use std::process::ExitCode;
use std::time::Duration;

use tenter_tent::Settings;
use tenter_tent::login::{self, Limits};

/// The file that holds how many milliseconds a renew command gets before it is asked to end.
const RENEW_WAIT_FILE: &str = "renew-wait";

/// What a renew command gets when the test has set nothing.
const USUAL_RENEW_WAIT: Duration = Duration::from_mins(1);

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let arguments: Vec<OsString> = env::args_os().collect();
    let settings = Settings {
        renewal: Limits {
            asked_after: renew_wait(&arguments),
            killed_after: Duration::from_secs(1),
        },
    };
    tenter_tent::run(&arguments, &settings)
}

/// Returns how long a renew command gets, when the arguments are those of a process that renews a login.
fn renew_wait(arguments: &[OsString]) -> Duration {
    let [_, word, camp_folder, ..] = arguments else {
        return USUAL_RENEW_WAIT;
    };
    // The folder of a camp lies in the runtime folder.
    let machine = Path::new(camp_folder).ancestors().nth(3);
    let Some(machine) = machine.filter(|_| word == login::WORD) else {
        return USUAL_RENEW_WAIT;
    };
    match fs::read_to_string(machine.join(RENEW_WAIT_FILE)) {
        Err(error) if error.kind() == ErrorKind::NotFound => USUAL_RENEW_WAIT,
        read => {
            let milliseconds = read.expect("the file of the test can be read").parse();
            Duration::from_millis(milliseconds.expect("the test has written a whole number"))
        }
    }
}

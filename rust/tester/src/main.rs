//! Starts the library as the tests of `tenter` need it, with times that a test can shorten. It is in no release.
//!
//! A project of such a test has a folder with a machine of its own, where the runtime folder is `run/tenter`,
//! and where `tent-mark` exists when the machine is a tent.
//! What the test sets lies in files in that folder.
//!
//! The arguments are those of the released program.
//! Before them can stand the word `on-machine`, the number of the user and the folder of the machine,
//! which a command of tenter then runs for.

use std::env;
use std::ffi::OsString;
use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

use tenter_tent::Settings;
use tenter_tent::cli::Machine;
use tenter_tent::guard::serve;
use tenter_tent::login::{self, Limits};

/// The argument that the number of the user and the folder of the machine follow.
const MACHINE_WORD: &str = "on-machine";

/// The file that holds how many milliseconds a renew command gets before it is asked to end.
const RENEW_WAIT_FILE: &str = "renew-wait";

/// What a renew command gets when the test has set nothing.
const USUAL_RENEW_WAIT: Duration = Duration::from_mins(1);

/// The file that holds how many milliseconds a command of git may run.
const GIT_WAIT_FILE: &str = "git-wait";

/// What a command of git gets when the test has set nothing.
const USUAL_GIT_WAIT: Duration = Duration::from_mins(10);

/// The file that holds the path of the program that makes the git rooms.
const MAKER_FILE: &str = "tent-maker";

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let mut arguments: Vec<OsString> = env::args_os().collect();
    let machine = take_machine(&mut arguments).unwrap_or_else(Machine::real);
    let settings = Settings {
        renewal: Limits {
            asked_after: renew_wait(&arguments),
            killed_after: Duration::from_secs(1),
        },
        guard: guard_settings(&arguments),
        machine,
    };
    tenter_tent::run(&arguments, &settings)
}

/// Takes the machine out of the arguments, when they begin with one.
fn take_machine(arguments: &mut Vec<OsString>) -> Option<Machine> {
    let [_, word, user_number, folder, ..] = arguments.as_slice() else {
        return None;
    };
    if word != MACHINE_WORD {
        return None;
    }
    let user_number = user_number.to_str().and_then(|number| number.parse().ok());
    let folder = Path::new(folder);
    let machine = Machine {
        user_number: user_number.expect("the test gives a whole number"),
        runtime_folder: folder.join("run/tenter"),
        tent_mark: folder.join("tent-mark"),
    };
    arguments.drain(1..4);
    Some(machine)
}

/// Returns how long a renew command gets, when the arguments are those of a process that renews a login.
fn renew_wait(arguments: &[OsString]) -> Duration {
    let machine = machine_of(arguments, login::WORD);
    wait_set(machine, RENEW_WAIT_FILE, USUAL_RENEW_WAIT)
}

/// Returns how the git guard works, when the arguments are those of a process that guards git.
fn guard_settings(arguments: &[OsString]) -> serve::Settings {
    let machine = machine_of(arguments, serve::WORD);
    let maker = machine.and_then(|machine| set_in(machine, MAKER_FILE));
    serve::Settings {
        command_limit: wait_set(machine, GIT_WAIT_FILE, USUAL_GIT_WAIT),
        settings_limit: Duration::from_mins(1),
        maker: maker.map(PathBuf::from),
    }
}

/// Returns the folder of the machine of the project whose camp a process with the word works for.
fn machine_of<'a>(arguments: &'a [OsString], wanted: &str) -> Option<&'a Path> {
    let [_, word, camp_folder, ..] = arguments else {
        return None;
    };
    // The folder of a camp lies in the runtime folder.
    let machine = Path::new(camp_folder).ancestors().nth(3);
    machine.filter(|_| word == wanted)
}

/// Returns what the test has written in the file of the machine, and nothing when it has written none.
fn set_in(machine: &Path, file: &str) -> Option<String> {
    match fs::read_to_string(machine.join(file)) {
        Err(error) if error.kind() == ErrorKind::NotFound => None,
        read => Some(read.expect("the file of the test can be read")),
    }
}

/// Returns the time that the test has set in the file of the machine, and `usual` when it has set none.
fn wait_set(machine: Option<&Path>, file: &str, usual: Duration) -> Duration {
    let milliseconds = machine.and_then(|machine| set_in(machine, file));
    milliseconds.map_or(usual, |milliseconds| {
        let milliseconds = milliseconds.parse();
        Duration::from_millis(milliseconds.expect("the test has written a whole number"))
    })
}

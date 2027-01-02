//! Starts the library as the tests of `tenter` need it, with times that a test can shorten
//! and a renewal of a login that a test can play. It is in no release.
//!
//! A project of such a test has a folder with a machine of its own, where the runtime folder is `run/tenter`,
//! where `linger` holds a file for each user whose processes live on, and where `tent-mark` exists
//! when the machine is a tent.
//! What the test sets lies in files in that folder.
//!
//! The arguments are those of the released program.
//! Before them can stand the word `on-machine`, the number of the user and the folder of the machine,
//! which a command of tenter then runs for.

use std::env;
use std::ffi::OsString;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::time::Duration;

use tenter::camp::StopWaits;
use tenter::cli::{Machine, OwnPrograms};
use tenter::doors::git_door::doorman::serve;
use tenter::helper::Waits;
use tenter::login::{self, Limits};
use tenter::{Settings, daemon};

/// The argument that the number of the user and the folder of the machine follow.
const MACHINE_WORD: &str = "on-machine";

/// The file that holds how many milliseconds a renew command gets before it is asked to end.
const RENEW_WAIT_FILE: &str = "renew-wait";

/// What a renew command gets when the test has set nothing.
const USUAL_RENEW_WAIT: Duration = Duration::from_mins(1);

/// The file that holds a script of the shell, which then runs in place of a process that renews a login.
const RENEWAL_SCRIPT_FILE: &str = "renewal-script";

/// The file that holds how many milliseconds a command of git may run.
const GIT_WAIT_FILE: &str = "git-wait";

/// The file that holds how many milliseconds a push may take.
const PUSH_WAIT_FILE: &str = "push-wait";

/// What a command of git gets when the test has set nothing, and a push too.
const USUAL_GIT_WAIT: Duration = Duration::from_mins(10);

/// The file that holds the path of the program that makes the tents and the git rooms.
const MAKER_FILE: &str = "tent-maker";

/// The file that holds the path of the program that `tenter up` tries and the camp daemon starts as its proxy.
const PROXY_FILE: &str = "proxy";

/// The argument that asks that program to be the proxy.
const PROXY_WORD: &str = "run-as-proxy";

/// The file that holds how many milliseconds `tenter up` and the camp daemon wait for an answer of the proxy.
const ANSWER_WAIT_FILE: &str = "answer-wait";

/// How long they wait for an answer when the test has set nothing.
const USUAL_ANSWER_WAIT: Duration = Duration::from_secs(20);

/// How long the camp daemon waits for the end of the proxy and of git.
/// It is longer than the time that git gets between being asked to end and being killed.
const END_WAIT: Duration = Duration::from_millis(2500);

/// How long a command that runs outside gets between being asked to end and being killed.
const COMMAND_GRACE: Duration = Duration::from_secs(1);

/// How long `tenter down` waits for what it stops, after it has asked and after it has killed.
/// It is longer than the time that the camp daemon waits for the end of its own programs.
const STOP_WAIT: Duration = Duration::from_secs(3);

/// Does what the arguments of this process ask for, and gives the exit code.
fn main() -> ExitCode {
    let mut arguments: Vec<OsString> = env::args_os().collect();
    let machine = take_machine(&mut arguments).unwrap_or_else(Machine::real);
    let settings = Settings {
        renewal: Limits {
            asked_after: renew_wait(&arguments),
            killed_after: Duration::from_secs(1),
        },
        daemon: daemon_settings(&arguments),
        command_grace: COMMAND_GRACE,
        machine,
    };
    play_renewal_when_set(&arguments);
    tenter::run(&arguments, &settings)
}

/// Replaces this process by the script that the test has set, when the arguments are those of a process
/// that renews a login. It returns when there is nothing to replace it by.
fn play_renewal_when_set(arguments: &[OsString]) {
    let machine = machine_of(arguments, login::WORD);
    let Some(script) = machine.and_then(|machine| set_in(machine, RENEWAL_SCRIPT_FILE)) else {
        return;
    };
    let error = Command::new("/bin/sh").arg("-c").arg(script).exec();
    panic!("the script of the test cannot be run: {error}");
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
    let set = |file| PathBuf::from(set_in(folder, file).unwrap_or_default());
    let own = env::current_exe().expect("the path of this program is known");
    let machine = Machine {
        user_number: user_number.expect("the test gives a whole number"),
        runtime_folder: folder.join("run/tenter"),
        tent_mark: folder.join("tent-mark"),
        linger_folder: folder.join("linger"),
        programs: OwnPrograms {
            tenter: own,
            maker: set(MAKER_FILE),
            proxy: set(PROXY_FILE),
        },
        own_arguments: arguments[1..4].to_vec(),
        proxy_arguments: vec![PROXY_WORD.into()],
        proxy_waits: proxy_waits(Some(folder)),
        stop_waits: StopWaits {
            asked: STOP_WAIT,
            killed: STOP_WAIT,
        },
    };
    arguments.drain(1..4);
    Some(machine)
}

/// Returns how long a renew command gets, when the arguments are those of a process that renews a login.
fn renew_wait(arguments: &[OsString]) -> Duration {
    let machine = machine_of(arguments, login::WORD);
    wait_set(machine, RENEW_WAIT_FILE, USUAL_RENEW_WAIT)
}

/// Returns how the camp daemon works, when the arguments are those of one.
fn daemon_settings(arguments: &[OsString]) -> daemon::Settings {
    let machine = machine_of(arguments, daemon::WORD);
    let set = |file| machine.and_then(|machine| set_in(machine, file));
    daemon::Settings {
        doorman: serve::Settings {
            command_limit: wait_set(machine, GIT_WAIT_FILE, USUAL_GIT_WAIT),
            push_limit: wait_set(machine, PUSH_WAIT_FILE, USUAL_GIT_WAIT),
            settings_limit: Duration::from_mins(1),
            maker: set(MAKER_FILE).map(PathBuf::from),
        },
        proxy: set(PROXY_FILE).map(|program| vec![program.into(), PROXY_WORD.into()]),
        waits: proxy_waits(machine),
    }
}

/// Returns how long the proxy of the machine is waited for.
fn proxy_waits(machine: Option<&Path>) -> Waits {
    Waits {
        answer: wait_set(machine, ANSWER_WAIT_FILE, USUAL_ANSWER_WAIT),
        end: END_WAIT,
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

//! Runs programs in tents: it does every command of `tenter`, and all that those commands start but the proxy.
//!
//! The function `run` does all that the program is started for.
//! A user starts it with a command line, and the program starts itself with a word of its own:
//! to make a tent, to start one in the group that limits its memory, to be the camp daemon, which guards git for the tents of a camp and has their logins renewed,
//! to be the door process, which runs commands outside for the tents of a camp,
//! to renew a login, and to do what is left when a tent is gone.
//! In a tent, the same file is the first program, stands where `git` is, asks for a change of the policy,
//! and has a command run outside, also when it is started by the name of that command.
//!
//! A tent is made from a list, which says everything that the tent opens,
//! and the program adds what every tent has of its own.
//! It refuses a list that it cannot follow to the letter.
//! The modules that work out the list start no program, and the modules that make a tent do not call them.

pub mod ask;
pub mod camp;
mod camp_path;
pub mod cli;
pub mod daemon;
pub mod decide;
pub mod doors;
mod ending;
mod escape;
mod faults;
pub mod filter;
pub mod finished;
mod first;
mod held_folders;
pub mod helper;
mod kernel;
pub mod learn;
mod limit;
mod list;
mod listening;
pub mod log;
pub mod login;
mod look_up;
mod make;
mod messages;
mod misspelling;
mod mount_list;
pub mod packs;
mod places;
pub mod policy;
mod random;
mod records_folder;
mod refusal;
pub mod repositories;
mod rooms;
pub mod sha256;
mod stay;
mod tent;
mod terminal;

use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::ErrorKind;
use std::path::Path;
use std::process::ExitCode;
use std::time::Duration;

use refusal::Refusal;

/// The exit code when the tent could not be made or its program not started, and when a command was not done.
const NOT_STARTED: u8 = 125;

/// A path that exists in every tent, and not outside.
const TENT_MARK: &str = "/etc/tenter";

/// The words that this program starts itself with outside the tents. None is a command of the user.
const OWN_WORDS: [&str; 6] = [
    make::WORD,
    tent::group::WORD,
    ending::WORD,
    daemon::WORD,
    doors::outside_door::process::WORD,
    login::WORD,
];

/// What differs between the program in a release and the one that tests start.
pub struct Settings {
    /// How long the command that renews a login may take.
    pub renewal: login::Limits,
    /// How the camp daemon works.
    pub daemon: daemon::Settings,
    /// What a command that runs outside for a tent gets to end between the signal that asks and the one that kills.
    pub command_grace: Duration,
    /// Where the commands find the camps, and who runs them.
    pub machine: cli::Machine,
}

/// Does what the arguments ask for, and gives the exit code of the process.
/// The arguments are all those of this process, with the name it was started by first.
pub fn run(arguments: &[OsString], settings: &Settings) -> ExitCode {
    // It comes before git, since a name that a policy lists can begin as those of git's own commands do.
    if let Some(line) = doors::outside_door::caller::line_when_called_by_name(arguments) {
        return code_of(cli::run(&line, &settings.machine));
    }
    if let Some(code) = doors::git_door::shim::run_when_asked(arguments) {
        return code;
    }
    code_of(match arguments.get(1..).unwrap_or_default() {
        [word, sockets @ ..] if word == first::WORD => run_first(sockets),
        asked @ [word, ..] if OWN_WORDS.iter().any(|own| word == own) => {
            let started_by = arguments.first().map(OsString::as_os_str);
            run_outside(started_by.unwrap_or_default(), asked, settings)
        }
        // A help is printed in a tent too, and the other commands refuse a tent in words of their own.
        line => cli::run(line, &settings.machine),
    })
}

/// Returns the exit code of what was done, and prints why when it was refused.
fn code_of(done: Result<ExitCode, Refusal>) -> ExitCode {
    done.unwrap_or_else(|refusal| {
        refusal.print();
        ExitCode::from(NOT_STARTED)
    })
}

/// Reports whether this process runs in a tent.
fn is_tent() -> Result<bool, Refusal> {
    match fs::symlink_metadata(TENT_MARK) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(false),
        found => found
            .map(|_| true)
            .map_err(|error| Refusal::because("whether this is a tent is not known", error)),
    }
}

/// Returns the refusal for a word of this program's own that a user wrote.
fn refuse_own_word() -> Refusal {
    Refusal::new(
        "only tenter itself uses this word, and never with these arguments: tenter --help lists the commands",
    )
}

/// Runs as the first program in a tent, with the sockets that have the numbers, and gives the program's exit code.
/// It refuses to outside the tents.
fn run_first(sockets: &[OsString]) -> Result<ExitCode, Refusal> {
    if !is_tent()? {
        return Err(refuse_own_word());
    }
    Ok(first::run(sockets))
}

/// Does what this program starts itself for outside the tents, and gives the exit code of the process.
fn run_outside(
    started_by: &OsStr,
    asked: &[OsString],
    settings: &Settings,
) -> Result<ExitCode, Refusal> {
    if is_tent()? {
        return Err(Refusal::new(
            "this is a tent, and this works only outside the tents",
        ));
    }
    match asked {
        [word, list] if word == make::WORD => make::make(Path::new(list)),
        [word, own_file, socket, program, arguments @ ..] if word == tent::group::WORD => {
            tent::group::start(own_file, socket, program, arguments)
        }
        [word, folder, lock, code] if word == ending::WORD => {
            end_tent(Path::new(folder), lock, code, &settings.machine)
        }
        [word, camp_folder, records] if word == daemon::WORD => {
            daemon::run(camp_folder, records, started_by, &settings.daemon)
        }
        [word, camp_folder, records] if word == doors::outside_door::process::WORD => {
            doors::outside_door::process::run(camp_folder, records, settings.command_grace)
        }
        [word, camp_folder, file, expires @ ..] if word == login::WORD && !expires.is_empty() => {
            login::renew(camp_folder, file, expires, &settings.renewal)
        }
        _ => Err(refuse_own_word()),
    }
}

/// Does what is left when the tent that has the folder is gone, and gives the exit code, which is `code`.
fn end_tent(
    folder: &Path,
    lock: &OsStr,
    code: &OsStr,
    machine: &cli::Machine,
) -> Result<ExitCode, Refusal> {
    let camps = camp::Camps {
        folder: machine.runtime_folder.clone(),
    };
    let searches = ending::Searches {
        made_names: decide::describe_made_names,
        absence: decide::explain_absence,
    };
    ending::end(&camps, folder, lock, code, &searches)
}

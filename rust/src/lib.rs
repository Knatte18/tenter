//! Makes the finished list of a tent and the tent itself, and answers what tenter asks about policy, packs and tents.
//! It also renews logins, guards git for the tents of a camp, clears up after git when that guard was killed,
//! and does some of tenter's commands.
//!
//! The list says everything that the tent opens,
//! and the program adds what every tent has of its own.
//! The program refuses a list that it cannot follow to the letter.
//! In the tent, the same file is the first program, and stands where `git` is.
//! The function `run` does all that the program is started for.
//! The code that answers questions is in modules of its own, which start no program,
//! and which the code that makes a tent does not call.

mod asked;
pub mod camp;
mod camp_path;
pub mod cli;
mod decide;
mod ending;
mod escape;
pub mod filter;
pub mod finished;
mod first;
pub mod guard;
mod helper;
mod kernel;
mod limit;
mod list;
pub mod log;
pub mod login;
mod look_up;
mod make;
pub mod packs;
mod places;
pub mod policy;
mod refusal;
pub mod repositories;
mod rooms;
pub mod sha256;
mod shim;
mod stay;
mod tent;
mod terminal;

use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::ErrorKind;
use std::path::Path;
use std::process::ExitCode;

use refusal::Refusal;

/// The exit code when the tent could not be made or its program not started, when a question got no answer,
/// and when a command of tenter was not done.
const NOT_STARTED: u8 = 125;

/// A path that exists in every tent, and not outside.
const TENT_MARK: &str = "/etc/tenter";

/// What differs between the program in a release and the one that tests start.
pub struct Settings {
    /// How long the command that renews a login may take.
    pub renewal: login::Limits,
    /// How the git guard works.
    pub guard: guard::serve::Settings,
    /// Where the commands of tenter find the camps, and who runs them.
    pub machine: cli::Machine,
}

/// Does what the arguments ask for, and gives the exit code of the process.
/// The arguments are all those of this process, with the name it was started by first.
pub fn run(arguments: &[OsString], settings: &Settings) -> ExitCode {
    if let Some(code) = shim::run_when_asked(arguments) {
        return code;
    }
    let done = match arguments.get(1..).unwrap_or_default() {
        [word, sockets @ ..] if word == first::WORD => Ok(first::run(sockets)),
        // A help is printed in a tent too, and the other commands refuse a tent in words of their own.
        [word, line @ ..] if word == cli::WORD => cli::run(line, &settings.machine),
        asked => {
            let started_by = arguments.first().map(OsString::as_os_str);
            run_outside(started_by.unwrap_or_default(), asked, settings)
        }
    };
    done.unwrap_or_else(|refusal| {
        refusal.print();
        ExitCode::from(NOT_STARTED)
    })
}

/// Does what is only done outside the tents, and gives the exit code of the process.
fn run_outside(
    started_by: &OsStr,
    asked: &[OsString],
    settings: &Settings,
) -> Result<ExitCode, Refusal> {
    match fs::symlink_metadata(TENT_MARK) {
        Err(error) if error.kind() == ErrorKind::NotFound => {}
        Err(error) => {
            return Err(Refusal::because(
                "whether this is a tent is not known",
                error,
            ));
        }
        Ok(_) => {
            return Err(Refusal::new(
                "this is a tent, and this works only outside the tents",
            ));
        }
    }
    match asked {
        [word, list] if word == "make" => make::make(Path::new(list)),
        [word, lock] if word == camp_path::WORD => {
            asked::answer_under_lock(lock, camp_path::answer)
        }
        [word, lock] if word == packs::WORD => asked::answer_under_lock(lock, packs::answer),
        [word] if word == decide::WORD => asked::answer(decide::answer),
        [word] if word == guard::WORD => asked::answer(guard::answer),
        // The second path only tells the processes of a camp apart from outside.
        [word, camp_folder, _] if word == guard::serve::WORD => {
            guard::serve::run(camp_folder, started_by, &settings.guard)
        }
        [word, lock] if word == decide::LIST_WORD => {
            asked::answer_under_lock(lock, decide::answer_list)
        }
        [word] if word == decide::LIST_WORD => asked::answer(decide::answer_list),
        [word, camp_folder, file, expires @ ..] if word == login::WORD && !expires.is_empty() => {
            login::renew(camp_folder, file, expires, &settings.renewal)
        }
        _ => Err(Refusal::new(format!(
            "usage: tenter-tent make <list>, tenter-tent {} or {} <number of the lock>, \
             tenter-tent {} [<number of the lock>], tenter-tent {}, tenter-tent {}, \
             tenter-tent {} <folder of the camp> <.tenter>, \
             tenter-tent {} <folder of the camp> <login file> <name in the file>..., \
             or tenter-tent {} <command of tenter>",
            camp_path::WORD,
            packs::WORD,
            decide::LIST_WORD,
            decide::WORD,
            guard::WORD,
            guard::serve::WORD,
            login::WORD,
            cli::WORD
        ))),
    }
}

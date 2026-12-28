//! Makes a tent from the finished list that tenter hands over, and reads the policy for it.
//!
//! The list says everything that the tent holds. The program refuses a list that it cannot follow to the letter.
//! In the tent, the same file is the first program, and stands where `git` is.
//! The function `run` does all that the program is started for.
//! The code that decides what a policy means is in modules of its own, which start no program,
//! and which the code that makes a tent does not call.

mod asked;
mod camp_path;
mod ending;
mod escape;
mod first;
mod kernel;
mod limit;
mod list;
mod make;
mod places;
pub mod policy;
mod refusal;
mod rooms;
mod shim;
mod stay;
mod tent;
mod terminal;

use std::ffi::OsString;
use std::fs;
use std::io::ErrorKind;
use std::path::Path;
use std::process::ExitCode;

use refusal::Refusal;

/// The exit code when the tent could not be made or its program not started, or when a question got no answer.
const NOT_STARTED: u8 = 125;

/// A path that exists in every tent, and not outside.
const TENT_MARK: &str = "/etc/tenter";

/// Does what the arguments ask for, and gives the exit code of the process.
/// The arguments are all those of this process, with the name it was started by first.
pub fn run(arguments: &[OsString]) -> ExitCode {
    if let Some(code) = shim::run_when_asked(arguments) {
        return code;
    }
    let done = match arguments.get(1..).unwrap_or_default() {
        [word, sockets @ ..] if word == first::WORD => Ok(first::run(sockets)),
        asked => run_outside(asked),
    };
    done.unwrap_or_else(|refusal| {
        refusal.print();
        ExitCode::from(NOT_STARTED)
    })
}

/// Does what is only done outside the tents, and gives the exit code of the process.
fn run_outside(asked: &[OsString]) -> Result<ExitCode, Refusal> {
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
        [word, lock] if word == camp_path::WORD => asked::answer(lock, camp_path::answer),
        _ => Err(Refusal::new(format!(
            "usage: tenter-tent make <list>, or tenter-tent {} <number of the lock>",
            camp_path::WORD
        ))),
    }
}

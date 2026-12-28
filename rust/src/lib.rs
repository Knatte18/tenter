//! Makes a tent from the finished list that tenter hands over.
//!
//! The list says everything that the tent holds. The program refuses a list that it cannot follow to the letter.
//! In the tent, the same file is the first program, and stands where `git` is.
//! The library has one function, which does all that the program is started for.

mod ending;
mod escape;
mod first;
mod kernel;
mod limit;
mod list;
mod make;
mod places;
mod refusal;
mod rooms;
mod shim;
mod stay;
mod tent;
mod terminal;

use std::ffi::OsString;
use std::path::Path;
use std::process::ExitCode;

use refusal::Refusal;

/// The exit code when the tent could not be made or its program not started.
const NOT_STARTED: u8 = 125;

/// Does what the arguments ask for, and gives the exit code of the process.
/// The arguments are all those of this process, with the name it was started by first.
pub fn run(arguments: &[OsString]) -> ExitCode {
    if let Some(code) = shim::run_when_asked(arguments) {
        return code;
    }
    let made = match arguments.get(1..).unwrap_or_default() {
        [word, list] if word == "make" => make::make(Path::new(list)),
        [word, sockets @ ..] if word == first::WORD => Ok(first::run(sockets)),
        _ => Err(Refusal::new("usage: tenter-tent make <list>")),
    };
    made.unwrap_or_else(|refusal| {
        refusal.print();
        ExitCode::from(NOT_STARTED)
    })
}

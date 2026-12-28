//! Makes a tent from the finished list that tenter hands over.
//!
//! The list says everything that the tent holds. The program refuses a list that it cannot follow to the letter.
//! In the tent, the same file is the first program, and stands where `git` is.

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

use std::env;
use std::ffi::OsString;
use std::io::{self, Write};
use std::path::Path;
use std::process::ExitCode;

use refusal::Refusal;

/// The exit code when the tent could not be made or its program not started.
const NOT_STARTED: u8 = 125;

/// Does what the arguments ask for, and gives the exit code.
fn main() -> ExitCode {
    let arguments: Vec<OsString> = env::args_os().collect();
    if let Some(code) = shim::run_when_asked(&arguments) {
        return code;
    }
    let made = match arguments.get(1..).unwrap_or_default() {
        [word, list] if word == "make" => make::make(Path::new(list)),
        [word, socket] if word == first::WORD => Ok(first::run(socket)),
        _ => Err(Refusal::new("usage: tenter-tent make <list>")),
    };
    made.unwrap_or_else(|refusal| {
        // Nobody is left to tell when the errors have no reader, and the exit code says the rest.
        let _ = writeln!(io::stderr(), "tenter: error: {refusal}");
        ExitCode::from(NOT_STARTED)
    })
}

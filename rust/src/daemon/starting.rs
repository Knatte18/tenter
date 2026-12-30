//! Starts a process of a camp in the background, and waits until it serves.

use std::io::{self, BufRead, BufReader, Write};
use std::os::fd::AsFd;
use std::path::Path;
use std::process::{Command, Stdio};

use super::Handed;
use super::asking::Answer;
use crate::kernel;
use crate::list::{Object, Text};

/// Starts the program at the path as the process that the word asks for, of the camp with the folder,
/// and returns when it serves the live tents.
/// `records` is the `.tenter` folder of the project,
/// and the environment holds variables for what the process starts, each as `NAME=value`.
/// The process itself has no variables, and lives on when this one ends. After an error there is none.
/// The camp must have no other such process, and `SIGPIPE` must do nothing to this one.
/// The words of an error are not safe to print.
pub fn start(
    program: &Path,
    word: &str,
    camp_folder: &Path,
    records: &Path,
    environment: Vec<Text>,
) -> Result<(), Vec<u8>> {
    let failed = |error: io::Error| error.to_string().into_bytes();
    let told = serde_json::to_vec(&Handed { environment }).expect("texts can be written as JSON");
    let (answers, their_answers) = io::pipe().map_err(failed)?;
    let (their_variables, mut variables) = io::pipe().map_err(failed)?;
    let mut command = Command::new(program);
    command
        .arg(word)
        .args([camp_folder, records])
        .current_dir("/")
        // Variables such as LD_PRELOAD would change what the daemon does.
        .env_clear()
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    // In the order of the numbers that the daemon knows them by.
    let files = [their_answers.as_fd(), their_variables.as_fd()];
    let mut daemon =
        kernel::start_to_live_on_with_numbered_files(command, &files).map_err(failed)?;
    drop((their_answers, their_variables));
    // When this fails, the daemon has ended, and what it said or how it ended tells more.
    let _ = variables.write_all(&told);
    // The daemon reads until the end.
    drop(variables);
    let mut line = Vec::new();
    let read = BufReader::new(answers).read_until(b'\n', &mut line);
    let reason = match read.ok().and_then(|_| serde_json::from_slice(&line).ok()) {
        Some(Object(Answer { serves: true, .. })) => return Ok(()),
        Some(Object(Answer { reason, .. })) => Some(reason.into_bytes()),
        None => None,
    };
    let ended = daemon.wait().map_err(failed)?;
    Err(reason.unwrap_or_else(|| format!("it ended without a reason: {ended}").into_bytes()))
}

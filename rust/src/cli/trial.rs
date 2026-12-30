//! Tries whether this machine can make tents, with a tent that has no program.

use std::fs::File;
use std::io::{self, ErrorKind, Read, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;
use std::process::{Command, ExitStatus, Stdio};

use super::output::readable;
use super::starting::full_path;
use crate::ending::{OUTCOME_FILE, advice_for_machine, read_outcome};
use crate::list::ForTent;
use crate::refusal::Refusal;
use crate::{kernel, make};

/// The file in a tent's folder with the list that the tent is made from.
pub const HANDED_LIST_FILE: &str = "handed-list";

/// Has the program at the path make the tent and end it again, and says what the machine lacks when that fails.
/// The folder is that of the tent, and must be empty but for its lock.
/// The kernel must keep the exit statuses of this process's children.
pub fn try_tent(maker: &Path, tent: ForTent, folder: &Path) -> Result<(), Refusal> {
    let outcome_file = folder.join(OUTCOME_FILE);
    let list_file = folder.join(HANDED_LIST_FILE);
    let content = tent.written_to_try(&full_path(outcome_file.as_os_str().as_bytes().to_vec())?);
    write_new(&list_file, &content).map_err(|error| {
        let path = readable(list_file.as_os_str().as_bytes());
        Refusal::because(&path, error)
    })?;
    let ran = run_maker(maker, &list_file);
    match read_outcome(&outcome_file) {
        Ok(Ok(_)) => Ok(()),
        Ok(Err(refusal)) => Err(with_advice(refusal)),
        Err(error) if error.kind() == ErrorKind::NotFound => Err(Refusal::because(
            "this machine was not tried",
            why_nothing_told(ran),
        )),
        Err(error) => {
            let path = readable(outcome_file.as_os_str().as_bytes());
            Err(Refusal::because(&path, error))
        }
    }
}

/// Puts the content in a new file at the path, which only the user can read.
pub fn write_new(path: &Path, content: &[u8]) -> io::Result<()> {
    let mut options = File::options();
    let mut file = options
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(path)?;
    file.write_all(content)
}

/// Runs the program at the path with the list, and returns what it wrote and how it ended.
/// The kernel kills it when the thread that calls this has ended.
fn run_maker(maker: &Path, list_file: &Path) -> io::Result<(Vec<u8>, ExitStatus)> {
    let (mut said, errors) = io::pipe()?;
    let mut command = Command::new(maker);
    command
        .arg(make::WORD)
        .arg(list_file)
        .stdin(Stdio::null())
        .stdout(errors.try_clone()?)
        .stderr(errors);
    let mut child = kernel::start_with_files(command, &[])?;
    let mut written = Vec::new();
    said.read_to_end(&mut written)?;
    Ok((written, child.wait()?))
}

/// Returns why a program that ran so did not tell how the tent went.
fn why_nothing_told(ran: io::Result<(Vec<u8>, ExitStatus)>) -> String {
    let (said, ended) = match ran {
        Ok(ran) => ran,
        Err(error) => return error.to_string(),
    };
    let said = said.trim_ascii();
    let reason = said.strip_prefix(b"tenter: error: ").unwrap_or(said);
    if !reason.is_empty() {
        return readable(reason);
    }
    if ended.success() {
        return "the program that makes the tents told nothing".to_owned();
    }
    ended.to_string()
}

/// Returns the refusal with what the user can do, when the machine is to blame.
fn with_advice(refusal: Refusal) -> Refusal {
    let advice = match &refusal {
        Refusal::Bwrap { said } => advice_for_machine(said),
        _ => None,
    };
    match advice {
        Some(advice) => Refusal::because(&refusal.to_string(), advice),
        None => refusal,
    }
}

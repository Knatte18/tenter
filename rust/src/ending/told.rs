//! The two files that say how a tent goes. Their form is described in `docs/design/rust.md`.

use std::ffi::OsStr;
use std::fs::{self, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

use rustix::io::Errno;
use rustix::process::Pid;
use serde::Serialize;

use super::Outcome;
use crate::escape;
use crate::list::{Bytes, FullPath};
use crate::refusal::Refusal;

/// The version of the form that an outcome is written in.
const VERSION: u64 = 1;

/// The place of the start time among the fields of `/proc/<pid>/stat` that follow the program's name.
const START_TIME: usize = 19;

/// How a tent went, as it is written. What a kind does not have is absent.
#[derive(Default, Serialize)]
struct OutcomeForm {
    version: u64,
    kind: &'static str,
    exit_code: Option<u8>,
    name: Option<Bytes>,
    path: Option<Bytes>,
    text: Option<Bytes>,
    number: Option<i32>,
}

/// The tent's first process, as it is written. This form never changes.
#[derive(Serialize)]
struct FirstProcessForm {
    first_process: i32,
    first_process_start: u64,
}

/// Writes how a tent went to the file, which is there only once it is whole.
pub fn write_outcome(file: &FullPath, went: &Result<Outcome, Refusal>) -> io::Result<()> {
    let mut form = match went {
        Ok(outcome) => form_of_outcome(outcome),
        Err(refusal) => form_of_refusal(refusal),
    };
    form.version = VERSION;
    replace(file, &form)
}

/// Writes which process is the tent's first to the file, when there is one. The process must be running.
/// The file is there only once it is whole.
pub fn write_first_process(file: Option<&FullPath>, process: Pid) -> Result<(), Refusal> {
    let Some(file) = file else {
        return Ok(());
    };
    let first_process = process.as_raw_nonzero().get();
    start_time(first_process)
        .and_then(|first_process_start| {
            let form = FirstProcessForm {
                first_process,
                first_process_start,
            };
            replace(file, &form)
        })
        .map_err(|error| Refusal::because("the tent's first process cannot be written down", error))
}

/// Returns the form of how a tent went that was made.
fn form_of_outcome(outcome: &Outcome) -> OutcomeForm {
    match outcome {
        Outcome::Ended { code, lost_output } => OutcomeForm {
            kind: "ended",
            exit_code: Some(*code),
            number: lost_output.as_ref().map(number_of),
            ..OutcomeForm::default()
        },
        Outcome::Made => OutcomeForm {
            kind: "made",
            ..OutcomeForm::default()
        },
    }
}

/// Returns the form of a refusal, where the text is as it was before it was made safe to print.
fn form_of_refusal(refusal: &Refusal) -> OutcomeForm {
    let bytes = |bytes: &Vec<u8>| Some(Bytes::from(bytes.clone()));
    let empty = OutcomeForm::default();
    match refusal {
        Refusal::NotFound { name } => OutcomeForm {
            kind: "not-found",
            name: bytes(name),
            ..empty
        },
        Refusal::NotStarted { name, number } => OutcomeForm {
            kind: "not-started",
            name: bytes(name),
            number: Some(*number),
            ..empty
        },
        Refusal::Bwrap { said } => OutcomeForm {
            kind: "bwrap",
            text: bytes(said),
            ..empty
        },
        Refusal::EndedEarly { said } => OutcomeForm {
            kind: "ended-early",
            text: bytes(said),
            ..empty
        },
        Refusal::Misplaced { path, why } => OutcomeForm {
            kind: "misplaced",
            path: path.as_ref().and_then(bytes),
            text: why.as_ref().map(|why| escape::original(why).into()),
            ..empty
        },
        Refusal::Replaced { path } => OutcomeForm {
            kind: "replaced",
            path: bytes(path),
            ..empty
        },
        Refusal::Signal { number } => OutcomeForm {
            kind: "signal",
            number: Some(*number),
            ..empty
        },
        Refusal::Other(reason) => OutcomeForm {
            kind: "other",
            text: Some(escape::original(reason).into()),
            ..empty
        },
    }
}

/// Returns the kernel's number for the error, or that of a failed write when it has none.
fn number_of(error: &io::Error) -> i32 {
    error
        .raw_os_error()
        .unwrap_or_else(|| Errno::IO.raw_os_error())
}

/// Returns when the process started, in the kernel's clock ticks since the machine did.
fn start_time(process: i32) -> io::Result<u64> {
    let content = fs::read(format!("/proc/{process}/stat"))?;
    // The program's name stands in parentheses, and can itself hold spaces and parentheses.
    let after_name = content.rsplit(|&byte| byte == b')').next();
    after_name
        .and_then(|fields| std::str::from_utf8(fields).ok())
        .and_then(|fields| fields.split_ascii_whitespace().nth(START_TIME))
        .and_then(|started| started.parse().ok())
        .ok_or_else(|| ErrorKind::InvalidData.into())
}

/// Puts the content in the file, so that a reader finds all of it or no file.
fn replace(file: &FullPath, content: &impl Serialize) -> io::Result<()> {
    let unfinished = [file.as_bytes(), b".new"].concat();
    let unfinished = Path::new(OsStr::from_bytes(&unfinished));
    let mut opened = File::options()
        .create(true)
        .write(true)
        .truncate(true)
        .mode(0o600)
        .open(unfinished)?;
    opened.write_all(&serde_json::to_vec(content)?)?;
    drop(opened);
    fs::rename(unfinished, OsStr::from_bytes(file.as_bytes()))
}

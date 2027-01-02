//! The two files that say how a tent goes. Their form is described in `docs/design/rust.md`.

use std::borrow::Cow;
use std::ffi::OsStr;
use std::fs::{self, File};
use std::io::{self, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

use rustix::io::Errno;
use rustix::process::Pid;
use serde::{Deserialize, Serialize};

use super::{MetLimit, Outcome};
use crate::camp::process::start_time;
use crate::escape;
use crate::list::{Bytes, FullPath, Object, nullable};
use crate::refusal::Refusal;

/// The version of the form that an outcome is written in.
const VERSION: u64 = 1;

/// How a tent went, as it is written. What a kind does not have is absent.
#[derive(Default, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct OutcomeForm {
    version: u64,
    kind: Cow<'static, str>,
    #[serde(deserialize_with = "nullable")]
    exit_code: Option<u8>,
    #[serde(deserialize_with = "nullable")]
    name: Option<Bytes>,
    #[serde(deserialize_with = "nullable")]
    path: Option<Bytes>,
    #[serde(deserialize_with = "nullable")]
    text: Option<Bytes>,
    #[serde(deserialize_with = "nullable")]
    number: Option<i32>,
    /// It is written only when there is one, so that an older tenter can read how every other tent went.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    met_limit: Option<MetLimit>,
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

/// Returns how the tent went that the file tells about: how it was made, or why it was refused.
/// The outer error is about the file itself, and is that of a missing file when nothing was told.
pub fn read_outcome(file: &Path) -> io::Result<Result<Outcome, Refusal>> {
    let Object(form): Object<OutcomeForm> = serde_json::from_slice(&fs::read(file)?)?;
    let wrong = || io::Error::from(io::ErrorKind::InvalidData);
    if form.version != VERSION {
        return Err(wrong());
    }
    let owned = |bytes: Bytes| bytes.as_bytes().to_vec();
    let OutcomeForm {
        kind,
        exit_code,
        name,
        path,
        text,
        number,
        met_limit,
        ..
    } = form;
    let name = name.map(owned);
    let path = path.map(owned);
    let text = text.map(owned);
    let went = match (kind.as_ref(), exit_code, name, path, text, number) {
        ("ended", Some(code), .., number) => Ok(Outcome::Ended {
            code,
            lost_output: number.map(io::Error::from_raw_os_error),
            met_limit,
        }),
        ("made", ..) => Ok(Outcome::Made),
        ("not-found", _, Some(name), ..) => Err(Refusal::NotFound { name }),
        ("not-started", _, Some(name), .., Some(number)) => {
            Err(Refusal::NotStarted { name, number })
        }
        ("bwrap", .., Some(said), _) => Err(Refusal::Bwrap { said }),
        ("ended-early", .., Some(said), _) => Err(Refusal::EndedEarly { said }),
        ("misplaced", _, _, path, why, _) if path.is_some() || why.is_some() => {
            Err(Refusal::Misplaced {
                path,
                why: why.map(|why| escape::readable(&why)),
            })
        }
        ("replaced", _, _, Some(path), ..) => Err(Refusal::Replaced { path }),
        ("signal", .., Some(number)) => Err(Refusal::Signal { number }),
        ("other", .., Some(reason), _) => Err(Refusal::new(escape::readable(&reason))),
        _ => return Err(wrong()),
    };
    Ok(went)
}

/// Writes which process is the tent's first to the file, when there is one. The process must be running.
/// The file is there only once it is whole.
pub fn write_first_process(file: Option<&FullPath>, process: Pid) -> Result<(), Refusal> {
    let Some(file) = file else {
        return Ok(());
    };
    start_time(process)
        .and_then(|first_process_start| {
            let form = FirstProcessForm {
                first_process: process.as_raw_nonzero().get(),
                first_process_start,
            };
            replace(file, &form)
        })
        .map_err(|error| Refusal::because("the tent's first process cannot be written down", error))
}

/// Returns the form of how a tent went that was made.
fn form_of_outcome(outcome: &Outcome) -> OutcomeForm {
    match outcome {
        Outcome::Ended {
            code,
            lost_output,
            met_limit,
        } => OutcomeForm {
            kind: "ended".into(),
            exit_code: Some(*code),
            number: lost_output.as_ref().map(number_of),
            met_limit: met_limit.clone(),
            ..OutcomeForm::default()
        },
        Outcome::Made => OutcomeForm {
            kind: "made".into(),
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
            kind: "not-found".into(),
            name: bytes(name),
            ..empty
        },
        Refusal::NotStarted { name, number } => OutcomeForm {
            kind: "not-started".into(),
            name: bytes(name),
            number: Some(*number),
            ..empty
        },
        Refusal::Bwrap { said } => OutcomeForm {
            kind: "bwrap".into(),
            text: bytes(said),
            ..empty
        },
        Refusal::EndedEarly { said } => OutcomeForm {
            kind: "ended-early".into(),
            text: bytes(said),
            ..empty
        },
        Refusal::Misplaced { path, why } => OutcomeForm {
            kind: "misplaced".into(),
            path: path.as_ref().and_then(bytes),
            text: why.as_ref().map(|why| escape::original(why).into()),
            ..empty
        },
        Refusal::Replaced { path } => OutcomeForm {
            kind: "replaced".into(),
            path: bytes(path),
            ..empty
        },
        Refusal::Signal { number } => OutcomeForm {
            kind: "signal".into(),
            number: Some(*number),
            ..empty
        },
        Refusal::Other(reason) => OutcomeForm {
            kind: "other".into(),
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

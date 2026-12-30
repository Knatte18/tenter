//! Sends a command in a locked repository to the git guard, with the text of the files that its options name.

use std::env;
use std::ffi::OsString;
use std::io::{self, Write};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::process::ExitCode;

use super::command::{Asked, set_among};
use super::request::{self, Request};
use super::words::Words;
use super::{GIVEN_UP, paths, say};
use crate::door::{Command, Work};
use crate::escape;
use crate::list::Bytes;
use crate::refusal::Refusal;

/// The variables that give paths on git's command line another meaning.
const PATH_VARIABLES: [&str; 4] = [
    "GIT_LITERAL_PATHSPECS",
    "GIT_GLOB_PATHSPECS",
    "GIT_NOGLOB_PATHSPECS",
    "GIT_ICASE_PATHSPECS",
];

/// The variables that give a commit or a tag its name and time.
const NAME_VARIABLES: [&str; 6] = [
    "GIT_AUTHOR_NAME",
    "GIT_AUTHOR_EMAIL",
    "GIT_AUTHOR_DATE",
    "GIT_COMMITTER_NAME",
    "GIT_COMMITTER_EMAIL",
    "GIT_COMMITTER_DATE",
];

/// Has the git guard do the command, writes what git wrote, and returns the exit code.
/// `forms` are those of the command that the tent has.
pub fn send(forms: &[&'static Command], asked: &Asked) -> ExitCode {
    match request_of(forms, asked).and_then(|request| request::ask(&request)) {
        Ok(answer) => {
            // This fails only when nobody reads it.
            let _ = write_all(io::stdout(), answer.output.as_ref());
            let _ = write_all(io::stderr(), answer.errors.as_ref());
            // The kernel, too, keeps only the last byte of an exit code.
            ExitCode::from(answer.code as u8)
        }
        Err(refusal) => {
            say(&format!("error: {refusal}"));
            ExitCode::from(GIVEN_UP)
        }
    }
}

/// Writes the bytes, if there are any.
fn write_all(mut to: impl Write, bytes: Option<&Bytes>) -> io::Result<()> {
    to.write_all(bytes.map_or(b"", Bytes::as_bytes))?;
    to.flush()
}

/// Returns the command as a request to the guard. It moves this process to the folder that the command works in.
fn request_of(forms: &[&'static Command], asked: &Asked) -> Result<Request, Refusal> {
    let set = set_among(&PATH_VARIABLES);
    if !set.is_empty() {
        return Err(Refusal::new(format!(
            "the git door cannot follow {}: run the command without it, as with env -u {}",
            set.join(", "),
            set.join(" -u ")
        )));
    }
    follow_options(asked)?;
    let read = Words::read(forms, asked.words)?;
    let folder = env::current_dir()
        .map_err(|error| Refusal::because("the working folder cannot be found", error))?;
    let message = match read.message_file {
        Some(name) => Some(paths::read_file(name)?),
        None if read.messages.is_empty() => None,
        None => Some(read.messages.join(&b"\n\n"[..])),
    };
    let paths = match read.path_file {
        Some(name) => paths::read_paths(name, read.has_zero_bytes)?,
        None => read.paths.iter().map(|path| path.to_vec()).collect(),
    };
    let set = set_among(&NAME_VARIABLES);
    if !set.is_empty() && read.command.has_author() {
        let made = match read.command.work {
            Work::Tag => "tag",
            _ => "commit",
        };
        say(&format!(
            "warning: the git door does not use {}: a {made} has the name in the git settings outside the tent",
            set.join(", ")
        ));
    }
    Ok(Request {
        folder: folder.into_os_string().into_vec().into(),
        command: read.command.name.to_owned(),
        options: read.options,
        message: message.map(Bytes::from),
        source: read.source.map(|source| source.to_vec().into()),
        new_name: read.new_name.map(|name| name.to_vec().into()),
        paths: paths.into_iter().map(Bytes::from).collect(),
    })
}

/// Does what git's own options before the command ask for, and refuses those that the door does not take.
fn follow_options(asked: &Asked) -> Result<(), Refusal> {
    let mut options = asked.options.iter().map(|option| option.as_bytes());
    while let Some(option) = options.next() {
        let value = match option {
            b"--no-pager" | b"-P" => continue,
            b"-c" | b"-C" => options.next(),
            _ => None,
        };
        match value {
            Some(setting) if option == b"-c" => {
                if !setting.eq_ignore_ascii_case(b"commit.gpgsign=false") {
                    return Err(Refusal::new(format!(
                        "the git door does not take the setting {}: leave -c out",
                        escape::text(setting)
                    )));
                }
            }
            // Git stays where it is for an empty name.
            Some(b"") => {}
            Some(folder) => {
                env::set_current_dir(OsString::from_vec(folder.to_vec())).map_err(|error| {
                    let folder = escape::text(folder);
                    Refusal::because(&format!("the folder {folder} cannot be used"), error)
                })?;
            }
            None => {
                return Err(Refusal::new(format!(
                    "the git door does not take {} before {}: leave it out",
                    escape::text(option),
                    escape::text(asked.word)
                )));
            }
        }
    }
    Ok(())
}

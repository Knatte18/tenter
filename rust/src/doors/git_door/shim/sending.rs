//! Sends a command in a locked repository out of the tent: to the git doorman, with the text of the files
//! that its options name, or to the user's own doorman as the agent wrote it.

use std::env;
use std::ffi::{OsStr, OsString};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::process::ExitCode;

use super::command::{Asked, set_among};
use super::request::{self, Request};
use super::words::Words;
use super::{GIVEN_UP, paths, say};
use crate::doors::git_door::table::{Command, Work};
use crate::doors::outside_door::caller::run_outside_in_place;
use crate::escape;
use crate::finished::GIT_NAME;
use crate::list::Bytes;
use crate::refusal::Refusal;

/// The variables that give paths on git's command line another meaning.
const PATH_VARIABLES: [&str; 4] = [
    "GIT_LITERAL_PATHSPECS",
    "GIT_GLOB_PATHSPECS",
    "GIT_NOGLOB_PATHSPECS",
    "GIT_ICASE_PATHSPECS",
];

/// The variables that give a commit or a tag its name.
const NAME_VARIABLES: [&str; 4] = [
    "GIT_AUTHOR_NAME",
    "GIT_AUTHOR_EMAIL",
    "GIT_COMMITTER_NAME",
    "GIT_COMMITTER_EMAIL",
];

/// The variables that give a commit or a tag its time.
const TIME_VARIABLES: [&str; 2] = ["GIT_AUTHOR_DATE", "GIT_COMMITTER_DATE"];

/// Has the git doorman do the command, and returns the exit code.
/// `forms` are those of the command that the tent has.
pub fn send(forms: &[&'static Command], asked: &Asked) -> ExitCode {
    code_of(request_of(forms, asked).and_then(|request| request::ask(&request)))
}

/// Has the user's own doorman for git do the command, with every word as the agent wrote it, and returns the exit code.
pub fn send_as_written(asked: &Asked) -> ExitCode {
    let before = asked.options.iter().map(OsString::as_os_str);
    let word = OsStr::from_bytes(asked.word);
    let after = asked.words.iter().map(OsString::as_os_str);
    let words = [OsStr::from_bytes(GIT_NAME)]
        .into_iter()
        .chain(before)
        .chain([word])
        .chain(after);
    let mut set = set_among(&PATH_VARIABLES);
    set.extend(set_among(&NAME_VARIABLES));
    set.extend(set_among(&TIME_VARIABLES));
    if !set.is_empty() {
        say(&format!(
            "warning: the program outside does not get {}",
            set.join(", ")
        ));
    }
    code_of(run_outside_in_place(words.map(OsStr::to_owned)))
}

/// Returns the exit code of a command that was sent, and says why when it was not done.
fn code_of(sent: Result<u8, Refusal>) -> ExitCode {
    ExitCode::from(sent.unwrap_or_else(|refusal| {
        say(&format!("error: {refusal}"));
        GIVEN_UP
    }))
}

/// Returns the command as a request to the doorman. It moves this process to the folder that the command works in.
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
    if read.command.has_author() {
        warn_of_unused_variables(read.command);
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

/// Says which variables for the name and the time of what the command makes are set and not used, and why.
fn warn_of_unused_variables(command: &Command) {
    let kinds = [
        (
            set_among(&NAME_VARIABLES),
            "the name in the git settings outside the tent",
        ),
        (set_among(&TIME_VARIABLES), "the time when it is made"),
    ];
    let (set, has): (Vec<_>, Vec<_>) = kinds.into_iter().filter(|(set, _)| !set.is_empty()).unzip();
    if set.is_empty() {
        return;
    }
    let made = match command.work {
        Work::Tag => "tag",
        _ => "commit",
    };
    say(&format!(
        "warning: the git door does not use {}: a {made} has {}",
        set.concat().join(", "),
        has.join(" and ")
    ));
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

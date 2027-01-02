//! The program that stands where `git` is in the tent.
//!
//! It becomes the real git for a command that only asks.
//! A command that the git door takes from this tent, such as an add or a commit, it sends to the git doorman,
//! or to a doorman of the user's own, when the git folder is locked, and otherwise becomes the real git too.
//! Any other command it starts and waits for, and so one of the door that only lists branches or tags.
//! When such a one fails and the git folder is locked, it says so and what to do instead.
//! It protects nothing: the lock and the doorman do.

mod command;
mod paths;
pub(crate) mod request;
mod sending;
mod words;

use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::{self, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::process::{CommandExt, ExitStatusExt};
use std::path::Path;
use std::process::{Command, ExitCode};

use crate::doors::door::beside::{end_by_signal, run_beside};
use crate::kernel;
use crate::list::List;
use crate::refusal::Refusal;
use crate::tent::{self, Plan};
use command::{Asked, COMMAND_PREFIX};

/// Where the real git lies in a tent that holds git.
const REAL_GIT: &str = "/run/tenter/git";

/// The exit code when the real git cannot be started, or a command is not sent out of the tent.
/// Git itself ends with it when it gives up.
const GIVEN_UP: u8 = 128;

/// Adds the mounts of the real git and of the shim to the plan, when the list has git.
/// The places must be in the plan already, so that the mount of a folder does not hide one of these.
pub fn add_mounts(list: &List, plan: &mut Plan) -> Result<(), Refusal> {
    let Some(git) = &list.git else {
        return Ok(());
    };
    plan.mount_to_read(git, REAL_GIT.as_bytes())?;
    plan.mount_own_file(git.as_bytes())
}

/// Acts as git when this process was started as git in a tent, and returns the exit code.
/// It returns nothing, and has done nothing, when this process was started as something else.
/// `arguments` are all those of this process, with the name it was started by first.
pub fn run_when_asked(arguments: &[OsString]) -> Option<ExitCode> {
    if !is_started_as_git(arguments.first()?) || fs::symlink_metadata(REAL_GIT).is_err() {
        return None;
    }
    let ended = run(arguments).unwrap_or_else(|error| {
        say(&format!("error: the real git cannot be started: {error}"));
        ExitCode::from(GIVEN_UP)
    });
    Some(ended)
}

/// Reports whether `name`, or the file that this process runs from, is called git or as one of its commands.
fn is_started_as_git(name: &OsStr) -> bool {
    // Whoever starts a program chooses the name it is given, so the file counts too.
    let file = fs::read_link("/proc/self/exe").unwrap_or_default();
    [Path::new(name), &file].into_iter().any(|path| {
        let base = path.file_name().unwrap_or_default().as_bytes();
        base == b"git" || base.starts_with(COMMAND_PREFIX)
    })
}

/// Does what git was asked for, and returns the exit code when this process has not become the real git.
/// It gives an error when the real git cannot be started.
fn run(arguments: &[OsString]) -> io::Result<ExitCode> {
    // Who started this process may have set the signal to be ignored.
    kernel::keep_exit_statuses()?;
    let asked = Asked::read(arguments);
    let taken = command::taken_words();
    let for_doorman = asked.for_doorman(&taken);
    let is_plain = || !for_doorman.is_empty() && (asked.asks_for_help() || !asked.is_locked());
    if asked.names_folders || asked.only_asks() || is_plain() {
        return Err(real_git(arguments).exec());
    }
    if !for_doorman.is_empty() && !asked.only_lists(&for_doorman) {
        return Ok(if command::has_own_doorman() {
            sending::send_as_written(&asked)
        } else {
            sending::send(&for_doorman, &asked)
        });
    }
    let status = run_beside(|| real_git(arguments).spawn())?;
    if let Some(signal) = status.signal() {
        end_by_signal(signal);
    } else if asked.has_failed(status) && asked.is_locked() {
        say(&asked.advice(&taken));
    }
    Ok(ExitCode::from(tent::code_of(status)))
}

/// Returns the command that starts the real git with the arguments, which begin with the name that it gets.
fn real_git(arguments: &[OsString]) -> Command {
    let mut git = Command::new(REAL_GIT);
    if let [name, rest @ ..] = arguments {
        git.arg0(name).args(rest);
    }
    git
}

/// Writes a line that comes from tenter and not from git. Its text must be safe to print.
fn say(line: &str) {
    // Nobody is left to tell when the errors have no reader, and the exit code says the rest.
    let _ = writeln!(io::stderr(), "tenter: {line}");
}

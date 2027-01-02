//! What is told in files about a tent, what this program becomes when the tent is gone, and what it does then.

mod bwrap;
mod gone;
mod told;
mod too_low;

use std::ffi::OsStr;
use std::io;
use std::os::fd::RawFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::process::CommandExt;
use std::process::{self, ExitCode};

use serde::{Deserialize, Serialize};

use crate::list::{Command, FullPath, List};
use crate::messages::warn;
use crate::refusal::Refusal;
use crate::{NOT_STARTED, escape, kernel, limit};
pub use bwrap::advice_for_machine;
pub use gone::{OUTCOME_FILE, Searches, WORD, end};
pub(crate) use told::read_outcome;
pub use told::write_first_process;
pub(crate) use too_low::{advice_on_low_limit, says_killed};

/// How a tent went that was made.
pub enum Outcome {
    /// The program ended with this exit code, or with 128 and the number of the signal that ended it.
    Ended {
        code: u8,
        /// Why a part of the program's output could not be written. A reader that is gone is no reason.
        /// It can also be why the program could not be waited for, and `SIGKILL` then ended it.
        lost_output: Option<io::Error>,
        /// What the tent met of the limit on its memory, when a program may have been ended there.
        met_limit: Option<MetLimit>,
    },
    /// There was no program to run.
    Made,
}

/// What a tent met of the limit on its memory.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct MetLimit {
    /// How many processes the kernel ended at the limit. `None` when the tent was gone before that could be read.
    pub ended: Option<u64>,
    /// The limit in bytes that `tenter run` itself had, when it was lower than the one of the policy and held instead.
    pub of_starter: Option<u64>,
}

/// What this process was started with, and what it hands on to the command that it becomes.
pub struct Origin {
    /// The numbers of the open files above 2.
    pub files: Vec<RawFd>,
    /// The soft limit on open files. `None` is no limit.
    pub open_files: Option<u64>,
}

/// What follows when a tent is gone, or could not be made.
pub struct Ending {
    outcome_file: Option<FullPath>,
    at_end: Option<Command>,
    origin: Origin,
}

impl Ending {
    /// Takes what the list says about the end out of it.
    pub fn take_from(list: &mut List, origin: Origin) -> Self {
        Self {
            outcome_file: list.outcome_file.take(),
            at_end: list.at_end.take(),
            origin,
        }
    }

    /// Tells how the tent went, in the file for it or else on this process's errors.
    /// It then becomes the command for the end, and returns the exit code only when there is none or it cannot start.
    pub fn finish(self, went: &Result<Outcome, Refusal>) -> ExitCode {
        let code = match went {
            Ok(Outcome::Ended { code, .. }) => *code,
            Ok(Outcome::Made) => 0,
            Err(_) => NOT_STARTED,
        };
        let told = self
            .outcome_file
            .as_ref()
            .map(|file| told::write_outcome(file, went));
        if let Some(Err(error)) = &told {
            Refusal::because("it cannot be written how the tent went", error).print();
        }
        if !matches!(told, Some(Ok(()))) {
            print(went);
        }
        if let Some(command) = &self.at_end {
            let error = self.origin.become_command(command, code);
            let path = escape::text(command.path.as_bytes());
            Refusal::because(&format!("{path} cannot be started"), error).print();
        }
        ExitCode::from(code)
    }
}

impl Origin {
    /// Turns this process into the command, with the exit code as one more argument, and returns why when that fails.
    fn become_command(&self, command: &Command, code: u8) -> io::Error {
        let ready =
            kernel::pass_on_files(&self.files).and_then(|()| limit::set_soft(self.open_files));
        if let Err(error) = ready {
            return error;
        }
        let arguments = command.arguments.iter();
        process::Command::new(OsStr::from_bytes(command.path.as_bytes()))
            .args(arguments.map(|argument| OsStr::from_bytes(argument.as_bytes())))
            .arg(code.to_string())
            .exec()
    }
}

/// Writes what the user must know about how a tent went to this process's errors.
fn print(went: &Result<Outcome, Refusal>) {
    match went {
        Ok(Outcome::Ended {
            lost_output: Some(error),
            ..
        }) => warn_of_lost_output(error),
        Ok(_) => {}
        Err(refusal) => refusal.print(),
    }
}

/// Tells the user that a part of the program's output is lost, and why.
fn warn_of_lost_output(error: &io::Error) {
    warn(format!("the program's output could not all be written: {error}").as_bytes());
}

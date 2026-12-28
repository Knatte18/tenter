//! Holds the reason why a tent is not made, or why a command of git is not done in one.

use std::ffi::c_int;
use std::fmt;
use std::io::{self, Write};

use signal_hook::low_level::signal_name;

use crate::escape;

/// Why a tent is not made, its program not started, or a command of git not done.
/// It is shown in words that are safe to print. The bytes in it are as the list or the tent has them.
#[derive(Debug)]
pub enum Refusal {
    /// No folder of the search path has the program with the name.
    NotFound { name: Vec<u8> },
    /// The kernel in the tent refused to start the program, for the reason that has this number.
    NotStarted { name: Vec<u8>, number: i32 },
    /// `bwrap` could not make the tent, and said this.
    Bwrap { said: Vec<u8> },
    /// The tent was made, and ended before its program was started. `said` is why.
    EndedEarly { said: Vec<u8> },
    /// The mount at the path is not what it should be, or cannot be checked when there is a reason why.
    /// Without a path, no mount can be checked.
    Misplaced {
        path: Option<Vec<u8>>,
        why: Option<String>,
    },
    /// Another file has taken the place of the one that this process runs from.
    Replaced { path: Vec<u8> },
    /// The signal with this number came before the program was started.
    Signal { number: c_int },
    /// Any other reason, in words that are safe to print.
    Other(String),
}

impl Refusal {
    /// Returns a refusal with a reason, in which text from a list or a tent must already be safe to print.
    pub fn new(reason: impl Into<String>) -> Self {
        Self::Other(reason.into())
    }

    /// Returns a refusal that says what failed and why.
    /// Text from a list or a tent must already be safe to print in both.
    pub fn because(what: &str, reason: impl fmt::Display) -> Self {
        Self::new(format!("{what}: {reason}"))
    }

    /// Returns the refusal of a part of the list that is right, but that this program has no code for.
    /// The part is named as in "the field `git`".
    pub fn unbuilt(part: &str) -> Self {
        Self::new(format!(
            "the list has {part}, which tenter-tent cannot make yet"
        ))
    }

    /// Writes the refusal to this process's errors.
    pub fn print(&self) {
        // Nobody is left to tell when the errors have no reader, and the exit code says the rest.
        let _ = writeln!(io::stderr(), "tenter: error: {self}");
    }
}

impl fmt::Display for Refusal {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::NotFound { name } => {
                write!(formatter, "the tent has no program {}", escape::text(name))
            }
            Self::NotStarted { name, number } => {
                let error = io::Error::from_raw_os_error(*number);
                let name = escape::text(name);
                write!(formatter, "{name} cannot be started in the tent: {error}")
            }
            Self::Bwrap { said } => {
                let said = escape::text(said);
                write!(formatter, "bwrap could not make the tent: {said}")
            }
            Self::EndedEarly { said } => {
                let said = escape::text(said);
                write!(
                    formatter,
                    "the tent ended before the program was started: {said}"
                )
            }
            Self::Misplaced { path, why } => {
                let mount = path.as_ref().map_or_else(
                    || "the mounts of the tent".into(),
                    |path| format!("the mount of {}", escape::text(path)),
                );
                match why {
                    Some(why) => write!(formatter, "{mount} cannot be checked: {why}"),
                    None => write!(formatter, "{mount} did not land where it should"),
                }
            }
            Self::Replaced { path } => {
                let path = escape::text(path);
                write!(
                    formatter,
                    "{path} was replaced since this command started: run the command again"
                )
            }
            Self::Signal { number } => {
                let name = signal_name(*number).unwrap_or("one without a name");
                write!(
                    formatter,
                    "the program was not started, since a signal came first: {name}"
                )
            }
            Self::Other(reason) => formatter.write_str(reason),
        }
    }
}

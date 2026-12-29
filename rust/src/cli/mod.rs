//! The command line of `tenter`: the one table of its commands, the reading of what a user wrote, the help,
//! the scripts for completion, and those commands that are done here.

mod arguments;
mod camps;
mod columns;
pub mod commands;
mod completion;
mod help;
mod init;
mod list;
mod output;
mod refused;
mod requests;

use std::env;
use std::ffi::OsString;
use std::fs;
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use jiff::Timestamp;
use jiff::tz::TimeZone;
use rustix::process::{Signal, geteuid};

use crate::TENT_MARK;
use crate::camp::{Camp, Camps, Failure};
use crate::kernel::{self, Action};
use crate::refusal::Refusal;
use arguments::Asked;
use commands::Does;
use output::Output;

/// The first argument that has this program do a command of `tenter`. The whole command line of the user follows it.
pub const WORD: &str = "command-line";

/// What a cell shows when it has no value.
const NO_VALUE: &str = "-";

/// What a cell shows when its value is not known.
const UNKNOWN: &str = "unknown";

/// What the commands know of the machine and the user. No option, variable or file changes it.
pub struct Machine {
    /// The number of the user who runs tenter.
    pub user_number: u32,
    /// Where the user's camps are marked.
    pub runtime_folder: PathBuf,
    /// A path that exists in every tent, and not outside.
    pub tent_mark: PathBuf,
}

impl Machine {
    /// Returns the machine that this process runs on, with the user who started it.
    pub fn real() -> Self {
        let user_number = geteuid().as_raw();
        Self {
            user_number,
            runtime_folder: format!("/run/user/{user_number}/tenter").into(),
            tent_mark: TENT_MARK.into(),
        }
    }

    /// Refuses a user and a place that tenter does not run for.
    fn check(&self) -> Result<(), Refusal> {
        if self.user_number == 0 {
            return Err(Refusal::new(
                "tenter does not run as root: run it as your own user",
            ));
        }
        match fs::symlink_metadata(&self.tent_mark) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
            Err(error) => Err(Refusal::because(
                "tenter cannot tell whether this is a tent",
                error,
            )),
            Ok(_) => Err(Refusal::new(
                "this is a tent, and tenter's commands work only outside the tents",
            )),
        }
    }
}

/// Does what the command line asks for, and gives the exit code of the process.
/// The command line does not hold the name of the program.
/// Where tenter may not run, only a help or a script is printed, and all else is refused for that reason.
pub fn run(line: &[OsString], machine: &Machine) -> Result<ExitCode, Refusal> {
    // A reader that has seen enough, such as head, then ends this process without a message.
    kernel::set_action(Signal::PIPE, &Action::DEFAULT)
        .map_err(|error| Refusal::because("a signal cannot be set", error))?;
    let checked = machine.check();
    let asked = match Asked::read(line) {
        Ok(asked) => asked,
        Err(wrong) => return Err(checked.err().unwrap_or(wrong)),
    };
    let camps = Camps {
        folder: machine.runtime_folder.clone(),
    };
    match asked.command().does {
        Does::Elsewhere => {
            let name = help::full_name(&asked.path);
            return Err(checked
                .err()
                .unwrap_or_else(|| Refusal::new(format!("{name} is not done by this program"))));
        }
        _ if asked.wants_help => print(&help::text(&asked.path))?,
        Does::Help => match help::asked_for(&asked.arguments) {
            Ok(text) => print(&text)?,
            Err(wrong) => return Err(checked.err().unwrap_or(wrong)),
        },
        Does::Script(shell) => {
            let is_described = !asked.is_on("no-descriptions");
            print(&completion::script(shell, is_described))?;
        }
        Does::Init => {
            checked?;
            init::init(asked.arguments.first().map(Path::new))?;
        }
        Does::List => {
            checked?;
            list::list(&camps)?;
        }
        Does::Camps => {
            checked?;
            camps::camps(&camps, asked.is_on("json"))?;
        }
        Does::Log => {
            checked?;
            let found = current_camp(&camps)?;
            if asked.is_on("refused") {
                refused::show(&found)?;
            } else {
                requests::show(&found)?;
            }
        }
        Does::Group => unreachable!("a line that names no command of a group is refused"),
    }
    Ok(ExitCode::SUCCESS)
}

/// Prints the text.
fn print(text: &str) -> Result<(), Refusal> {
    Output::open()
        .and_then(|mut output| output.write_all(text.as_bytes()))
        .map_err(|error| unwritten(&error))
}

/// Returns the refusal for output that cannot be written.
fn unwritten(error: &io::Error) -> Refusal {
    Refusal::because("the output cannot be written", error)
}

/// Returns the refusal for something about the camps that cannot be read.
fn unread(failure: &Failure) -> Refusal {
    Refusal::new(output::readable(&failure.text()))
}

/// Returns the camp that covers the current folder.
fn current_camp(camps: &Camps) -> Result<Camp, Refusal> {
    let folder = env::current_dir()
        .map_err(|error| Refusal::because("the current folder is not known", error))?;
    let found = camps.find(&folder).map_err(|failure| unread(&failure))?;
    found.ok_or_else(|| {
        let folder = output::readable(folder.as_os_str().as_bytes());
        Refusal::new(format!("no camp covers {folder}: tenter up starts one"))
    })
}

/// Returns the folder as it is printed for a camp that covers `camp_path`: from the name of that path on.
/// The folder is seen from that path or is a full path. One that lies elsewhere is returned as it is.
fn folder_in_camp(camp_path: &Path, folder: &Path) -> PathBuf {
    let seen = if folder.is_absolute() {
        match folder.strip_prefix(camp_path) {
            Ok(seen) => seen,
            Err(_) => return folder.to_path_buf(),
        }
    } else {
        folder
    };
    let name = camp_path.file_name().unwrap_or(camp_path.as_os_str());
    // Taking the parts one by one leaves out a single dot.
    Path::new(name).join(seen).components().collect()
}

/// Returns the time as it is printed, in the time zone of the user.
fn local_time(moment: Timestamp) -> String {
    let local = TimeZone::system().to_datetime(moment);
    local.strftime("%Y-%m-%d %H:%M:%S").to_string()
}

/// Returns the moment that lies so many seconds after 1970, and nothing for 0, which stands for an unknown one.
fn known_moment(seconds: i64) -> Option<Timestamp> {
    (seconds != 0)
        .then(|| Timestamp::from_second(seconds).ok())
        .flatten()
}

/// Returns the cell for a time in seconds since 1970, which is 0 when it is unknown.
fn time_cell(seconds: i64) -> Vec<u8> {
    known_moment(seconds)
        .map_or_else(|| UNKNOWN.into(), local_time)
        .into_bytes()
}

/// Returns the cell for a text, which is empty when it is unknown.
fn text_cell(text: &[u8]) -> Vec<u8> {
    if text.is_empty() {
        return UNKNOWN.into();
    }
    text.to_vec()
}

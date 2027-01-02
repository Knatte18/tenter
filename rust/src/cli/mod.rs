//! The command line of `tenter`: the one table of its commands, the reading of what a user wrote, the help,
//! the scripts for completion, and what each command does.

mod add;
mod approve;
mod ask;
mod camps;
mod certificates;
mod changes;
mod columns;
pub mod commands;
mod completion;
mod down;
mod explaining;
mod help;
mod init;
mod learn;
mod list;
mod missing_places;
mod mistake;
mod one_path;
mod output;
mod outside;
mod outside_programs;
mod propose;
mod push_addresses;
mod refused;
mod requests;
mod run;
mod settling;
mod show;
mod sources;
mod starting;
mod trial;
mod up;
mod user;

use std::env;
use std::ffi::OsString;
use std::fs;
use std::io::{self, ErrorKind, Write};
use std::iter;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

use clap::Parser;
use jiff::Timestamp;
use jiff::tz::TimeZone;
use rustix::process::{Signal, geteuid};

use crate::TENT_MARK;
use crate::camp::{Camp, Camps, Failure, KeptAgreement, StopWaits};
use crate::helper::Waits;
use crate::kernel::{self, Action};
use crate::list::Text;
use crate::refusal::Refusal;
use commands::{Command, CommandLine, FOR_TENTS};
use output::Output;

/// What a cell shows when it has no value.
const NO_VALUE: &str = "-";

/// What a cell shows when its value is not known.
const UNKNOWN: &str = "unknown";

/// The full name of the commit that this program was built from, which is empty when that is not known.
const COMMIT: &str = env!("TENTER_COMMIT");

/// The full paths of the programs that tenter consists of, where they are to lie. One can be missing.
pub struct OwnPrograms {
    /// The program that a user starts, and that is the camp daemon too.
    pub tenter: PathBuf,
    /// The program that makes the tents, which is `tenter` itself in a release.
    pub maker: PathBuf,
    /// The program that carries the network traffic of the tents.
    pub proxy: PathBuf,
}

impl OwnPrograms {
    /// Returns the paths of those that are there.
    fn found(&self) -> Vec<&PathBuf> {
        let Self {
            tenter,
            maker,
            proxy,
        } = self;
        let all = [tenter, maker, proxy].into_iter();
        all.filter(|path| path.is_absolute() && path.exists())
            .collect()
    }
}

/// What the commands know of the machine and the user. No option, variable or file changes it.
pub struct Machine {
    /// The number of the user who runs tenter.
    pub user_number: u32,
    /// Where the user's camps are marked.
    pub runtime_folder: PathBuf,
    /// A path that exists in every tent, and not outside.
    pub tent_mark: PathBuf,
    /// Holds a file with the name of each user whose processes live on when they log out.
    pub linger_folder: PathBuf,
    pub programs: OwnPrograms,
    /// What goes before all other arguments when `tenter` is started again at the end of a tent.
    pub own_arguments: Vec<OsString>,
    /// What goes before all other arguments when the program that carries the network traffic is tried.
    pub proxy_arguments: Vec<OsString>,
    /// How long that program gets to answer and to end.
    pub proxy_waits: Waits,
    /// How long the tents and the daemon of a camp get to end.
    pub stop_waits: StopWaits,
}

impl Machine {
    /// Returns the machine that this process runs on, with the user who started it.
    pub fn real() -> Self {
        let user_number = geteuid().as_raw();
        let own = env::current_exe().unwrap_or_default();
        Self {
            user_number,
            runtime_folder: format!("/run/user/{user_number}/tenter").into(),
            tent_mark: TENT_MARK.into(),
            linger_folder: "/var/lib/systemd/linger".into(),
            programs: OwnPrograms {
                proxy: own.with_file_name("tenter-proxy"),
                maker: own.clone(),
                tenter: own,
            },
            own_arguments: Vec::new(),
            proxy_arguments: Vec::new(),
            proxy_waits: Waits {
                answer: Duration::from_secs(20),
                end: Duration::from_secs(8),
            },
            stop_waits: StopWaits {
                asked: Duration::from_secs(10),
                killed: Duration::from_secs(10),
            },
        }
    }

    /// Refuses a user and a place that tenter does not run for, and a machine that does not hold the full path
    /// of the file of `tenter`.
    fn check(&self) -> Result<(), Refusal> {
        if self.user_number == 0 {
            return Err(Refusal::new(
                "tenter does not run as root: run it as your own user",
            ));
        }
        if self.is_tent()? {
            return Err(Refusal::new(
                "this is a tent, and here only tenter ask and tenter outside work, of all of tenter's commands",
            ));
        }
        if !self.programs.tenter.is_absolute() {
            return Err(Refusal::new("tenter cannot tell where its own file lies"));
        }
        Ok(())
    }

    /// Reports whether this process runs in a tent.
    fn is_tent(&self) -> Result<bool, Refusal> {
        match fs::symlink_metadata(&self.tent_mark) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(false),
            found => found.map(|_| true).map_err(|error| {
                Refusal::because("tenter cannot tell whether this is a tent", error)
            }),
        }
    }
}

/// Does what the command line asks for, and gives the exit code of the process.
/// It does not return when this process becomes the program that makes a tent.
/// The command line does not hold the name of the program.
/// Where tenter may not run, only a help, the version or a script is printed, and all else is refused for that reason.
/// In a tent, its agent can also ask for a change of the policy and have a command run outside, and nowhere else.
/// A mistake in the line of such a command is told there.
pub fn run(line: &[OsString], machine: &Machine) -> Result<ExitCode, Refusal> {
    // A reader that has seen enough, such as head, then ends this process without a message.
    kernel::set_action(Signal::PIPE, &Action::DEFAULT)
        .map_err(|error| Refusal::because("a signal cannot be set", error))?;
    let checked = machine.check();
    let name = OsString::from("tenter");
    let command = match CommandLine::try_parse_from(iter::once(&name).chain(line)) {
        Ok(asked) => asked.command,
        Err(text) if !text.use_stderr() => {
            if let Some(refusal) = mistake::mistaken_option(line) {
                return Err(told(line, machine, checked, refusal)?);
            }
            print(&text.to_string())?;
            return Ok(ExitCode::SUCCESS);
        }
        Err(mistake) => {
            let refusal = mistake::refusal_of(mistake);
            return Err(told(line, machine, checked, refusal)?);
        }
    };
    let camps = Camps {
        folder: machine.runtime_folder.clone(),
    };
    match command {
        Command::Help { names } => match help::asked_for(&names) {
            Ok(text) => print(&text)?,
            Err(wrong) => return Err(checked.err().unwrap_or(wrong)),
        },
        Command::Completion { script } => print(&completion::script(&script))?,
        Command::Init { folder } => {
            checked?;
            init::init(folder.as_deref())?;
        }
        Command::Add { packs } => {
            checked?;
            add::add(&camps, &packs)?;
        }
        Command::Up { folder, yes } => {
            checked?;
            let folder = folder.as_deref().map(Path::as_os_str);
            return up::up(&camps, machine, folder, yes);
        }
        Command::Run {
            write,
            left_out,
            label,
            program,
        } => {
            checked?;
            let asked = match program.as_slice() {
                [program, arguments @ ..] if !program.is_empty() => run::Asked {
                    program,
                    arguments,
                    only_write: write.iter().map(|folder| folder.as_os_str()).collect(),
                    without: each_once(&left_out.packs),
                    label: label.as_deref(),
                },
                _ => {
                    return Err(Refusal::new("name a program, as in tenter run bash"));
                }
            };
            match run::run(&camps, machine, &asked)? {}
        }
        Command::Learn { program } => {
            checked?;
            return match program.as_slice() {
                [program, arguments @ ..] if !program.is_empty() => {
                    learn::learn(&camps, machine, program, arguments)
                }
                _ => Err(Refusal::new("name a program, as in tenter learn cargo")),
            };
        }
        Command::List => {
            checked?;
            list::list(&camps)?;
        }
        Command::Camps { json } => {
            checked?;
            camps::camps(&camps, json)?;
        }
        Command::Show { path, left_out } => {
            checked?;
            let path = path.as_deref().map(Path::as_os_str);
            show::show(&camps, machine, path, each_once(&left_out.packs))?;
        }
        Command::Log { refused } => {
            checked?;
            let found = current_camp(&camps, ": tenter up starts one")?;
            if refused {
                refused::show(&found)?;
            } else {
                requests::show(&found)?;
            }
        }
        Command::Ask { proposal } => propose::propose(machine, &proposal)?,
        Command::Outside { words } => return outside::outside(machine, &words),
        Command::Approve { number } => {
            checked?;
            return approve::approve(&camps, machine, number.as_deref());
        }
        Command::Down { yes } => {
            checked?;
            down::down(&camps, machine.stop_waits, yes)?;
        }
    }
    Ok(ExitCode::SUCCESS)
}

/// Returns what to tell about a line that is not written right: the refusal of the line itself in a tent,
/// when the line begins with a command for tents, and elsewhere first why tenter may not run, if it may not.
fn told(
    line: &[OsString],
    machine: &Machine,
    checked: Result<(), Refusal>,
    of_line: Refusal,
) -> Result<Refusal, Refusal> {
    let is_for_tents = line
        .first()
        .is_some_and(|word| FOR_TENTS.iter().any(|name| word == name));
    if is_for_tents && machine.is_tent()? {
        return Ok(of_line);
    }
    Ok(checked.err().unwrap_or(of_line))
}

/// Returns the names in their order, each once.
fn each_once(given: &[OsString]) -> Vec<Text> {
    let mut names: Vec<Text> = Vec::new();
    for name in given {
        let name = Text::new(name.as_bytes().to_vec()).expect("no argument holds a zero byte");
        if !names.contains(&name) {
            names.push(name);
        }
    }
    names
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

/// Returns the looked-up path of the current folder.
fn looked_up_folder() -> Result<PathBuf, Refusal> {
    env::current_dir().map_err(|error| Refusal::because("the current folder is not known", error))
}

/// Returns the camp that covers the current folder. The advice ends the refusal when none does.
fn current_camp(camps: &Camps, advice: &str) -> Result<Camp, Refusal> {
    let folder = looked_up_folder()?;
    let found = camps.find(&folder).map_err(|failure| unread(&failure))?;
    found.ok_or_else(|| no_camp(&folder, advice))
}

/// Returns the refusal for a folder that no camp covers. The advice ends it.
fn no_camp(folder: &Path, advice: &str) -> Refusal {
    let folder = output::readable(folder.as_os_str().as_bytes());
    Refusal::new(format!("no camp covers {folder}{advice}"))
}

/// Returns what is kept over a reboot for the camp of the `_tenter` folder, which must be looked up.
fn kept_agreement(tenter_folder: &Path) -> Result<KeptAgreement, Refusal> {
    let home = PathBuf::from(env::var_os("HOME").unwrap_or_default());
    if !home.is_absolute() {
        return Err(Refusal::new("HOME must hold a full path"));
    }
    Ok(KeptAgreement::of(tenter_folder, &home))
}

/// Returns the refusal for the camp of the `_tenter` folder, which is stopping.
fn refuse_stopping(tenter_folder: &[u8]) -> Refusal {
    let folder = output::readable(tenter_folder);
    Refusal::new(format!(
        "the camp of {folder} is stopping: run tenter down to finish that, and then tenter up"
    ))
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

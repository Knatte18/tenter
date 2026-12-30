//! The command line of `tenter`: the one table of its commands, the reading of what a user wrote, the help,
//! the scripts for completion, and what each command does.

mod approve;
mod arguments;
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
mod list;
mod missing_folders;
mod one_path;
mod output;
mod outside;
mod outside_programs;
mod propose;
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
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

use jiff::Timestamp;
use jiff::tz::TimeZone;
use rustix::process::{Signal, geteuid};

use crate::TENT_MARK;
use crate::camp::{Camp, Camps, Failure, KeptAgreement, StopWaits};
use crate::helper::Waits;
use crate::kernel::{self, Action};
use crate::list::Text;
use crate::refusal::Refusal;
use arguments::Asked;
use commands::Does;
use output::Output;

/// What a cell shows when it has no value.
const NO_VALUE: &str = "-";

/// What a cell shows when its value is not known.
const UNKNOWN: &str = "unknown";

/// The line that says which version this is.
const VERSION_LINE: &str = concat!("tenter ", env!("TENTER_VERSION"), "\n");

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
    let asked = match Asked::read(line) {
        Ok(asked) => asked,
        Err(wrong) if wrong.command.does.is_for_tents() && machine.is_tent()? => {
            return Err(wrong.refusal);
        }
        Err(wrong) => return Err(checked.err().unwrap_or(wrong.refusal)),
    };
    let camps = Camps {
        folder: machine.runtime_folder.clone(),
    };
    match asked.command().does {
        _ if asked.wants_help => print(&help::text(&asked.path))?,
        _ if asked.wants_version() => print(VERSION_LINE)?,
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
        Does::Up => {
            checked?;
            let folder = asked.arguments.first().map(OsString::as_os_str);
            return up::up(&camps, machine, folder, asked.is_on("yes"));
        }
        Does::Run => {
            checked?;
            let [program, arguments @ ..] = asked.arguments.as_slice() else {
                unreachable!("a line that names no program is refused");
            };
            let asked = run::Asked {
                program,
                arguments,
                only_write: asked.values_for("write"),
                without: left_out(&asked),
                label: asked.values_for("label").pop(),
            };
            match run::run(&camps, machine, &asked)? {}
        }
        Does::List => {
            checked?;
            list::list(&camps)?;
        }
        Does::Camps => {
            checked?;
            camps::camps(&camps, asked.is_on("json"))?;
        }
        Does::Show => {
            checked?;
            let path = asked.arguments.first().map(OsString::as_os_str);
            show::show(&camps, machine, path, left_out(&asked))?;
        }
        Does::Log => {
            checked?;
            let found = current_camp(&camps, ": tenter up starts one")?;
            if asked.is_on("refused") {
                refused::show(&found)?;
            } else {
                requests::show(&found)?;
            }
        }
        Does::Ask => propose::propose(machine, &asked.arguments)?,
        Does::Outside => return outside::outside(machine, &asked.arguments),
        Does::Approve => {
            checked?;
            let number = asked.arguments.first().map(OsString::as_os_str);
            return approve::approve(&camps, machine, number);
        }
        Does::Down => {
            checked?;
            down::down(&camps, machine.stop_waits, asked.is_on("yes"))?;
        }
        Does::Group => unreachable!("a line that names no command of a group is refused"),
    }
    Ok(ExitCode::SUCCESS)
}

/// Returns the names given with `--without`, each once.
fn left_out(asked: &Asked) -> Vec<Text> {
    let mut names: Vec<Text> = Vec::new();
    for name in asked.values_for("without") {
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

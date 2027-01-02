//! Gathers what a tent is started with: the question for its finished list, the programs outside that make it,
//! the user and the settings of git.

use std::env;
use std::ffi::OsStr;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::{Path, PathBuf};
use std::time::Duration;

use rustix::process::getgid;

use super::explaining::explanation;
use super::output::{readable, warn};
use super::{Machine, user};
use crate::decide::{ListQuestion, ReadList, Unread, read_list};
use crate::doors::git_door::doorman::your_settings::Reader;
use crate::finished::{List, MemoryLimit, Position};
use crate::list::{ForTent, FullPath, GitOfTent, IGNORE_FILE, Text, User, hides_own_place};
use crate::look_up::{find_program, full_folders, look_up};
use crate::refusal::Refusal;
use crate::tent::group::WAY_ROUND_LIMIT;

/// The name that git is listed and found by.
const GIT_NAME: &str = "git";

/// How long git may take to read the user's settings.
const LONGEST_READING: Duration = Duration::from_secs(5);

/// The programs in `PATH` that tenter starts outside the tents. One is missing when no folder there has it.
pub struct Outside {
    bwrap: Option<PathBuf>,
    git: Option<PathBuf>,
    /// It counts only for a policy that limits the memory of its tents.
    systemd_run: Option<PathBuf>,
}

/// The programs that make a tent, with each that every tent needs.
pub struct Makers {
    pub bwrap: FullPath,
    /// The real git, which a machine can lack.
    pub git: Option<PathBuf>,
    /// What sets a limit on the memory of a tent, which a machine can lack.
    pub systemd_run: Option<FullPath>,
}

impl Outside {
    /// Looks the programs up.
    pub fn find() -> Self {
        let search_path = full_folders(env::var_os("PATH").unwrap_or_default().as_bytes());
        let find = |name| find_program(&search_path, OsStr::new(name));
        Self {
            bwrap: find("bwrap"),
            git: find(GIT_NAME),
            systemd_run: find("systemd-run"),
        }
    }

    /// Returns the path of what sets a limit on the memory of a tent, when it was found.
    fn systemd_run(&self) -> Result<Option<FullPath>, Refusal> {
        let path = self.systemd_run.as_ref();
        path.map(|path| full_path(path.as_os_str().as_bytes().to_vec()))
            .transpose()
    }

    /// Returns what makes a tent, and refuses when `bwrap` or the program that carries the network traffic is missing.
    pub fn check(self, machine: &Machine) -> Result<Makers, Refusal> {
        let systemd_run = self.systemd_run()?;
        let bwrap = self.bwrap.ok_or_else(|| {
            Refusal::new(
                "tenter makes tents with bwrap, and no folder in PATH has it: install the package bubblewrap",
            )
        })?;
        check_proxy(&machine.programs.proxy)?;
        Ok(Makers {
            bwrap: full_path(bwrap.into_os_string().into_vec())?,
            git: self.git,
            systemd_run,
        })
    }
}

/// Refuses when the program that carries the network traffic of the tents does not lie at the path.
fn check_proxy(path: &Path) -> Result<(), Refusal> {
    let shown = readable(path.as_os_str().as_bytes());
    match fs::metadata(path) {
        Err(error) if error.kind() == ErrorKind::NotFound => Err(Refusal::new(format!(
            "tenter carries the network traffic of tents with {shown}, and there is no such file: \
             install it from the same version as tenter"
        ))),
        found => found
            .map(drop)
            .map_err(|error| Refusal::because(&shown, error)),
    }
}

/// Returns the question for the finished list of a tent that starts in the folder, with no `--write` and no `--without`.
/// The three folders must be looked up. The list has no false key, and a pack without a copy is read all the same.
pub fn list_question(
    machine: &Machine,
    outside: &Outside,
    tenter_folder: &[u8],
    project_folder: &[u8],
    start_folder: &[u8],
) -> Result<ListQuestion, Refusal> {
    // Without one of them the list is the same, and tenter up says which is missing.
    let own = machine.programs.found();
    let own_programs = own
        .into_iter()
        .chain([&outside.bwrap, &outside.git].into_iter().flatten());
    Ok(ListQuestion {
        tenter_folder: full_path(tenter_folder.to_vec())?,
        project_folder: full_path(project_folder.to_vec())?,
        start_folder: full_path(start_folder.to_vec())?,
        runtime_folder: full_path(machine.runtime_folder.as_os_str().as_bytes().to_vec())?,
        user: user::name_of(machine.user_number)?,
        only_write: None,
        without: Vec::new(),
        own_programs: own_programs
            .map(|path| full_path(path.as_os_str().as_bytes().to_vec()))
            .collect::<Result<_, _>>()?,
        systemd_run: outside.systemd_run()?,
        false_key: None,
        with_uncopied: true,
        looser: None,
    })
}

/// Returns what the policy and its packs give for the question, with the variables of this process.
pub fn list_for(question: &ListQuestion) -> Result<ReadList, Unread> {
    read_list(question, &|name| {
        env::var_os(name).map(OsStringExt::into_vec)
    })
}

/// Returns what a tent with the finished list is made from, but for its program and its way out.
/// The list must have been checked with the programs that make the tent. `policy` is the full path of the policy.
pub fn tent_from(
    machine: &Machine,
    makers: &Makers,
    finished: List,
    policy: &Path,
) -> Result<ForTent, Refusal> {
    let home = env::var_os("HOME").unwrap_or_default().into_vec();
    let home = Text::new(home)
        .filter(|home| home.as_bytes().starts_with(b"/"))
        .ok_or_else(|| Refusal::new("HOME must hold a full path"))?;
    let systemd_run = finished
        .memory
        .as_ref()
        .map(|limit| limiter_for(makers, limit))
        .transpose()?;
    let git = git_of(makers, &finished, &home)?;
    Ok(ForTent {
        bwrap: makers.bwrap.clone(),
        systemd_run,
        user: User {
            name: user::name_of(machine.user_number)?,
            number: machine.user_number,
            group: getgid().as_raw(),
            home,
        },
        explanation: explanation(&finished, policy),
        git,
        finished,
    })
}

/// Returns what sets the limit on the memory of a tent, and refuses when the machine lacks it.
fn limiter_for(makers: &Makers, limit: &MemoryLimit) -> Result<FullPath, Refusal> {
    makers.systemd_run.clone().ok_or_else(|| {
        let reason = format!(
            "tenter limits the memory of a tent with systemd-run, and no folder in PATH has it: {WAY_ROUND_LIMIT}"
        );
        refuse_at(limit.decider.as_ref(), reason.as_bytes())
    })
}

/// Returns what a tent with the finished list has of git, and nothing when the list has no program of that name.
fn git_of(makers: &Makers, finished: &List, home: &Text) -> Result<Option<GitOfTent>, Refusal> {
    let mut programs = finished.programs.iter();
    let Some(listed) = programs.find(|one| one.name.as_bytes() == GIT_NAME.as_bytes()) else {
        return Ok(None);
    };
    let path = listed.path.as_path();
    let found = look_up(path).map_err(|error| {
        let path = readable(path.as_os_str().as_bytes());
        Refusal::because(&path, error)
    })?;
    let git = makers.git.as_deref();
    let (settings, ignored) =
        git.map_or_else(Default::default, |git| your_settings(git, home, finished));
    Ok(Some(GitOfTent {
        path: full_path(found.path)?,
        settings,
        ignored,
    }))
}

/// Returns the content of a file of settings with the user's own name and address for commits,
/// which also names the tent's ignore file, and the content of that ignore file.
/// The ignore file holds the lines of the user's own, and hides tenter's closed folders.
/// Both are as they count in the folder that the list starts in.
/// When not all can be read, the user is told, and what can be read is returned.
/// The first is empty, and there is no ignore file, when git could not look for the settings at all.
fn your_settings(git: &Path, home: &Text, finished: &List) -> (Vec<u8>, Option<Vec<u8>>) {
    let variables: Vec<(Vec<u8>, Vec<u8>)> = env::vars_os()
        .map(|(name, value)| (name.into_vec(), value.into_vec()))
        .collect();
    let reader = Reader {
        git,
        home: Path::new(OsStr::from_bytes(home.as_bytes())),
        variables: &variables,
        limit: LONGEST_READING,
    };
    let folder = finished.start_folder.as_path();
    let warn_of_lacking = |reason: &[u8]| {
        let start =
            b"the tent's /etc/gitconfig may lack your name and address, and lacks your ignore file: ";
        warn(&[start.as_slice(), reason].concat());
    };
    let yours = match reader.read(folder) {
        Ok(yours) => yours,
        Err(reason) => {
            warn_of_lacking(&reason);
            return (Vec::new(), None);
        }
    };
    let ignored = if let Some(reason) = &yours.unread {
        warn_of_lacking(reason);
        None
    } else {
        reader
            .read_ignore_file(folder, finished)
            .unwrap_or_else(|reason| {
                let start = b"git in the tent does not use your ignore file: ";
                warn(&[start.as_slice(), &reason].concat());
                None
            })
    };
    let mut content = yours.as_file();
    content.extend(format!("[core]\n\texcludesFile = {IGNORE_FILE}\n").into_bytes());
    (
        content,
        Some(with_records_ignored(ignored.unwrap_or_default())),
    )
}

/// Returns the content of an ignore file with a last line that hides every folder where tenter keeps its records.
fn with_records_ignored(mut ignored: Vec<u8>) -> Vec<u8> {
    if !ignored.is_empty() && !ignored.ends_with(b"\n") {
        ignored.push(b'\n');
    }
    // Git warns about a folder that it cannot open, unless it need not look there.
    ignored.extend_from_slice(b".tenter/\n");
    ignored
}

/// Returns the bytes as a path from the top folder, and refuses others.
pub fn full_path(bytes: Vec<u8>) -> Result<FullPath, Refusal> {
    let shown = readable(&bytes);
    FullPath::new(bytes).ok_or_else(|| Refusal::new(format!("{shown} is not a full path")))
}

/// Refuses a list that opens what each tent has of its own, with words that are not yet safe to print.
pub fn check_own_places(list: &List) -> Result<(), Vec<u8>> {
    let hiding = list
        .places
        .iter()
        .find(|place| place.kind.is_readable() && hides_own_place(&place.path));
    let Some(place) = hiding else {
        return Ok(());
    };
    let words = [
        &decider_text(place.decider.as_ref()),
        b": the line opens ".as_slice(),
        place.path.as_bytes(),
        b", where each tent has files of its own: open only what you need in it",
    ];
    Err(words.concat())
}

/// Returns the refusal with the reason after the line at the position, or after the file alone when the line is unknown.
/// A rule of tenter's own gives the reason alone. The reason can hold any bytes.
pub fn refuse_at(position: Option<&Position>, reason: &[u8]) -> Refusal {
    let place = match position {
        None => Vec::new(),
        Some(Position { file, line: 0 }) => [file.as_bytes(), b": "].concat(),
        Some(_) => [&decider_text(position), b": ".as_slice()].concat(),
    };
    Refusal::new(readable(&[&place, reason].concat()))
}

/// Returns the line at the position, or tenter itself for a rule of its own.
pub fn decider_text(position: Option<&Position>) -> Vec<u8> {
    match position {
        Some(position) => {
            let line = format!(":{}", position.line);
            [position.file.as_bytes(), line.as_bytes()].concat()
        }
        None => b"tenter's own rule".to_vec(),
    }
}

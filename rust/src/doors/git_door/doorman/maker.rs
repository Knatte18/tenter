//! Has the program that makes tents make the git rooms. Each room is a process of its own,
//! and has a folder through which the doorman and that process tell each other about it.

use std::fs::{self, DirBuilder, File};
use std::io::{self, ErrorKind, Read, Write};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt};
use std::os::unix::process::ExitStatusExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};
use std::time::Duration;

use rustix::fs::{FlockOperation, flock};
use rustix::process::{Pid, Signal};

use super::notes::Broken;
use super::{ROOMS_FOLDER, read_list};
use crate::doors::door::waiting::{Running, how_it_ended};
use crate::ending::{Outcome, advice_for_machine, read_outcome};
use crate::faults::failure;
use crate::finished::List;
use crate::list::{ForRoom, FullPath};
use crate::look_up::{as_path, look_up};
use crate::refusal::Refusal;
use crate::{escape, first, kernel, make};

/// How long what the kernel kills with the program that makes a room gets to end, before it counts as left.
const LONGEST_ENDING_WITH_MAKER: Duration = Duration::from_secs(1);

/// The exit code of a program that `KILL` ended.
const EXIT_KILLED: u8 = 128 + 9;

/// What the agent can do when a file may have been changed at a bad moment.
const ADVICE_WHEN_CHANGED: &str =
    "something may have changed a file while the git room was made, so run the command again";

/// What the agent can do when a room ended before git did the command, as when the kernel killed it.
pub(super) const ADVICE_WHEN_ENDED: &str =
    "the command was not carried out, so run the command again";

/// The program that makes the rooms of a command.
pub struct Maker {
    /// The looked-up path of the program.
    path: PathBuf,
    /// The camp's folder.
    camp_folder: PathBuf,
}

/// The folder of one room, which is removed when this is dropped.
pub(super) struct Folder {
    /// Empty when the folder is to stay.
    path: PathBuf,
}

/// How a room went in which git was started.
pub(super) struct Went {
    pub code: u8,
    /// Whether a part of what git wrote is lost.
    pub is_output_lost: bool,
}

impl Maker {
    /// Returns what makes the rooms for a command from a tent with the finished list, in its JSON form.
    /// `program` is the path of the program that makes them, and `camp_folder` the looked-up folder of the camp.
    /// It refuses a program that an agent could replace, by what the list opens.
    /// The words of a refusal hold the bytes of paths as they are, so it is not safe to print.
    pub fn for_tent(program: &Path, list: &[u8], camp_folder: &Path) -> Result<Self, Vec<u8>> {
        Self::of(program, &read_list(list)?, camp_folder)
    }

    /// Does what `for_tent` does, with a list that is read already.
    pub(crate) fn of(program: &Path, list: &List, camp_folder: &Path) -> Result<Self, Vec<u8>> {
        let given = program.as_os_str().as_bytes();
        if list.widest.is_empty() {
            let start: &[u8] = b"another version of tenter started this tent, \
                and did not note whether an agent can replace ";
            let end: &[u8] = b", which makes the git rooms: start the tent again";
            return Err([start, given, end].concat());
        }
        let found = look_up(program).map_err(|error| failure("look up", program, error))?;
        let links = found.links.iter().map(|link| link.path.as_slice());
        for way in [found.path.as_slice()].into_iter().chain(links) {
            let Some(opened) = list.open_for_writing(way) else {
                continue;
            };
            let (file, line) = opened.decider.as_ref().map_or((&b""[..], 0), |position| {
                (position.file.as_bytes(), position.line)
            });
            let at_line = format!(":{line}: the line opens ");
            let parts: [&[u8]; 7] = [
                file,
                at_line.as_bytes(),
                opened.path.as_bytes(),
                b" for writing, and an agent could then replace ",
                given,
                b", which makes the git rooms: someone outside the tent ",
                b"must run tenter up from a tenter that no agent can write beside",
            ];
            return Err(parts.concat());
        }
        Ok(Self {
            path: as_path(&found.path).to_path_buf(),
            camp_folder: camp_folder.to_path_buf(),
        })
    }

    /// Returns the camp's folder.
    pub(super) fn camp_folder(&self) -> &Path {
        &self.camp_folder
    }

    /// Makes the folder for one room.
    pub(super) fn new_folder(&self) -> Result<Folder, Vec<u8>> {
        let rooms = self.camp_folder.join(ROOMS_FOLDER);
        match DirBuilder::new().mode(0o700).create(&rooms) {
            Err(error) if error.kind() != ErrorKind::AlreadyExists => {
                return Err(failure("make", &rooms, error));
            }
            _ => {}
        }
        let name = random_name().map_err(|error| failure("name a folder in", &rooms, error))?;
        let path = rooms.join(name);
        DirBuilder::new()
            .mode(0o700)
            .create(&path)
            .map_err(|error| failure("make", &path, error))?;
        Ok(Folder { path })
    }

    /// Starts the program that makes the room of the list, which holds the lock of the folder until it ends.
    /// It gets `files` open under the numbers that they have here, and they are closed in this process.
    /// The kernel kills it when the thread that calls this has ended, so that thread must stay until the room is over.
    pub(super) fn start(
        &self,
        folder: &Folder,
        list: ForRoom,
        mut files: Vec<OwnedFd>,
        [input, output, errors]: [Stdio; 3],
    ) -> Result<Running, Vec<u8>> {
        let inside = |name: &str| {
            let path = folder.path.join(name).into_os_string();
            FullPath::new(path.into_encoded_bytes())
                .expect("the camp's folder is looked up, so the path is full")
        };
        let list_file = folder.path.join("handed-list");
        let content = list.written(&inside("outcome"), &inside("first-process"));
        File::options()
            .create_new(true)
            .write(true)
            .mode(0o600)
            .open(&list_file)
            .and_then(|mut file| file.write_all(&content))
            .map_err(|error| could_not_run(&failure("write", &list_file, error)))?;
        let lock_file = folder.path.join("lock");
        let lock = take_lock(&lock_file)
            .map_err(|error| could_not_run(&failure("lock", &lock_file, error)))?;
        files.push(lock);
        let mut command = Command::new(&self.path);
        command
            .arg(make::WORD)
            .arg(&list_file)
            .env_clear()
            .stdin(input)
            .stdout(output)
            .stderr(errors);
        kernel::start_with_files(command, &files, || Ok(()))
            .and_then(Running::new)
            .map(Running::follow_started)
            .map_err(|error| could_not_run(&self.not_started(error)))
    }

    /// Returns the words for a program that could not be started, with what the user can do when it is missing.
    fn not_started(&self, error: io::Error) -> Vec<u8> {
        if error.kind() != ErrorKind::NotFound {
            return failure("start", &self.path, error);
        }
        let parts: [&[u8]; 3] = [
            b"tenter makes the git rooms with ",
            self.path.as_os_str().as_bytes(),
            b", and there is no such file: \
              someone outside the tent must install it from the same version as tenter",
        ];
        parts.concat()
    }
}

impl Folder {
    /// Returns the path of the folder.
    pub fn path(&self) -> &Path {
        &self.path
    }

    /// Reports whether the room may have been made whole. Until then, no program was started in it.
    pub fn may_have_room(&self) -> bool {
        // This file is written before a program is started.
        let first = fs::symlink_metadata(self.path.join("first-process"));
        !first.is_err_and(|error| error.kind() == ErrorKind::NotFound)
    }

    /// Returns the words for the user when `ended` shows that the program that makes the room was killed
    /// before the room was made, and a process of it is left or may be. The words are safe to print.
    /// `program` is that program, which must be gone.
    pub fn words_if_maker_was_killed(
        &self,
        program: &Running,
        ended: ExitStatus,
    ) -> Option<Vec<u8>> {
        let was_killed = ended.signal() == Some(Signal::KILL.as_raw());
        if !was_killed || self.may_have_room() {
            return None;
        }
        let left = program.left_of_started(LONGEST_ENDING_WITH_MAKER);
        if left.as_ref().is_some_and(Vec::is_empty) {
            return None;
        }
        let what = "the program that made a git room was killed before it was made";
        Some(words_for_left_bwrap(what, &left.unwrap_or_default()))
    }

    /// Removes the folder with all that is in it. One that is gone already is no error.
    pub fn remove(mut self) -> Result<(), Vec<u8>> {
        let path = std::mem::take(&mut self.path);
        match fs::remove_dir_all(&path) {
            Err(error) if error.kind() != ErrorKind::NotFound => {
                Err(failure("remove", &path, error))
            }
            _ => Ok(()),
        }
    }

    /// Leaves the folder where it is.
    pub fn keep(mut self) {
        self.path = PathBuf::new();
    }
}

impl Drop for Folder {
    fn drop(&mut self) {
        if !self.path.as_os_str().is_empty() {
            // This is the way out after an error that is told already.
            let _ = fs::remove_dir_all(&self.path);
        }
    }
}

/// Returns the words for the user when the processes in `left` are left of a room, since `what` happened.
/// Without any, they tell how to know a `bwrap` that may be left from those of the live tents.
pub(super) fn words_for_left_bwrap(what: &str, left: &[Pid]) -> Vec<u8> {
    let numbers: Vec<String> = left.iter().map(Pid::to_string).collect();
    let advice = match numbers.as_slice() {
        [] => format!(
            "a bwrap of it may be left: look at ps -ewwo pid,ppid,args for a bwrap whose arguments hold {}, \
             as only those of tenter do, and whose parent runs neither tenter nor bwrap, as that of each live tent \
             does, and end it with kill -KILL",
            first::WORD
        ),
        [number] => format!("process {number} of it is left: end it with kill -KILL {number}"),
        numbers => {
            let (listed, all) = (numbers.join(", "), numbers.join(" "));
            format!("processes {listed} of it are left: end them with kill -KILL {all}")
        }
    };
    format!("{what}, and {advice}").into_bytes()
}

/// Returns how the room of the folder went, once the program that made it has ended.
/// The error says why git was never started there.
/// `said` is what the program wrote as errors, and `ended` is how it ended.
pub(super) fn how_it_went(
    folder: &Folder,
    said: &[u8],
    ended: Option<ExitStatus>,
) -> Result<Went, Broken> {
    let outcome_file = folder.path.join("outcome");
    let error = match read_outcome(&outcome_file) {
        Ok(Ok(outcome)) => {
            return Ok(match outcome {
                Outcome::Ended {
                    code, lost_output, ..
                } => Went {
                    code,
                    is_output_lost: lost_output.is_some(),
                },
                Outcome::Made => Went {
                    code: 0,
                    is_output_lost: false,
                },
            });
        }
        Ok(Err(refusal)) => return Err(why_not_started(&refusal)),
        Err(error) => error,
    };
    // Git may then have done something.
    if folder.may_have_room() {
        return Ok(Went {
            code: EXIT_KILLED,
            is_output_lost: false,
        });
    }
    let text = said.trim_ascii();
    let text = text.strip_prefix(b"tenter: error: ").unwrap_or(text);
    let reason = if was_replaced() {
        // The new program can ask for more than is needed, such as installing both files again.
        b"tenter was replaced since the camp was started: someone outside the tent must run tenter up"
            .to_vec()
    } else if !text.is_empty() {
        text.to_vec()
    } else if let Some(how) = ended.and_then(how_it_ended) {
        how.into_bytes()
    } else {
        failure("open", &outcome_file, error)
    };
    Err(could_not_run(&reason).into())
}

/// Returns why git was never started in a room that was refused,
/// with what can be done when `bwrap` could not make it or it ended too early.
fn why_not_started(refusal: &Refusal) -> Broken {
    // The words of a refusal are safe to print, and a caller makes these safe once more.
    let words = |told: &str| could_not_run(&escape::original(told));
    match refusal {
        Refusal::Bwrap { said } => {
            let advice = advice_for_machine(said).unwrap_or(ADVICE_WHEN_CHANGED);
            Broken::NoRoom(words(&format!("{refusal}: {advice}")))
        }
        Refusal::EndedEarly { .. } => {
            Broken::BeforeGit(words(&format!("{refusal}: {ADVICE_WHEN_ENDED}")))
        }
        _ => Broken::BeforeGit(words(&refusal.to_string())),
    }
}

/// Returns the words for a git that was not run for the reason given.
pub(super) fn could_not_run(reason: &[u8]) -> Vec<u8> {
    [b"the git doorman could not run git: ", reason].concat()
}

/// Reports whether the file that this process runs from is no longer the one at its name.
fn was_replaced() -> bool {
    let own = Path::new("/proc/self/exe");
    let (Ok(name), Ok(running)) = (fs::read_link(own), fs::metadata(own)) else {
        return false;
    };
    !fs::metadata(name)
        .is_ok_and(|named| (named.dev(), named.ino()) == (running.dev(), running.ino()))
}

/// Returns a name that no one can guess.
pub(super) fn random_name() -> io::Result<String> {
    let mut bytes = [0; 16];
    File::open("/dev/urandom")?.read_exact(&mut bytes)?;
    Ok(bytes.iter().map(|byte| format!("{byte:02x}")).collect())
}

/// Makes the file at the path and locks it for one. The lock lasts while any copy of the file is open.
fn take_lock(path: &Path) -> io::Result<OwnedFd> {
    let file = File::options()
        .create(true)
        .truncate(false)
        .write(true)
        .mode(0o600)
        .open(path)?;
    flock(&file, FlockOperation::NonBlockingLockExclusive)?;
    Ok(file.into())
}

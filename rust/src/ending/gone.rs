//! Does what is left when a tent is gone: tells the user what they must know about it, and removes its record.

use std::ffi::{OsStr, c_int};
use std::fs;
use std::io;
use std::os::unix::net::UnixStream;
use std::path::Path;
use std::process::ExitCode;
use std::str::FromStr;
use std::thread;

use rustix::io::Errno;
use signal_hook::low_level::signal_name;

use super::{
    MetLimit, Outcome, advice_for_machine, advice_on_low_limit, read_outcome, warn_of_lost_output,
};
use crate::camp::{Camps, Failure, OwnTent};
use crate::finished::{List, MemoryLimit, size_text};
use crate::messages::warn;
use crate::refusal::Refusal;
use crate::stay::Signals;

/// The first argument that has this program do what is left when a tent is gone.
/// The tent's folder, the number of the open lock on its record and the exit code follow it.
pub const WORD: &str = "end-of-the-tent";

/// The file in a tent's folder that tells how the tent went.
pub const OUTCOME_FILE: &str = "outcome";

/// The file in a tent's folder with its finished list.
const LIST_FILE: &str = "list";

/// Returns why the tent of the list did not have the program with the name, and what to write in the policy in the
/// `_tenter` folder to open it, in words that are safe to print.
/// The names before the folder are those of the packs that the tent was started without.
type Absence = fn(&List, &[u8], &[Vec<u8>], &Path) -> String;

/// What the finished list of a tent that is gone is searched for, as the disk is now.
pub struct Searches {
    /// Returns what the user must know about the protected names, and the links that lead out, that were made
    /// in the tent. A text can hold any bytes.
    pub made_names: fn(&List) -> Vec<Vec<u8>>,
    pub absence: Absence,
}

/// Does what is left when the tent that has the folder is gone, and returns the exit code of the whole run,
/// which is the one given.
/// It changes nothing when `lock` is not the number of an open file that holds the lock of that tent.
/// Nothing else in this process may own that file.
pub fn end(
    camps: &Camps,
    folder: &Path,
    lock: &OsStr,
    code: &OsStr,
    searches: &Searches,
) -> Result<ExitCode, Refusal> {
    let code: u8 =
        number(code).ok_or_else(|| Refusal::new("the exit code must be a number below 256"))?;
    let Some(lock) = number(lock) else {
        return Ok(code.into());
    };
    let own = match camps.take_over(folder, lock) {
        Ok(own) => own,
        Err(failure) => {
            warn_of_lost_record(folder, &failure);
            return Ok(code.into());
        }
    };
    let refusal = tell(&own, searches);
    if let Err(failure) = own.remove(camps) {
        let start = b"the record of the tent cannot be removed: ";
        warn(&[start.as_slice(), &failure.text()].concat());
    }
    if let Some(refusal) = refusal {
        refusal.print();
    }
    Ok(code.into())
}

/// Returns the number that the argument holds, and nothing when it holds none of the type.
fn number<Number: FromStr>(argument: &OsStr) -> Option<Number> {
    argument.to_str()?.parse().ok()
}

/// Tells the user that the record in the folder could not be taken over for the reason given, and what to look for.
fn warn_of_lost_record(folder: &Path, failure: &Failure) {
    let is_gone =
        fs::symlink_metadata(folder).is_err_and(|error| error.kind() == io::ErrorKind::NotFound);
    let reason = if is_gone {
        "the record of the tent is gone"
    } else {
        let start = b"the record of the tent stays as it is: ";
        warn(&[start.as_slice(), &failure.text()].concat());
        "the record of the tent cannot be used"
    };
    warn(look_yourself(reason).as_bytes());
}

/// Returns the words for a user who must look for new names and links themselves, for the reason given.
fn look_yourself(reason: &str) -> String {
    format!(
        "tenter cannot look for new protected names and links, since {reason}: \
         look yourself for new names such as .git, and for links, where the tent could write"
    )
}

/// Tells the user what they must know about the tent, but for the reason why no program was started.
/// It returns that reason, with what the user can do.
fn tell(own: &OwnTent, searches: &Searches) -> Option<Refusal> {
    // From here on, no signal keeps the record from being removed.
    let signals = Signals::catch();
    let folder = own.folder();
    let went = match read_outcome(&folder.join(OUTCOME_FILE)) {
        Ok(went) => went,
        Err(error) => {
            warn(format!("tenter does not know how the tent went: {error}").as_bytes());
            return None;
        }
    };
    if let Ok(Outcome::Ended {
        lost_output: Some(error),
        ..
    }) = &went
    {
        warn_of_lost_output(error);
    }
    let list = match read_list(&folder.join(LIST_FILE)) {
        Ok(list) => list,
        Err(reason) => {
            let words = if went.is_ok() {
                look_yourself(&reason)
            } else {
                format!("tenter cannot say what to do about the error below, since {reason}")
            };
            warn(words.as_bytes());
            return went.err();
        }
    };
    let refusal = match went {
        Err(refusal) => refusal,
        Ok(outcome) => {
            if let Outcome::Ended {
                met_limit: Some(met),
                ..
            } = outcome
                && let Some(limit) = &list.memory
            {
                warn(&words_on_limit(limit, &met));
            }
            tell_made_names(list, signals, searches);
            return None;
        }
    };
    Some(match advice(&refusal, list, own, signals, searches) {
        Some(advice) => Refusal::new(format!("{refusal}: {advice}")),
        None => refusal,
    })
}

/// Returns what the user must know about a tent that met the limit on its memory, and what to change.
fn words_on_limit(limit: &MemoryLimit, met: &MetLimit) -> Vec<u8> {
    let size = size_text(limit.bytes());
    let line = limit_line(limit);
    let ended = match met.ended {
        None => {
            let start = format!(
                "the tent was gone before tenter could read whether it met its limit of {size} of memory ("
            );
            return [start.as_bytes(), &line, b")"].concat();
        }
        Some(1) => "1 program in it was ended".to_owned(),
        Some(count) => format!("{count} programs in it were ended"),
    };
    match met.of_starter {
        None => {
            let start = format!(
                "the tent met its limit of {size} of memory, and {ended}: to give it more, raise the line memory ("
            );
            [start.as_bytes(), &line, b")"].concat()
        }
        Some(lower) => {
            let start = format!(
                "the tent met the limit of {} of memory that tenter run itself was started with, and {ended}: \
                 to give it more, start tenter run where it may use more, since the {size} of the line memory (",
                size_text(lower)
            );
            [start.as_bytes(), &line, b") are not reached"].concat()
        }
    }
}

/// Returns the line that sets the limit, as `file:line`.
pub(super) fn limit_line(limit: &MemoryLimit) -> Vec<u8> {
    let position = limit.decider.as_ref();
    position.map_or_else(Vec::new, |position| {
        let line = format!(":{}", position.line);
        [position.file.as_bytes(), line.as_bytes()].concat()
    })
}

/// Returns the finished list that the file holds, or why there is none.
fn read_list(file: &Path) -> Result<List, String> {
    let content =
        fs::read(file).map_err(|error| format!("the list of the tent cannot be read: {error}"))?;
    List::read(&content).map_err(|reason| format!("the list of the tent{}", reason.words()))
}

/// Names the protected names, and the links that lead out, that came into being while the tent of the list was live.
fn tell_made_names(list: List, signals: io::Result<Signals>, searches: &Searches) {
    let made_names = searches.made_names;
    match search(signals, move || made_names(&list)) {
        Ok(texts) => texts.iter().for_each(|text| warn(text)),
        Err(Unfinished::Signal(number)) => {
            let start = "the search for new protected names and links was cut off by a signal";
            warn(format!("{start}: {}", name_of(number)).as_bytes());
        }
        Err(Unfinished::Failed(error)) => {
            warn(
                format!("tenter cannot look for new protected names and links: {error}").as_bytes(),
            );
        }
    }
}

/// Returns why the tent of the list refused, or what the user can do about it, when more is known than the refusal says.
/// The words are safe to print.
fn advice(
    refusal: &Refusal,
    list: List,
    own: &OwnTent,
    signals: io::Result<Signals>,
    searches: &Searches,
) -> Option<String> {
    if let Some(limit) = &list.memory
        && let Some(advice) = advice_on_low_limit(refusal, limit)
    {
        return Some(advice);
    }
    let known = match refusal {
        Refusal::NotFound { name } => {
            let (absence, name) = (searches.absence, name.clone());
            let left_out = own.packs_left_out();
            let tenter_folder = own.tenter_folder();
            let work = move || absence(&list, &name, &left_out, &tenter_folder);
            let reason = match search(signals, work) {
                Ok(why) => return Some(why),
                Err(Unfinished::Signal(number)) => {
                    format!("a signal came first: {}", name_of(number))
                }
                Err(Unfinished::Failed(error)) => error.to_string(),
            };
            return Some(format!("tenter cannot say why: {reason}"));
        }
        Refusal::NotStarted { number, .. } if *number == Errno::NOENT.raw_os_error() => {
            "the tent does not open it, or lacks the program that its first line names"
        }
        Refusal::Bwrap { said } => advice_for_machine(said).unwrap_or(ADVICE_WHEN_CHANGED),
        Refusal::Misplaced { .. } => ADVICE_WHEN_CHANGED,
        _ => return None,
    };
    Some(known.to_owned())
}

/// What the user can do when a folder may have been changed at a bad moment.
const ADVICE_WHEN_CHANGED: &str = "something may have changed a folder while the tent was made, \
    so run the command again. If something did, an empty file or folder, or a link, can have been left on the real disk, \
    in any place you can write. When a second run gives the same answer, \
    run tenter up, which tries whether this machine can make tents";

/// Why a search has no result.
enum Unfinished {
    /// The signal with this number came first.
    Signal(c_int),
    Failed(io::Error),
}

impl From<io::Error> for Unfinished {
    fn from(error: io::Error) -> Self {
        Self::Failed(error)
    }
}

/// Does the work and returns its result, unless one of the signals that would end a program comes first.
/// The work then goes on until this process ends.
fn search<Found: Send + 'static>(
    signals: io::Result<Signals>,
    work: impl FnOnce() -> Found + Send + 'static,
) -> Result<Found, Unfinished> {
    let mut signals = signals?;
    let (held_while_working, ends) = UnixStream::pair()?;
    let worker = thread::Builder::new().spawn(move || {
        let _held = held_while_working;
        work()
    })?;
    if let Some(number) = signals.wait_or_end(&ends)? {
        return Err(Unfinished::Signal(number));
    }
    let found = worker.join();
    found.map_err(|_| io::Error::other("the search failed").into())
}

/// Returns the name of the signal with the number.
fn name_of(signal: c_int) -> &'static str {
    signal_name(signal).unwrap_or("one without a name")
}

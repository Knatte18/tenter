//! Renews a login file by the command under `renew`, in a process that lives on when the one that asked for it ends.
//! It also starts such a process, and decides when a file is renewed.
//!
//! The process holds the lock on the file until everything that the command started has ended.
//! What it answers holds no part of a login.

mod asked;
mod choose;
mod command;
mod file;
pub mod timing;

use std::ffi::{OsStr, OsString};
use std::io::{self, Write};
use std::os::unix::ffi::OsStrExt;
use std::path::Path;
use std::process::{Command, ExitCode};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use rustix::process::{getpid, set_child_subreaper};
use serde::{Deserialize, Serialize};

use crate::camp::{Camps, LiveTent, read_agreement};
use crate::decide::renewal::{Writer, check_program, clean_path};
use crate::finished::{List, Login};
use crate::list::{Bytes, Text, nullable};
use crate::refusal::Refusal;
use crate::{kernel, limit};
pub(crate) use asked::have_renewed;
use choose::{Choice, choose};
pub use file::{LoginFile, Unusable};
use timing::Key;

/// The first argument that asks for a login file to be renewed.
/// The folder of the camp follows it, then the looked-up path of the file,
/// and then what leads to the end of the key in the file, with one name for each level.
pub const WORD: &str = "renew-a-login";

/// How long before the end of its key a file is renewed.
const RENEW_BEFORE: Duration = Duration::from_mins(3);

/// How long a renew command may take. Time in which the machine sleeps does not count.
pub struct Limits {
    /// When the command and what it started are asked to end.
    pub asked_after: Duration,
    /// How long after that they are killed.
    pub killed_after: Duration,
}

/// How a renewal went, as it is written.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Answer {
    /// What went wrong. The file can be renewed all the same.
    #[serde(deserialize_with = "nullable")]
    fault: Option<Bytes>,
}

/// A login file to renew, for the live tents of one camp.
struct Job<'a> {
    /// The full path of the camp's folder in the runtime folder.
    camp_folder: &'a Path,
    file: &'a OsStr,
    expires: &'a [OsString],
}

/// Renews the login file, unless that is done already, and writes how it went on output.
/// The arguments are those that follow the word for it, and this process must do nothing else.
pub fn renew(
    camp_folder: &OsStr,
    file: &OsStr,
    expires: &[OsString],
    limits: &Limits,
) -> Result<ExitCode, Refusal> {
    // The command must get neither the file that this process runs from nor any other.
    kernel::keep_open_files()
        .map_err(|error| Refusal::because("the open files cannot be marked", error))?;
    let job = Job {
        camp_folder: Path::new(camp_folder),
        file,
        expires,
    };
    let answer = Answer {
        fault: job.renew(limits).err().map(Bytes::from),
    };
    let mut output = io::stdout().lock();
    // Whoever asked can have ended, and then nobody is left to tell.
    let _ = serde_json::to_writer(&mut output, &answer)
        .map_err(io::Error::from)
        .and_then(|()| output.flush());
    Ok(ExitCode::SUCCESS)
}

impl Job<'_> {
    /// Renews the file, unless that is done already. The error says what went wrong.
    fn renew(&self, limits: &Limits) -> Result<(), Vec<u8>> {
        limit::turn_off_core_dumps().map_err(|error| {
            self.not_renewed(format!("core dumps cannot be turned off: {error}").as_bytes())
        })?;
        // What the command leaves behind becomes a child of this process, also when it has a session of its own.
        set_child_subreaper(Some(getpid())).map_err(|error| {
            self.not_renewed(format!("its processes cannot be kept track of: {error}").as_bytes())
        })?;
        // A camp's folder lies in the runtime folder.
        let camps = Camps {
            folder: self.camp_folder.parent().unwrap_or(self.camp_folder).into(),
        };
        let _lock = camps
            .lock_login(self.file)
            .map_err(|failure| self.not_renewed(&failure.text()))?;
        let before = match self.end_of_key() {
            Err(Unusable::Missing) => {
                return Err(self.not_renewed(Unusable::Missing.to_string().as_bytes()));
            }
            // An earlier run of the command can have broken the file, and the next can put it right.
            Err(_) => None,
            Ok(end) => end,
        };
        let least = now() + RENEW_BEFORE.as_nanos() as i128;
        if before.is_some_and(|end| end > least) {
            return Ok(());
        }
        let tents = camps
            .live_tents()
            .map_err(|failure| self.not_renewed(&failure.text()))?;
        let tents = with_lists(&tents).map_err(|reason| self.not_renewed(&reason))?;
        let settled = read_agreement(self.camp_folder)
            .map_err(|failure| self.not_renewed(&failure.text()))?;
        let choice = choose(self, &tents, &settled.logins);
        let old = text_of_old(&choice);
        let Some((login, list)) = choice.newest else {
            if choice.old.is_empty() {
                // The last tent that uses the file has ended.
                return Ok(());
            }
            let reason = [b"no live tent has the settled login", old.as_slice()].concat();
            return Err(self.not_renewed(&reason));
        };
        let writers: Vec<Writer> = tents
            .iter()
            .map(|(tent, list)| Writer {
                tent: Some(tent.description.as_slice()),
                list,
            })
            .collect();
        self.run_command(login, list, &writers, &camps, limits, before)
            .map_err(|fault| fault.text(self, &old))
    }

    /// Runs the renew command of the login, which the tent with the list has, and looks at whether it helped.
    /// `before` is when the key ended before that, and nothing when the file did not tell it or could not be read.
    fn run_command(
        &self,
        login: &Login,
        list: &List,
        writers: &[Writer],
        camps: &Camps,
        limits: &Limits,
        before: Option<i128>,
    ) -> Result<(), Fault> {
        let renew = login.renew.as_deref().unwrap_or_default();
        let outside_path = list.outside_path.as_bytes();
        let program = check_program(&renew[0], outside_path, writers, "renew a login")
            .map_err(|unfit| Fault::NotRun(unfit.into_reason()))?;
        let (path, taken_out) = clean_path(outside_path, writers);
        let as_text = |text: &'_ Text| OsStr::from_bytes(text.as_bytes()).to_owned();
        let mut command = Command::new(&program);
        command
            .args(renew[1..].iter().map(as_text))
            .env_clear()
            .envs(login.renew_environment.iter().map(|one| one.as_pair()))
            .env("HOME", as_text(&list.home))
            .env("PATH", OsStr::from_bytes(&path));
        let faults = command::run_to_end(command, &camps.folder, limits);
        let left = faults.not_removed.map(|error| {
            format!("the folder of the renew command could not be removed: {error}").into_bytes()
        });
        if let Some(error) = faults.not_started {
            let program = program.as_os_str().as_bytes();
            let end = format!(" cannot be started: {error}");
            let mut reason = [program, end.as_bytes()].concat();
            if let Some(left) = left {
                reason.extend(b"; ");
                reason.extend(left);
            }
            return Err(Fault::NotRun(reason));
        }
        let now = now();
        let after = self.end_of_key().ok().flatten();
        if after.is_some_and(|after| after > now && before.is_none_or(|before| after > before)) {
            return left.map_or(Ok(()), |left| Err(Fault::OnlyLeft(left)));
        }
        Err(Fault::NoLaterEnd { taken_out, left })
    }

    /// Returns when the key in the file ends, in nanoseconds since 1970, and nothing when the file does not tell it.
    /// The error says why the file cannot be read.
    fn end_of_key(&self) -> Result<Option<i128>, Unusable> {
        LoginFile::read(Path::new(self.file)).map(|file| file.end(self.expires))
    }

    /// Reports whether the login is renewed in the file, and has the end of its key at the same place there.
    fn is_for(&self, login: &Login) -> bool {
        let expires = login.expires.as_deref().unwrap_or_default();
        login.renew.is_some()
            && login.file.as_bytes() == self.file.as_bytes()
            && expires
                .iter()
                .map(Text::as_bytes)
                .eq(self.expires.iter().map(|name| name.as_bytes()))
    }

    /// Returns the text that the file is not renewed for the reason given.
    fn not_renewed(&self, reason: &[u8]) -> Vec<u8> {
        not_renewed(self.file, reason)
    }
}

/// Returns the text that the login file is not renewed for the reason given.
fn not_renewed(file: &OsStr, reason: &[u8]) -> Vec<u8> {
    [
        b"the login file ",
        file.as_bytes(),
        b" is not renewed: ",
        reason,
    ]
    .concat()
}

/// Returns the state that the key in the login file has now.
/// `expires` leads to the end of the key, with one name for each level.
pub(crate) fn look_at(file: &OsStr, expires: &[OsString]) -> Key {
    match LoginFile::read(Path::new(file)) {
        Ok(read) => Key::at(now(), read.end(expires)),
        Err(Unusable::Missing) => Key::Missing,
        Err(_) => Key::Unreadable,
    }
}

/// What went wrong once a tent was chosen.
enum Fault {
    /// The command never ran, for this reason.
    NotRun(Vec<u8>),
    /// The command ran, and the file did not get a later end.
    NoLaterEnd {
        /// The folders that the command did not get in its `PATH`, each with the reason.
        taken_out: Vec<Vec<u8>>,
        left: Option<Vec<u8>>,
    },
    /// The file was renewed, and this says what is left of the command.
    OnlyLeft(Vec<u8>),
}

impl Fault {
    /// Returns the text for the user about the file of the job. `old` ends it, when that is about the login.
    fn text(self, job: &Job, old: &[u8]) -> Vec<u8> {
        match self {
            Self::NotRun(reason) => job.not_renewed(&[&reason, old].concat()),
            Self::OnlyLeft(left) => left,
            Self::NoLaterEnd { taken_out, left } => {
                let file = job.file.as_bytes();
                let end = b" did not get a later end from its renew command";
                let mut text = [b"the login file ".as_slice(), file, end].concat();
                if !taken_out.is_empty() {
                    text.extend(b"; these folders were taken out of its PATH: ");
                    text.extend(taken_out.join(&b"; "[..]));
                }
                if let Some(left) = left {
                    text.extend(b"; ");
                    text.extend(left);
                }
                text.extend(old);
                text
            }
        }
    }
}

/// Returns each tent with its list. The error names one that does not say where its agent can write.
fn with_lists(tents: &[LiveTent]) -> Result<Vec<(&LiveTent, &List)>, Vec<u8>> {
    let mut listed = Vec::new();
    for tent in tents {
        let Some(list) = tent.list.as_ref().filter(|list| !list.widest.is_empty()) else {
            let reason = b", does not say where its agent can write, so nothing is renewed until you start it again";
            return Err([tent.description.as_slice(), reason].concat());
        };
        listed.push((tent, list));
    }
    Ok(listed)
}

/// Returns the end of a text that names the tents with an old login, which is empty when there are none.
fn text_of_old(choice: &Choice) -> Vec<u8> {
    if choice.old.is_empty() {
        return Vec::new();
    }
    let named = choice.old.join(&b"; "[..]);
    [
        b"; these tents have an old login for it, which is not renewed: ",
        named.as_slice(),
    ]
    .concat()
}

/// Returns the time now, in nanoseconds since the start of 1970.
fn now() -> i128 {
    // A clock that is set to a time before 1970 lets every key count as one that has not ended.
    let since = SystemTime::now().duration_since(UNIX_EPOCH);
    since.unwrap_or_default().as_nanos() as i128
}

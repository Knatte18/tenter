//! Holds a camp as its daemon, and the live tents that the daemon serves, so that the end of each is noticed.

use std::ffi::{OsStr, OsString};
use std::fs::{self, File};
use std::io::{self, ErrorKind};
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::path::{Path, PathBuf};
use std::sync::Arc;

use jiff::Timestamp;
use rustix::fs::OFlags;
use rustix::process::getpid;
use serde::{Deserialize, Serialize};

use super::process::{HeldProcess, start_time};
use super::records::{LIST_FILE, Tent, replace_file};
use super::{Camps, Failure, Lock, TENTS_FOLDER, folders_in, is_live};
use crate::finished::List;
use crate::list::Object;

/// A process that a camp has in the background, and has only one of.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum CampProcess {
    /// Every camp has it.
    Daemon,
    /// Runs commands outside the tents. Only a camp whose policy or packs list such commands has it.
    Door,
}

impl CampProcess {
    /// Returns what the user knows the process by.
    pub fn name(self) -> &'static str {
        match self {
            Self::Daemon => "the camp daemon",
            Self::Door => "the door process",
        }
    }

    /// Returns the name of the file in a camp's folder that is locked for as long as the camp has the process.
    pub(super) fn lock_file(self) -> &'static str {
        match self {
            Self::Daemon => "program.lock",
            Self::Door => "door.lock",
        }
    }

    /// Returns the name of the file in a camp's folder that says which process it is.
    fn record_file(self) -> &'static str {
        match self {
            Self::Daemon => "program.json",
            Self::Door => "door.json",
        }
    }
}

/// The only form of the file that says which process it is.
const PROCESS_VERSION: u32 = 1;

// A daemon of an older version is known by these three, so they must stay as they are.

/// What stands between the path of a list that cannot be read and the error.
const UNREAD_FILE: &str = " cannot be read: ";

/// What stands after the folder of a tent whose record cannot be read at all.
const UNREAD_RECORD: &str = " holds the record of a tent, which cannot be read";

/// What stands after the folder of a tent whose record has another form.
const OTHER_FORM: &str = " holds a tent that was made by another version of tenter";

/// The folder in a tent's folder for the sockets that lead out of the tent.
pub(super) const SOCKETS_FOLDER: &str = "sockets";

/// The record of a process of a camp in its file.
#[derive(PartialEq, Eq, Serialize, Deserialize)]
pub(crate) struct ProcessRecord {
    version: u32,
    pub process_id: i32,
    /// In the kernel's clock ticks since the machine started.
    pub process_start: u64,
}

/// A camp that has this process as one of its own, until this is dropped.
/// A program that is started with the lock holds the camp too, until it ends.
pub(crate) struct HeldCamp {
    path: PathBuf,
    /// Stays open, so that no new folder can get its number on the disk.
    folder: File,
    lock: Lock,
}

impl HeldCamp {
    /// Makes this process the one that is given, of the camp whose folder is at the path.
    pub fn hold(path: &Path, process: CampProcess) -> Result<Self, Failure> {
        let flags = OFlags::DIRECTORY | OFlags::NOFOLLOW;
        let folder = File::options()
            .read(true)
            .custom_flags(flags.bits().cast_signed())
            .open(path)
            .map_err(Failure::at(path))?;
        let lock_file = path.join(process.lock_file());
        let lock = Lock::try_take(&lock_file)
            .map_err(Failure::at(&lock_file))?
            .ok_or_else(|| {
                let name = process.name();
                Failure::about(path, format!(": {name} runs already"))
            })?;
        let file = path.join(process.record_file());
        write_record(&file).map_err(Failure::at(&file))?;
        Ok(Self {
            path: path.to_path_buf(),
            folder,
            lock,
        })
    }

    /// Returns the open lock, for a program that is to hold it too.
    pub fn lock(&self) -> BorrowedFd<'_> {
        self.lock.as_fd()
    }

    /// Returns what happened to the camp's folder, and nothing when it is still at its path.
    pub fn why_gone(&self) -> io::Result<Option<Vec<u8>>> {
        let path = self.path.as_os_str().as_bytes();
        let opened = self.folder.metadata()?;
        let named = match fs::symlink_metadata(&self.path) {
            Err(error) if error.kind() == ErrorKind::NotFound => {
                return Ok(Some([b"its folder ", path, b" is gone"].concat()));
            }
            named => named?,
        };
        let is_same = (opened.dev(), opened.ino()) == (named.dev(), named.ino());
        Ok((!is_same).then(|| [b"another folder has taken the place of ", path].concat()))
    }
}

/// Writes in the file that it is about this process. A reader finds a whole file or the one before it.
fn write_record(file: &Path) -> io::Result<()> {
    let own = getpid();
    let record = ProcessRecord {
        version: PROCESS_VERSION,
        process_id: own.as_raw_nonzero().get(),
        process_start: start_time(own)?,
    };
    replace_file(file, &record)
}

/// Returns when the last such process of the camp with the folder given was started, and nothing when that is not known.
pub(crate) fn started_at(camp_folder: &Path, process: CampProcess) -> Option<Timestamp> {
    // The process writes the file as it starts, and nobody changes it later.
    let written = fs::metadata(camp_folder.join(process.record_file())).ok()?;
    written.modified().ok()?.try_into().ok()
}

/// Returns which one was the last such process of the camp with the folder given, and nothing when it has had none.
/// The process may have ended.
pub(crate) fn read_process(
    camp_folder: &Path,
    process: CampProcess,
) -> Result<Option<ProcessRecord>, Failure> {
    let file = camp_folder.join(process.record_file());
    let content = match fs::read(&file) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(None),
        read => read.map_err(Failure::at(&file))?,
    };
    let Object(record): Object<ProcessRecord> = serde_json::from_slice(&content)
        .map_err(|error| Failure::about(&file, format!(" cannot be read: {error}")))?;
    if record.version != PROCESS_VERSION {
        let words = " was written by another version of tenter: stop that camp with that version";
        return Err(Failure::about(&file, words));
    }
    Ok(Some(record))
}

/// A live tent, whose maker is held so that its end is noticed.
pub(crate) struct HeldTent {
    /// The name that the tent has in its camp.
    pub name: OsString,
    pub list: List,
    /// The folder for the sockets that lead out of the tent.
    pub socket_folder: PathBuf,
    pub bwrap: PathBuf,
    /// Empty when the machine has no git.
    pub git: PathBuf,
    /// The folders given with `--write`, looked up, and none when nothing was narrowed.
    pub only_write: Vec<PathBuf>,
    /// The label that the user gave, and empty without one.
    pub label: OsString,
    /// The process that made the tent, and ends with it.
    pub maker: Arc<HeldProcess>,
}

impl Camps {
    /// Holds the live tent with the name in the camp whose folder is given.
    pub(crate) fn hold_tent(&self, camp_folder: &Path, name: &OsStr) -> Result<HeldTent, Failure> {
        let _lock = self.lock_that_is_there()?;
        hold_tent(&camp_folder.join(TENTS_FOLDER).join(name))
    }

    /// Holds each live tent of the camp whose folder is given, and leaves out those whose records have another form.
    /// Beside them it returns why some cannot be held.
    pub(crate) fn hold_tents(
        &self,
        camp_folder: &Path,
    ) -> Result<(Vec<HeldTent>, Vec<Failure>), Failure> {
        let _lock = self.lock_that_is_there()?;
        let mut live = Vec::new();
        for folder in folders_in(&camp_folder.join(TENTS_FOLDER))? {
            if is_live(&folder)? && !read_tent(&folder)?.has_other_form {
                live.push(folder);
            }
        }
        let mut tents = Vec::new();
        let mut failures = Vec::new();
        for folder in live {
            match hold_tent(&folder) {
                Ok(tent) => tents.push(tent),
                Err(failure) => failures.push(failure),
            }
        }
        Ok((tents, failures))
    }

    /// Takes the lock on all camps, in a runtime folder that must be there.
    pub(super) fn lock_that_is_there(&self) -> Result<Lock, Failure> {
        self.lock()?
            .ok_or_else(|| Failure::about(&self.folder, " is gone"))
    }
}

/// Reads the record of the tent with the folder given.
pub(super) fn read_tent(folder: &Path) -> Result<Tent, Failure> {
    Tent::read(folder).ok_or_else(|| Failure::about(folder, UNREAD_RECORD))
}

/// Reports whether a daemon that gives the reason, of this version or an older one,
/// cannot read what is written about the tent with the name.
pub(crate) fn is_unread_tent(reason: &[u8], name: &OsStr) -> bool {
    let reason = String::from_utf8_lossy(reason);
    let name = name.to_string_lossy();
    [
        format!("/{name}/{LIST_FILE}{UNREAD_FILE}"),
        format!("/{name}{UNREAD_RECORD}"),
        format!("/{name}{OTHER_FORM}"),
    ]
    .iter()
    .any(|words| reason.contains(words))
}

/// Holds the live tent that has the folder given. The caller must hold the lock on all camps.
fn hold_tent(folder: &Path) -> Result<HeldTent, Failure> {
    let record = read_tent(folder)?;
    if record.has_other_form {
        return Err(Failure::about(folder, OTHER_FORM));
    }
    let file = folder.join(LIST_FILE);
    let content = fs::read(&file).map_err(Failure::at(&file))?;
    let Object(list) = serde_json::from_slice(&content)
        .map_err(|error| Failure::about(&file, format!("{UNREAD_FILE}{error}")))?;
    let maker = HeldProcess::hold(record.process_id).map_err(Failure::at(folder))?;
    // Another process can have got the number before it was held, but then the lock is free.
    let is_live = is_live(folder)?;
    let maker = maker
        .filter(|_| is_live)
        .ok_or_else(|| Failure::about(folder, " holds a tent that has ended"))?;
    let path = |bytes: &[u8]| PathBuf::from(OsStr::from_bytes(bytes));
    Ok(HeldTent {
        name: folder.file_name().unwrap_or_default().to_owned(),
        list,
        socket_folder: folder.join(SOCKETS_FOLDER),
        bwrap: path(record.bwrap()),
        git: path(record.git()),
        only_write: record.only_write().map(path).collect(),
        label: path(record.label()).into_os_string(),
        maker: Arc::new(maker),
    })
}

//! Reads what is written about the camps of one user and their live tents, and takes the locks that go with it.
//! It starts a camp and marks it while it gets a new daemon or a new door process,
//! notes what the daemon was started from, stops a camp with its tents and its daemon,
//! records a tent that is to be made, and removes the record of one that is gone.
//!
//! `docs/design/camp.md` says where it all lies.
//! It also knows a process that is written down from another one that has got its number,
//! keeps a copy of what the last tent of a camp was made from,
//! and keeps what the user has settled while there is no camp.

mod added;
mod basis;
mod held;
mod kept;
mod last;
mod listed;
mod lock;
pub mod process;
mod project;
mod records;
mod replace;
mod stop;
mod taken;

use std::ffi::OsStr;
use std::fs::{self, DirEntry};
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use crate::finished::{Agreement, List, read_settled};
use crate::sha256;
pub use added::NotAdded;
pub use basis::Basis;
pub use held::CampProcess;
pub(crate) use held::{HeldCamp, HeldTent, is_unread_tent, read_process, started_at};
pub(crate) use kept::KeptAgreement;
pub use last::{Files, read_last, replace_last};
pub use listed::{Camp, CampTent, ListedCamp, State};
pub use lock::Lock;
use lock::is_locked;
pub(crate) use lock::wait_until_free;
pub use project::{lock_records, records_folder};
pub use records::NewTent;
use records::{CAMP_FILE, CampRecord, LIST_FILE, Tent, read_camp, read_object};
pub(crate) use records::{FIRST_PROCESS_FILE, read_first_process};
pub use replace::{NotStarted, Replacement, TriedTent};
pub use stop::StopWaits;
pub use taken::OwnTent;

/// The name of a file that is only there to be locked.
const LOCK_FILE: &str = "lock";

/// The name of the folder in a camp's folder that holds a folder for each tent.
const TENTS_FOLDER: &str = "tents";

/// The file in a camp's folder with what the user has settled.
const LOGINS_FILE: &str = "logins";

/// The runtime folder, where the camps of one user are marked.
pub struct Camps {
    pub folder: PathBuf,
}

/// A tent whose maker lives, with what is known about it.
pub struct LiveTent {
    /// The full path of the tent's own folder.
    folder: PathBuf,
    /// The full path of the folder of the camp that the tent belongs to.
    pub camp_folder: PathBuf,
    /// When the tent was asked for, in seconds since 1970, and 0 when that is unknown.
    pub started: i64,
    /// When the tent's first process started, in the kernel's clock ticks, and 0 when that is unknown.
    pub first_process_start: u64,
    /// There is none when another version of tenter made the tent, and when the record or the list cannot be read.
    pub list: Option<List>,
    /// The words that tell the user which tent of its camp is meant.
    pub name: Vec<u8>,
    /// The words that tell the user which tent of which camp is meant.
    pub description: Vec<u8>,
}

/// Why something about the camps cannot be read or locked.
#[derive(Debug)]
pub struct Failure {
    path: PathBuf,
    /// What stands after the path.
    words: String,
}

impl Failure {
    /// Returns what makes a failure of an error about the path.
    fn at(path: &Path) -> impl FnOnce(io::Error) -> Self {
        let path = path.to_path_buf();
        move |error| Self {
            path,
            words: format!(": {error}"),
        }
    }

    /// Returns the failure that puts the words after the path.
    fn about(path: &Path, words: impl Into<String>) -> Self {
        Self {
            path: path.to_path_buf(),
            words: words.into(),
        }
    }

    /// Returns the path and the reason in words. A path need not be valid text.
    pub fn text(&self) -> Vec<u8> {
        [self.path.as_os_str().as_bytes(), self.words.as_bytes()].concat()
    }
}

impl Camps {
    /// Waits until nobody else holds the lock for the login file at the path given, and takes it.
    /// All camps of the user share it.
    pub fn lock_login(&self, file: &OsStr) -> Result<Lock, Failure> {
        let name = format!("login-{}", sha256::hexadecimal(file.as_bytes()));
        let path = self.folder.join(name);
        Lock::wait_for(&path).map_err(Failure::at(&path))
    }

    /// Reports whether the `_tenter` folder, which must be looked up, has a camp, in whatever state it is.
    pub fn has_camp(&self, tenter_folder: &Path) -> Result<bool, Failure> {
        let lock = self.lock()?;
        Ok(lock.is_some() && is_camp(&self.folder_of(tenter_folder))?)
    }

    /// Returns the live tents of every camp.
    pub fn live_tents(&self) -> Result<Vec<LiveTent>, Failure> {
        let Some(_lock) = self.lock()? else {
            return Ok(Vec::new());
        };
        self.live_tents_under_lock()
    }

    /// Returns the live tents of every camp. The caller must hold the lock on all camps.
    fn live_tents_under_lock(&self) -> Result<Vec<LiveTent>, Failure> {
        let mut live = Vec::new();
        for camp_folder in self.camp_folders()? {
            add_live_tents(&camp_folder, &mut live)?;
        }
        Ok(live)
    }

    /// Waits for the one lock on what is written about all camps, and takes it.
    /// There is none when the runtime folder is missing, and then there is no camp.
    fn lock(&self) -> Result<Option<Lock>, Failure> {
        let path = self.folder.join(LOCK_FILE);
        match Lock::wait_for(&path) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
            locked => locked.map(Some).map_err(Failure::at(&path)),
        }
    }

    /// Returns the folder of every camp, sorted. The caller must hold the lock on all camps.
    fn camp_folders(&self) -> Result<Vec<PathBuf>, Failure> {
        let mut folders = Vec::new();
        for folder in folders_in(&self.folder)? {
            if is_camp(&folder)? {
                folders.push(folder);
            }
        }
        Ok(folders)
    }
}

/// Reports whether the folder is that of a camp. A command that was killed can leave one without a record, which is none.
fn is_camp(folder: &Path) -> Result<bool, Failure> {
    let record = folder.join(CAMP_FILE);
    match fs::symlink_metadata(&record) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(false),
        found => found.map(|_| true).map_err(Failure::at(&record)),
    }
}

/// Returns the whole record of the camp with the folder given, and nothing when that is no camp.
/// The caller must hold the lock on all camps.
fn record_of(camp_folder: &Path) -> Result<Option<CampRecord>, Failure> {
    if !is_camp(camp_folder)? {
        return Ok(None);
    }
    let (record, failure) = read_camp(camp_folder);
    failure.map_or(Ok(Some(record)), Err)
}

/// Returns what is settled for the camp with the folder given, which is empty where nothing was.
pub fn read_agreement(camp_folder: &Path) -> Result<Agreement, Failure> {
    let path = camp_folder.join(LOGINS_FILE);
    let content = match fs::read(&path) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(Agreement::default()),
        read => read.map_err(Failure::at(&path))?,
    };
    read_settled(&content).map_err(|reason| Failure::about(&path, reason.words()))
}

/// Adds the live tents of the camp with the folder given. The caller must hold the lock on all camps.
fn add_live_tents(camp_folder: &Path, live: &mut Vec<LiveTent>) -> Result<(), Failure> {
    // A camp whose record does not tell its name is named by its folder.
    let (record, _) = read_camp(camp_folder);
    let camp = if record.tenter_folder.is_empty() {
        camp_folder.as_os_str().as_bytes()
    } else {
        &record.tenter_folder
    };
    for folder in folders_in(&camp_folder.join(TENTS_FOLDER))? {
        if !is_live(&folder)? {
            continue;
        }
        let tent = Tent::read(&folder);
        let named = tent.as_ref().map_or_else(
            || {
                let folder = folder.as_os_str().as_bytes();
                [b"a tent, whose record in ", folder, b" cannot be read"].concat()
            },
            Tent::describe,
        );
        let is_known = tent.as_ref().is_some_and(|tent| !tent.has_other_form);
        let list = is_known.then(|| fs::read(folder.join(LIST_FILE)).ok());
        live.push(LiveTent {
            camp_folder: camp_folder.to_path_buf(),
            started: tent.as_ref().map_or(0, Tent::started),
            first_process_start: tent.as_ref().map_or(0, |tent| tent.first_process_start),
            list: list.flatten().and_then(|content| read_object(&content)),
            description: [&named, b", in the camp of ".as_slice(), camp].concat(),
            name: named,
            folder,
        });
    }
    Ok(())
}

/// Reports whether the maker of the tent with the folder given lives.
fn is_live(folder: &Path) -> Result<bool, Failure> {
    let lock = folder.join(LOCK_FILE);
    is_locked(&lock).map_err(Failure::at(&lock))
}

/// Returns the paths of the folders that lie in the folder, sorted, and none when that is missing.
fn folders_in(folder: &Path) -> Result<Vec<PathBuf>, Failure> {
    let entries = match fs::read_dir(folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(Vec::new()),
        listed => listed.and_then(Iterator::collect::<io::Result<Vec<DirEntry>>>),
    };
    let mut folders = Vec::new();
    for entry in entries.map_err(Failure::at(folder))? {
        let path = entry.path();
        if entry.file_type().map_err(Failure::at(&path))?.is_dir() {
            folders.push(path);
        }
    }
    folders.sort();
    Ok(folders)
}

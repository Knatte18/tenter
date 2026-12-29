//! Reads what is written about the camps of one user and their live tents, and takes the locks that go with it.
//!
//! `docs/design/camp.md` says where it all lies.
//! It also knows a process that is written down from another one that has got its number.

mod lock;
pub mod process;
mod records;

use std::ffi::OsStr;
use std::fs::{self, DirEntry};
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use crate::finished::{List, WrittenLogin, read_settled};
use crate::sha256;
pub use lock::Lock;
use lock::is_locked;
use records::{CAMP_FILE, Tent, read_object, tenter_folder_of};

/// The name of a file that is only there to be locked.
const LOCK_FILE: &str = "lock";

/// The runtime folder, where the camps of one user are marked.
pub struct Camps {
    pub folder: PathBuf,
}

/// A tent whose maker lives, with what is known about it.
pub struct LiveTent {
    /// The full path of the folder of the camp that the tent belongs to.
    pub camp_folder: PathBuf,
    /// When the tent was asked for, in seconds since 1970, and 0 when that is unknown.
    pub started: i64,
    /// When the tent's first process started, in the kernel's clock ticks, and 0 when that is unknown.
    pub first_process_start: u64,
    /// There is none when another version of tenter made the tent, and when the record or the list cannot be read.
    pub list: Option<List>,
    /// The words that tell the user which tent of which camp is meant.
    pub description: Vec<u8>,
}

/// Why something about the camps cannot be read or locked.
#[derive(Debug)]
pub struct Failure {
    path: PathBuf,
    error: io::Error,
}

impl Failure {
    /// Returns what makes a failure of an error about the path.
    fn at(path: &Path) -> impl FnOnce(io::Error) -> Self {
        let path = path.to_path_buf();
        |error| Self { path, error }
    }

    /// Returns the path and the reason in words. A path need not be valid text.
    pub fn text(&self) -> Vec<u8> {
        let reason = format!(": {}", self.error);
        [self.path.as_os_str().as_bytes(), reason.as_bytes()].concat()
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

    /// Returns the live tents of every camp.
    pub fn live_tents(&self) -> Result<Vec<LiveTent>, Failure> {
        let path = self.folder.join(LOCK_FILE);
        let _lock = match Lock::wait_for(&path) {
            // Without the folder there is no camp.
            Err(error) if error.kind() == ErrorKind::NotFound => return Ok(Vec::new()),
            locked => locked.map_err(Failure::at(&path))?,
        };
        let mut live = Vec::new();
        for camp_folder in folders_in(&self.folder)? {
            // A command that was killed can leave a folder without a record, and such a folder is no camp.
            let record = camp_folder.join(CAMP_FILE);
            match fs::symlink_metadata(&record) {
                Err(error) if error.kind() == ErrorKind::NotFound => {}
                found => {
                    found.map_err(Failure::at(&record))?;
                    add_live_tents(&camp_folder, &mut live)?;
                }
            }
        }
        Ok(live)
    }
}

/// Returns the settled logins of the camp with the folder given. A camp where nothing was settled has none.
pub fn settled_logins(camp_folder: &Path) -> Result<Vec<WrittenLogin>, Failure> {
    let path = camp_folder.join("logins");
    let content = match fs::read(&path) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(Vec::new()),
        read => read.map_err(Failure::at(&path))?,
    };
    read_settled(&content).map_err(|error| Failure::at(&path)(error.into()))
}

/// Adds the live tents of the camp with the folder given. The caller must hold the lock on all camps.
fn add_live_tents(camp_folder: &Path, live: &mut Vec<LiveTent>) -> Result<(), Failure> {
    let camp = tenter_folder_of(camp_folder);
    let camp = camp
        .as_ref()
        .map_or(camp_folder.as_os_str().as_bytes(), |folder| {
            folder.as_bytes()
        });
    for folder in folders_in(&camp_folder.join("tents"))? {
        let lock = folder.join(LOCK_FILE);
        if !is_locked(&lock).map_err(Failure::at(&lock))? {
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
        let list = is_known.then(|| fs::read(folder.join("list")).ok());
        live.push(LiveTent {
            camp_folder: camp_folder.to_path_buf(),
            started: tent.as_ref().map_or(0, Tent::started),
            first_process_start: tent.as_ref().map_or(0, |tent| tent.first_process_start),
            list: list.flatten().and_then(|content| read_object(&content)),
            description: [&named, b", in the camp of ".as_slice(), camp].concat(),
        });
    }
    Ok(())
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

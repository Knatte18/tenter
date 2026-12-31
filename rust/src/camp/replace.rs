//! Starts a camp, and marks it while it gets a new daemon or a new door process.
//! The mark is a lock, so it is gone however the process that set it ends.

use std::fs::{self, DirBuilder};
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};

use super::held::CampProcess;
use super::listed::{REPLACING_FILE, State, state_without_mark, tents_in};
use super::lock::wait_while_locked;
use super::records::{CampRecord, read_camp, replace_file, write_camp};
use super::stop::{StopWaits, end_process, look_at_process};
use super::{Camps, Failure, LOGINS_FILE, Lock};
use crate::finished::{Agreement, settled_form};
use crate::list::is_covered;
use crate::sha256;

/// How many letters of a checksum name the folder of a camp.
/// The name is short, since the path of a socket can hold only about 100 characters.
const NAME_LENGTH: usize = 12;

/// Why a camp is not started, or the runtime folder not there for one. The paths are looked up.
pub enum NotStarted {
    /// The folder is missing in which the system lets each user who is logged in have files.
    NoSession,
    /// Another camp covers a part of the same files.
    Overlaps {
        path: Vec<u8>,
        other_path: Vec<u8>,
        other_tenter_folder: Vec<u8>,
    },
    /// A new camp may cover a part of the same files as another, whose record cannot be read.
    MayOverlap {
        path: Vec<u8>,
        /// Empty when the record does not tell it.
        other_tenter_folder: Vec<u8>,
        failure: Failure,
    },
    /// The camp was started for another folder than the one that its policy names now.
    Moved {
        before: Vec<u8>,
        now: Vec<u8>,
    },
    /// The camp is being stopped.
    Stopping,
    Failed(Failure),
}

impl From<Failure> for NotStarted {
    fn from(failure: Failure) -> Self {
        Self::Failed(failure)
    }
}

/// A started camp that this process gives a new daemon, a new door process or both.
/// Until this is dropped, the camp takes no tent and cannot be stopped.
/// It has crashed when it has no daemon then.
pub struct Replacement {
    /// The camp's folder in the runtime folder.
    pub folder: PathBuf,
    /// The state that the camp was in, and nothing for a new camp.
    pub before: Option<State>,
    /// The words for each live tent that another version of tenter made, so that no daemon can serve it.
    pub unserved: Vec<Vec<u8>>,
    tenter_folder: PathBuf,
    _mark: Lock,
}

impl Camps {
    /// Makes the runtime folder when it is missing.
    pub fn make_folder(&self) -> Result<(), NotStarted> {
        match DirBuilder::new().mode(0o700).create(&self.folder) {
            Err(error) if error.kind() == ErrorKind::NotFound => Err(NotStarted::NoSession),
            Err(error) if error.kind() != ErrorKind::AlreadyExists => {
                Err(Failure::at(&self.folder)(error).into())
            }
            _ => Ok(()),
        }
    }

    /// Marks a camp as started and as getting a new daemon or a new door process, and leaves its old ones as they are.
    /// Both paths must be looked up. `now` is in seconds since 1970, and counts for a new camp.
    /// It waits while another process has the camp marked, and removes what tents that have ended left behind.
    pub fn replace(
        &self,
        tenter_folder: &Path,
        path: &[u8],
        now: i64,
    ) -> Result<Replacement, NotStarted> {
        self.make_folder()?;
        let replacing = self.folder_of(tenter_folder).join(REPLACING_FILE);
        loop {
            if let Some(begun) = self.try_to_replace(tenter_folder, path, now)? {
                return Ok(begun);
            }
            wait_while_locked(&replacing).map_err(Failure::at(&replacing))?;
        }
    }

    /// Returns the folder that the camp of the `_tenter` folder has, which need not exist.
    pub fn folder_of(&self, tenter_folder: &Path) -> PathBuf {
        let mut name = sha256::hexadecimal(tenter_folder.as_os_str().as_bytes());
        name.truncate(NAME_LENGTH);
        self.folder.join(name)
    }

    /// Does what `replace` does, but returns nothing when another process has the camp marked.
    fn try_to_replace(
        &self,
        tenter_folder: &Path,
        path: &[u8],
        now: i64,
    ) -> Result<Option<Replacement>, NotStarted> {
        let _lock = self.lock_that_is_there()?;
        let is_new = self.has_room_for(tenter_folder, path)?;
        let folder = self.folder_of(tenter_folder);
        match DirBuilder::new().mode(0o700).create(&folder) {
            Err(error) if error.kind() != ErrorKind::AlreadyExists => {
                return Err(Failure::at(&folder)(error).into());
            }
            _ => {}
        }
        let replacing = folder.join(REPLACING_FILE);
        let Some(mark) = Lock::try_take(&replacing).map_err(Failure::at(&replacing))? else {
            return Ok(None);
        };
        let mut begun = Replacement {
            before: None,
            unserved: Vec::new(),
            tenter_folder: tenter_folder.to_path_buf(),
            _mark: mark,
            folder,
        };
        if is_new {
            let record = CampRecord {
                tenter_folder: tenter_folder.as_os_str().as_bytes().to_vec(),
                path: path.to_vec(),
                has_state: true,
                is_stopping: false,
                started: now,
            };
            write_camp(&begun.folder, record)?;
        } else {
            let live = tents_in(&begun.folder)?.into_iter();
            let unserved = live.filter(|tent| tent.has_other_form);
            begun.unserved = unserved.map(|tent| tent.description).collect();
            begun.before = Some(state_without_mark(&begun.folder)?);
        }
        Ok(Some(begun))
    }

    /// Reports whether the camp of the `_tenter` folder would be a new one.
    /// It refuses a camp that cannot be started at the path beside the others.
    /// The record of another camp must be whole only for a new camp.
    /// The caller must hold the lock on all camps.
    fn has_room_for(&self, tenter_folder: &Path, path: &[u8]) -> Result<bool, NotStarted> {
        let own_folder = self.folder_of(tenter_folder);
        let mut is_new = true;
        let mut unread = None;
        for folder in self.camp_folders()? {
            let (other, failure) = read_camp(&folder);
            if let Some(failure) = failure {
                if folder == own_folder {
                    return Err(failure.into());
                }
                unread.get_or_insert(NotStarted::MayOverlap {
                    path: path.to_vec(),
                    other_tenter_folder: other.tenter_folder,
                    failure,
                });
                continue;
            }
            if other.tenter_folder != tenter_folder.as_os_str().as_bytes() {
                if is_covered(&other.path, path) || is_covered(path, &other.path) {
                    return Err(NotStarted::Overlaps {
                        path: path.to_vec(),
                        other_path: other.path,
                        other_tenter_folder: other.tenter_folder,
                    });
                }
            } else if other.is_stopping {
                return Err(NotStarted::Stopping);
            } else if other.path != path {
                return Err(NotStarted::Moved {
                    before: other.path,
                    now: path.to_vec(),
                });
            } else {
                is_new = false;
            }
        }
        // Two camps that are both started already were compared when the later one was new.
        match unread {
            Some(refused) if is_new => Err(refused),
            _ => Ok(is_new),
        }
    }
}

impl Replacement {
    /// Ends the camp's old process when it has one, and returns when that and its lock are gone.
    /// It is killed after the first wait, and it is an error when something is left after the second.
    pub fn stop_process(&self, process: CampProcess, waits: StopWaits) -> Result<(), Failure> {
        end_process(&self.tenter_folder, process, waits, || {
            look_at_process(&self.folder, process)
        })
    }

    /// Settles the agreement for the camp, in place of all that was settled before.
    pub fn settle(&self, agreement: &Agreement) -> Result<(), Failure> {
        let file = self.folder.join(LOGINS_FILE);
        replace_file(&file, &settled_form(agreement)).map_err(Failure::at(&file))
    }
}

/// The name that each folder for a try begins with.
const TRY_PREFIX: &str = "try-";

/// A folder in which a tent or the proxy is only tried, and which belongs to no camp.
/// It lasts until it is removed or this process ends.
pub struct TriedTent {
    pub folder: PathBuf,
    /// Keeps the folder from being taken for one that was left behind.
    pub lock: Lock,
}

impl Camps {
    /// Makes a folder in which a tent or the proxy is only tried, and removes those that ended processes left behind.
    /// `name` must differ from those of all other such folders.
    pub fn add_tried_tent(&self, name: &str) -> Result<TriedTent, NotStarted> {
        self.make_folder()?;
        // Nobody may take the new folder for one that was left behind before it is locked.
        let _all = self.lock_that_is_there()?;
        self.remove_left_tries()?;
        let folder = self.folder.join(format!("{TRY_PREFIX}{name}"));
        DirBuilder::new()
            .mode(0o700)
            .create(&folder)
            .map_err(Failure::at(&folder))?;
        let file = folder.join(super::LOCK_FILE);
        let lock = Lock::wait_for(&file).map_err(Failure::at(&file))?;
        Ok(TriedTent { folder, lock })
    }

    /// Removes the folder. The tent or the proxy that was tried in it must be gone.
    pub fn remove_tried_tent(&self, tried: TriedTent) -> Result<(), Failure> {
        let _all = self.lock()?;
        fs::remove_dir_all(&tried.folder).map_err(Failure::at(&tried.folder))
    }

    /// Removes the folders for a try whose process has ended. The caller must hold the lock on all camps.
    fn remove_left_tries(&self) -> Result<(), Failure> {
        for folder in super::folders_in(&self.folder)? {
            let name = folder.file_name().unwrap_or_default().as_bytes();
            if name.starts_with(TRY_PREFIX.as_bytes()) && !super::is_live(&folder)? {
                fs::remove_dir_all(&folder).map_err(Failure::at(&folder))?;
            }
        }
        Ok(())
    }
}

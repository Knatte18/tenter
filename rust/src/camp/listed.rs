//! Finds the camp of a folder, its live tents, and every camp of the user, each in the state that it has now.

use std::ffi::OsStr;
use std::fs;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use super::held::{CampProcess, read_tent};
use super::lock::{is_locked, wait_while_locked};
use super::project::{records_folder, share_records};
use super::records::{CampRecord, read_camp};
use super::{Camps, Failure, Lock, TENTS_FOLDER, folders_in, is_live, read_agreement};
use crate::list::is_covered;

/// The file in a camp's folder that is locked while the camp gets a new daemon or a new door process.
pub(super) const REPLACING_FILE: &str = "replacing";

/// The state of a camp.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum State {
    /// The camp has a daemon, or is getting a new daemon or a new door process.
    Running,
    /// The camp takes no new tent, and its tents are being stopped.
    Stopping,
    /// The camp was started, and has no daemon.
    Crashed,
}

impl State {
    /// Returns the word that a user reads for the state.
    pub fn word(self) -> &'static str {
        match self {
            Self::Running => "running",
            Self::Stopping => "stopping",
            Self::Crashed => "crashed",
        }
    }
}

/// A camp that was found by a folder.
pub struct Camp {
    /// The camp's folder in the runtime folder.
    pub(super) folder: PathBuf,
    /// The looked-up path of the camp's `_tenter` folder.
    pub tenter_folder: Vec<u8>,
    /// The looked-up path of the folder that the camp covers.
    pub path: Vec<u8>,
    pub state: State,
    /// Whether the camp was getting a new daemon or a new door process.
    is_replaced: bool,
}

impl Camp {
    /// Returns the path of the `.tenter` folder beside `_tenter`, which need not exist.
    pub fn records_folder(&self) -> PathBuf {
        records_folder(Path::new(OsStr::from_bytes(&self.tenter_folder)))
    }

    /// Waits until nobody writes in the `.tenter` folder, or in the policy and the packs beside it,
    /// and keeps others from it until the lock is dropped. Several can have the lock at once.
    /// It changes nothing on the disk, and there is no lock without a `.tenter`.
    pub fn share_records(&self) -> Result<Option<Lock>, Failure> {
        share_records(Path::new(OsStr::from_bytes(&self.tenter_folder)))
    }
}

/// A live tent of a camp. A text is empty when it is not known.
pub struct CampTent {
    pub program: Vec<u8>,
    /// The looked-up path of the folder that the program started in.
    pub start_folder: Vec<u8>,
    /// When the tent was asked for, in seconds since 1970, and 0 when that is unknown.
    pub started: i64,
    /// The process that made the tent, and ends with it.
    pub process_id: i64,
    /// The packs of the policy that the tent was started without, when that is known.
    pub without: Option<Vec<Vec<u8>>>,
    /// Whether another version of tenter wrote the record of the tent in a form of its own.
    pub has_other_form: bool,
    /// The words that tell the user which tent of the camp is meant.
    pub description: Vec<u8>,
}

/// A camp with all that is known about it. A text is empty when it is not known.
pub struct ListedCamp {
    pub tenter_folder: Vec<u8>,
    pub path: Vec<u8>,
    pub state: State,
    /// Whether the state is more than a guess.
    pub is_state_known: bool,
    pub live_tents: usize,
    /// Whether there are no more live tents than were counted.
    pub are_tents_counted: bool,
    /// Whether the door process lives, for a camp with commands that run outside.
    pub has_door: Option<bool>,
    /// When the camp was made, in seconds since 1970, and 0 when that is unknown.
    pub started: i64,
    /// What could not be read.
    pub faults: Vec<Failure>,
}

impl Camps {
    /// Returns the camp whose path covers the folder, in whatever state it is. The path of the folder must be looked up.
    /// A camp whose record cannot be read counts only when no other covers the folder, since it may then be the one.
    pub fn find(&self, folder: &Path) -> Result<Option<Camp>, Failure> {
        let Some(_lock) = self.lock()? else {
            return Ok(None);
        };
        let mut found = None;
        let mut unread = None;
        for camp_folder in self.camp_folders()? {
            let (record, failure) = read_camp(&camp_folder);
            if let Some(failure) = failure {
                unread.get_or_insert(failure);
            } else if is_covered(folder.as_os_str().as_bytes(), &record.path) {
                // Camps never overlap, so no other covers the folder.
                found = Some((camp_folder, record));
                break;
            }
        }
        let Some((folder, record)) = found else {
            return unread.map_or(Ok(None), Err);
        };
        Ok(Some(Camp {
            is_replaced: !record.is_stopping && is_replaced(&folder)?,
            state: state_of(&folder, &record)?,
            folder,
            tenter_folder: record.tenter_folder,
            path: record.path,
        }))
    }

    /// Returns what `find` does, but waits while the camp is getting a new daemon or a new door process.
    pub fn find_settled(&self, folder: &Path) -> Result<Option<Camp>, Failure> {
        loop {
            let found = self.find(folder)?;
            let Some(replaced) = found.as_ref().filter(|camp| camp.is_replaced) else {
                return Ok(found);
            };
            let replacing = replaced.folder.join(REPLACING_FILE);
            wait_while_locked(&replacing).map_err(Failure::at(&replacing))?;
        }
    }

    /// Returns the live tents of the camp, those that were started first before the others.
    /// It removes the folders of those that have ended.
    pub fn tents_of(&self, camp: &Camp) -> Result<Vec<CampTent>, Failure> {
        let Some(_lock) = self.lock()? else {
            return Ok(Vec::new());
        };
        let mut live = tents_in(&camp.folder)?;
        live.sort_by_key(|tent| (tent.started, tent.process_id));
        Ok(live)
    }

    /// Returns every camp, sorted by path, also those whose records cannot be read.
    pub fn list(&self) -> Result<Vec<ListedCamp>, Failure> {
        let Some(_lock) = self.lock()? else {
            return Ok(Vec::new());
        };
        let folders = self.camp_folders()?;
        let mut listed: Vec<ListedCamp> = folders.iter().map(|folder| describe(folder)).collect();
        listed.sort_by(|one, other| one.path.cmp(&other.path));
        Ok(listed)
    }
}

/// Returns the live tents of the camp in the folder, and removes the folders of those that have ended.
/// The caller must hold the lock on all camps.
pub(super) fn tents_in(camp_folder: &Path) -> Result<Vec<CampTent>, Failure> {
    let mut live = Vec::new();
    let mut ended = Vec::new();
    for folder in folders_in(&camp_folder.join(TENTS_FOLDER))? {
        if !is_live(&folder)? {
            ended.push(folder);
            continue;
        }
        let tent = read_tent(&folder)?;
        live.push(CampTent {
            program: tent.program().to_vec(),
            start_folder: tent.start_folder().to_vec(),
            started: tent.started(),
            process_id: tent.process_id,
            without: tent.without(),
            has_other_form: tent.has_other_form,
            description: tent.describe(),
        });
    }
    for folder in ended {
        fs::remove_dir_all(&folder).map_err(Failure::at(&folder))?;
    }
    Ok(live)
}

/// Returns the state that the camp in the folder has now. The caller must hold the lock on all camps.
fn state_of(folder: &Path, record: &CampRecord) -> Result<State, Failure> {
    if record.is_stopping {
        return Ok(State::Stopping);
    }
    if is_replaced(folder)? {
        return Ok(State::Running);
    }
    state_without_mark(folder)
}

/// Reports whether the camp in the folder is getting a new daemon or a new door process.
pub(super) fn is_replaced(folder: &Path) -> Result<bool, Failure> {
    let replacing = folder.join(REPLACING_FILE);
    is_locked(&replacing).map_err(Failure::at(&replacing))
}

/// Returns the state that the camp in the folder has by its daemon alone, when it is not stopping.
pub(super) fn state_without_mark(folder: &Path) -> Result<State, Failure> {
    Ok(if has_process(folder, CampProcess::Daemon)? {
        State::Running
    } else {
        State::Crashed
    })
}

/// Reports whether the camp in the folder has the process.
fn has_process(folder: &Path, process: CampProcess) -> Result<bool, Failure> {
    let path = folder.join(process.lock_file());
    is_locked(&path).map_err(Failure::at(&path))
}

/// Returns what is known about the camp in the folder. The caller must hold the lock on all camps.
fn describe(folder: &Path) -> ListedCamp {
    let (record, unread) = read_camp(folder);
    let mut faults: Vec<Failure> = unread.into_iter().collect();
    // The locks tell the state of a camp that is not stopping, whatever its record says.
    let state = state_of(folder, &record).map_err(|failure| faults.push(failure));
    let (live_tents, uncounted) = count_live_tents(folder);
    let are_tents_counted = uncounted.is_none();
    faults.extend(uncounted);
    // What cannot be read is asked about again by the next tenter up, and tells nothing here.
    let has_commands = read_agreement(folder).is_ok_and(|settled| !settled.outside.is_empty());
    let door = has_commands.then(|| has_process(folder, CampProcess::Door));
    let has_door = match door.transpose() {
        Ok(has_door) => has_door,
        Err(failure) => {
            faults.push(failure);
            None
        }
    };
    ListedCamp {
        has_door,
        is_state_known: record.has_state && state.is_ok(),
        state: state.unwrap_or(State::Running),
        tenter_folder: record.tenter_folder,
        path: record.path,
        live_tents,
        are_tents_counted,
        started: record.started,
        faults,
    }
}

/// Returns how many live tents were found in the camp's folder, and why there may be more.
fn count_live_tents(camp_folder: &Path) -> (usize, Option<Failure>) {
    let mut count = 0;
    let folders = match folders_in(&camp_folder.join(TENTS_FOLDER)) {
        Err(failure) => return (count, Some(failure)),
        Ok(folders) => folders,
    };
    for folder in folders {
        match is_live(&folder) {
            Err(failure) => return (count, Some(failure)),
            Ok(is_live) => count += usize::from(is_live),
        }
    }
    (count, None)
}

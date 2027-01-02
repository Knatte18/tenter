//! Records a tent in its camp before it is made. The record is a folder in the camp's own, with a file that is locked
//! for as long as the process that makes the tent lives.

use std::ffi::{OsStr, OsString};
use std::fs::{self, DirBuilder};
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStringExt;
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};

use super::held::SOCKETS_FOLDER;
use super::listed::{REPLACING_FILE, State, is_replaced, state_without_mark, tents_in};
use super::lock::wait_while_locked;
use super::records::{LIST_FILE, NewTent, Tent, read_camp, replace_file, write_tent};
use super::{Camp, Camps, Failure, LOCK_FILE, Lock, OwnTent, TENTS_FOLDER, record_of};
use crate::finished::{Agreement, List, OutsideCommand, WrittenLogin};
use crate::random;

/// How many signs the name of a tent has.
/// It is short, since the path of a socket can hold only about 100 characters.
const NAME_LENGTH: usize = 10;

/// Why a camp does not take a tent.
pub enum NotAdded {
    /// The camp is gone.
    NoCamp,
    Stopping,
    Crashed,
    /// The list has this login, which is not settled as it is.
    Unsettled(WrittenLogin),
    /// The list has this command for outside, which is not settled as it is.
    UnsettledCommand(OutsideCommand),
    /// It cannot be told whether what the list needs a yes for is settled.
    SettledUnread(Failure),
    Failed(Failure),
}

impl From<Failure> for NotAdded {
    fn from(failure: Failure) -> Self {
        Self::Failed(failure)
    }
}

impl Camps {
    /// Records a tent that this process is about to make in the camp, with its finished list.
    /// It waits while the camp is getting a new daemon or a new door process, and only a running camp takes a tent.
    /// Each login and each command for outside in the list must be settled,
    /// and nothing else is settled until the tent is recorded.
    pub fn add_tent(&self, camp: &Camp, tent: &NewTent, list: &List) -> Result<OwnTent, NotAdded> {
        let replacing = camp.folder.join(REPLACING_FILE);
        loop {
            if let Some(own) = self.try_to_add_tent(&camp.folder, tent, list)? {
                return Ok(own);
            }
            wait_while_locked(&replacing).map_err(Failure::at(&replacing))?;
        }
    }

    /// Does what `add_tent` does, but returns nothing when the camp is getting a new daemon or a new door process.
    fn try_to_add_tent(
        &self,
        camp_folder: &Path,
        tent: &NewTent,
        list: &List,
    ) -> Result<Option<OwnTent>, NotAdded> {
        // Until the new folder is locked, nobody may take it for one of a tent that has ended.
        let Some(_all) = self.lock()? else {
            return Err(NotAdded::NoCamp);
        };
        let record = record_of(camp_folder)?.ok_or(NotAdded::NoCamp)?;
        if record.is_stopping {
            return Err(NotAdded::Stopping);
        }
        if is_replaced(camp_folder)? {
            return Ok(None);
        }
        if state_without_mark(camp_folder)? == State::Crashed {
            return Err(NotAdded::Crashed);
        }
        check_settled(camp_folder, list)?;
        // This removes what tents that have ended left behind.
        tents_in(camp_folder)?;
        let tents = camp_folder.join(TENTS_FOLDER);
        match make_folder(&tents) {
            Err(error) if error.kind() != ErrorKind::AlreadyExists => {
                return Err(Failure::at(&tents)(error).into());
            }
            _ => {}
        }
        Ok(Some(make_record(&tents, tent, list)?))
    }
}

/// Refuses a list with something that the user has not settled for the camp as it is.
fn check_settled(camp_folder: &Path, list: &List) -> Result<(), NotAdded> {
    let needed = Agreement {
        logins: list.logins.clone(),
        outside: list.outside.clone(),
        // The address of a repository can change while the tent lives, so each push asks for its yes.
        pushes: Vec::new(),
    };
    if needed.is_empty() {
        return Ok(());
    }
    let settled = super::read_agreement(camp_folder).map_err(NotAdded::SettledUnread)?;
    let mut unsettled = needed.without_known(&settled);
    if let Some(login) = unsettled.logins.pop() {
        return Err(NotAdded::Unsettled(login));
    }
    match unsettled.outside.pop() {
        Some(command) => Err(NotAdded::UnsettledCommand(command)),
        None => Ok(()),
    }
}

/// Makes the folder of a tent in the folder given, locked and with its files. An error leaves none behind.
fn make_record(tents: &Path, tent: &NewTent, list: &List) -> Result<OwnTent, Failure> {
    let folder = loop {
        let name = random::text(NAME_LENGTH).map_err(Failure::at(tents))?;
        let folder = tents.join(name);
        match make_folder(&folder) {
            Err(error) if error.kind() == ErrorKind::AlreadyExists => {}
            made => break made.map(|()| folder).map_err(Failure::at(tents))?,
        }
    };
    let filled = fill(&folder, tent, list);
    filled.map_err(|error| {
        // The next tent of the camp removes what is left when this fails too.
        let _ = fs::remove_dir_all(&folder);
        Failure::at(&folder)(error)
    })
}

/// Locks the new folder of a tent, and puts in it what a tent has there before it is made.
fn fill(folder: &Path, tent: &NewTent, list: &List) -> io::Result<OwnTent> {
    let lock = Lock::wait_for(&folder.join(LOCK_FILE))?;
    make_folder(&folder.join(SOCKETS_FOLDER))?;
    replace_file(&folder.join(LIST_FILE), list)?;
    write_tent(folder, tent)?;
    Ok(OwnTent::new(folder.to_path_buf(), lock))
}

/// Makes the folder for this user alone.
fn make_folder(folder: &Path) -> io::Result<()> {
    DirBuilder::new().mode(0o700).create(folder)
}

impl OwnTent {
    /// Returns the name that the tent has in its camp.
    pub fn name(&self) -> &OsStr {
        self.folder().file_name().unwrap_or_default()
    }

    /// Returns the path of the folder for the sockets that lead out of the tent.
    /// It stays the same folder for as long as the tent lives.
    pub fn socket_folder(&self) -> PathBuf {
        self.folder().join(SOCKETS_FOLDER)
    }

    /// Returns the path of the folder of the tent's camp.
    pub fn camp_folder(&self) -> &Path {
        let mut above = self.folder().ancestors();
        above.nth(2).unwrap_or(self.folder())
    }

    /// Returns the looked-up path of the `_tenter` folder of the tent's camp,
    /// or only its name when the record of the camp does not tell more.
    pub fn tenter_folder(&self) -> PathBuf {
        let (record, _) = read_camp(self.camp_folder());
        if record.tenter_folder.is_empty() {
            return "_tenter".into();
        }
        OsString::from_vec(record.tenter_folder).into()
    }

    /// Returns the names of the packs of the policy that the tent was started without,
    /// and none when its record does not tell.
    pub fn packs_left_out(&self) -> Vec<Vec<u8>> {
        let record = Tent::read(self.folder());
        record.and_then(|tent| tent.without()).unwrap_or_default()
    }
}

//! Holds the record of a tent in the process that makes the tent and in the one that this has become,
//! and removes it when the tent is gone.

use std::cell::OnceCell;
use std::fs::{self, File};
use std::io::ErrorKind;
use std::os::fd::{AsFd, BorrowedFd, RawFd};
use std::os::unix::fs::MetadataExt;
use std::path::{Component, Path, PathBuf};

use super::lock::is_locked;
use super::records::{LIST_FILE, read_object};
use super::{Camps, Failure, LOCK_FILE, Lock, TENTS_FOLDER};
use crate::finished::{Kind, List};
use crate::held_folders;
use crate::kernel;

/// The record of a tent that this process cleans up after. The tent counts as live until this is dropped.
pub struct OwnTent {
    folder: PathBuf,
    lock: Lock,
}

impl Camps {
    /// Returns the record of the tent that has the folder given, for a process that was the tent's maker.
    /// `number` is that of an open file, which must be the tent's own lock file and hold its lock.
    /// It changes nothing when that is not so. Nothing else in this process may own that file.
    pub fn take_over(&self, folder: &Path, number: RawFd) -> Result<OwnTent, Failure> {
        if !self.is_folder_of_tent(folder) {
            return Err(Failure::about(folder, " is no folder of a tent"));
        }
        let path = folder.join(LOCK_FILE);
        let named = fs::symlink_metadata(&path).map_err(Failure::at(&path))?;
        let refused = |fault: &str| {
            let words = format!(": the open file {number} {fault} the lock of this tent");
            Failure::about(folder, words)
        };
        let file: File = kernel::take_open_file(number)
            .map_err(|_| refused("is not"))?
            .into();
        let opened = file.metadata().map_err(Failure::at(&path))?;
        if (opened.dev(), opened.ino()) != (named.dev(), named.ino()) {
            return Err(refused("is not"));
        }
        // Taking a lock again that this open file has changes nothing, and nobody else can have it then.
        let lock = if is_locked(&path).map_err(Failure::at(&path))? {
            Lock::try_on(file).map_err(Failure::at(&path))?
        } else {
            None
        };
        Ok(OwnTent {
            folder: folder.to_path_buf(),
            lock: lock.ok_or_else(|| refused("does not hold"))?,
        })
    }

    /// Reports whether the path is one that a tent of some camp here has for its folder, which need not exist.
    fn is_folder_of_tent(&self, folder: &Path) -> bool {
        let Ok(inner) = folder.strip_prefix(&self.folder) else {
            return false;
        };
        let parts: Vec<Component> = inner.components().collect();
        matches!(
            parts.as_slice(),
            [Component::Normal(_), Component::Normal(tents), Component::Normal(_)]
                if *tents == TENTS_FOLDER
        )
    }
}

impl OwnTent {
    /// Returns the record in the folder, which must hold the file that the lock is on.
    pub(super) fn new(folder: PathBuf, lock: Lock) -> Self {
        Self { folder, lock }
    }

    /// Returns the path of the tent's own folder.
    pub fn folder(&self) -> &Path {
        &self.folder
    }

    /// Returns the open lock, for the program that this process becomes.
    pub fn lock(&self) -> BorrowedFd<'_> {
        self.lock.as_fd()
    }

    /// Removes the record, when the tent is gone, and the empty folders that held the place of protected ones
    /// where the tent could write, unless another live tent has a use for them.
    pub fn remove(self, camps: &Camps) -> Result<(), Failure> {
        // One lock covers both, so of two tents that end together, the second sees that the first is gone.
        let _all = camps.lock()?;
        self.tidy_held_folders(camps);
        match fs::remove_dir_all(&self.folder) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
            removed => removed.map_err(Failure::at(&self.folder)),
        }
    }

    /// Clears up the held folders at the top of each checkout that the list of the tent opens for writing.
    /// It does nothing when that list cannot be read. The caller must hold the lock on all camps.
    fn tidy_held_folders(&self, camps: &Camps) {
        let content = fs::read(self.folder.join(LIST_FILE)).ok();
        let Some(list) = content.and_then(|content| read_object::<List>(&content)) else {
            return;
        };
        // Most tents leave nothing to remove, and then the lists of the others are not read.
        let others = OnceCell::new();
        let is_in_use = |path: &Path| {
            let others = others.get_or_init(|| self.lists_of_other_tents(camps));
            others
                .as_ref()
                .is_none_or(|lists| lists.iter().any(|list| has_use_for(list, path)))
        };
        let tops = list.repositories.iter();
        for top in tops.filter_map(|repository| repository.folder.as_ref()) {
            let around = list.decide(top.as_bytes());
            if around.is_some_and(|around| around.kind == Kind::Write) {
                held_folders::tidy(top.as_path(), is_in_use);
            }
        }
    }

    /// Returns the list of every other live tent, and nothing when one of them cannot be read.
    /// The caller must hold the lock on all camps.
    fn lists_of_other_tents(&self, camps: &Camps) -> Option<Vec<List>> {
        let live = camps.live_tents_under_lock().ok()?;
        let others = live.into_iter().filter(|tent| tent.folder != self.folder);
        others.map(|tent| tent.list).collect()
    }
}

/// Reports whether the list has a place at the path, or a folder to make there.
fn has_use_for(list: &List, path: &Path) -> bool {
    let places = list.places.iter().map(|place| &place.path);
    let to_make = list.folders_to_make.iter().map(|folder| &folder.path);
    places.chain(to_make).any(|used| used.as_path() == path)
}

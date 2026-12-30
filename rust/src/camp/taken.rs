//! Holds the record of a tent in the process that makes the tent and in the one that this has become,
//! and removes it when the tent is gone.

use std::fs::{self, File};
use std::io::ErrorKind;
use std::os::fd::{AsFd, BorrowedFd, RawFd};
use std::os::unix::fs::MetadataExt;
use std::path::{Component, Path, PathBuf};

use super::lock::is_locked;
use super::{Camps, Failure, LOCK_FILE, Lock, TENTS_FOLDER};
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

    /// Removes the record, when the tent is gone.
    pub fn remove(self, camps: &Camps) -> Result<(), Failure> {
        let _all = camps.lock()?;
        match fs::remove_dir_all(&self.folder) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
            removed => removed.map_err(Failure::at(&self.folder)),
        }
    }
}

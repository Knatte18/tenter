//! Locks the `.tenter` folder of a project, which also stands for the policy and the packs beside it.

use std::fs::{self, DirBuilder, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
use std::path::{Path, PathBuf};

use rustix::fs::OFlags;
use rustix::io::Errno;

use super::{Failure, Lock};

/// Keeps git from taking in what the folder holds.
const IGNORE_FILE: &str = ".gitignore";

/// The name that the file has while it is written.
const UNFINISHED_IGNORE_FILE: &str = ".gitignore.new";

/// Returns the path of the `.tenter` folder beside the `_tenter` folder, which need not exist.
pub fn records_folder(tenter_folder: &Path) -> PathBuf {
    tenter_folder.with_file_name(".tenter")
}

/// Waits until nobody else reads or writes in the `.tenter` folder beside the `_tenter` folder,
/// or in the policy and the packs, and keeps every other tenter from them until the lock is dropped.
/// A missing `.tenter` is made.
pub fn lock_records(tenter_folder: &Path) -> Result<Lock, Failure> {
    let folder = records_folder(tenter_folder);
    match DirBuilder::new().mode(0o700).create(&folder) {
        Err(error) if error.kind() != ErrorKind::AlreadyExists => {
            return Err(Failure::at(&folder)(error));
        }
        _ => {}
    }
    let lock = open(&folder)
        .and_then(Lock::wait_on)
        .map_err(|error| unopened(&folder, error))?;
    hide_from_git(&folder)?;
    Ok(lock)
}

/// Waits until nobody writes in the `.tenter` folder beside the `_tenter` folder, or in the policy and the packs,
/// and keeps writers from them until the lock is dropped. Several can have the lock at once.
/// It changes nothing on the disk, and there is no lock without a `.tenter`.
pub(super) fn share_records(tenter_folder: &Path) -> Result<Option<Lock>, Failure> {
    let folder = records_folder(tenter_folder);
    match open(&folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
        opened => opened
            .and_then(Lock::share)
            .map(Some)
            .map_err(|error| unopened(&folder, error)),
    }
}

/// Opens the folder, which may not be a link.
fn open(folder: &Path) -> io::Result<File> {
    // An agent can have made a link of this name.
    let flags = OFlags::DIRECTORY | OFlags::NOFOLLOW;
    File::options()
        .read(true)
        .custom_flags(flags.bits().cast_signed())
        .open(folder)
}

/// Returns the failure for a folder that cannot be opened or locked.
fn unopened(folder: &Path, error: io::Error) -> Failure {
    match Errno::from_io_error(&error) {
        Some(Errno::NOTDIR | Errno::LOOP) => Failure::about(
            folder,
            " must be a folder, and not a link or a file: remove it",
        ),
        _ => Failure::at(folder)(error),
    }
}

/// Has git ignore the folder and all in it, unless a file there says something else.
fn hide_from_git(folder: &Path) -> Result<(), Failure> {
    let file = folder.join(IGNORE_FILE);
    match fs::symlink_metadata(&file) {
        Err(error) if error.kind() == ErrorKind::NotFound => {}
        found => return found.map(drop).map_err(Failure::at(&file)),
    }
    // One that was cut off while it was written would hide nothing, so the file gets its name when it is whole.
    let unfinished = folder.join(UNFINISHED_IGNORE_FILE);
    match fs::remove_file(&unfinished) {
        Err(error) if error.kind() != ErrorKind::NotFound => {
            return Err(Failure::at(&unfinished)(error));
        }
        _ => {}
    }
    File::options()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(&unfinished)
        .and_then(|mut opened| opened.write_all(b"*\n"))
        .and_then(|()| fs::rename(&unfinished, &file))
        .map_err(Failure::at(&unfinished))
}

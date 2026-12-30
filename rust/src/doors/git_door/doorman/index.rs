//! Gives the git that changes the project's files an index of its own, so that it needs to write in no git folder,
//! and puts that index in the repository afterwards.

use std::fs::{self, DirBuilder, File, FileTimes, Permissions};
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};

use rustix::fs::{CWD, OFlags};
use rustix::io::Errno;

use super::maker::Folder;
use crate::faults::failure;
use crate::tent::open::without_links_as;

/// The name of the index in a git folder, and in the folder of the copy.
const INDEX: &str = "index";

/// What git calls the lock of an index.
const LOCK: &str = "index.lock";

/// A copy of the index of a checkout, for one git to work with. The real index is locked while this lives.
/// The lock is one that any git respects.
pub(super) struct OwnIndex {
    /// The folder with the copy. No agent can guess its path.
    folder: PathBuf,
    /// The git folder with the real index.
    git_folder: PathBuf,
    lock: File,
    /// Which file the copy is as the git finds it, when there is an index.
    before: Option<(u64, u64)>,
    /// Whether the lock holds what git has written.
    is_filled: bool,
    /// Whether the lock has become the real index.
    is_placed: bool,
}

impl OwnIndex {
    /// Locks the index in the git folder, and copies it to a new folder in that of the room.
    pub fn take(git_folder: &Path, room: &Folder) -> Result<Self, Vec<u8>> {
        let lock_path = git_folder.join(LOCK);
        let lock = File::options()
            .write(true)
            .create_new(true)
            .open(&lock_path)
            .map_err(|error| match error.kind() {
                ErrorKind::AlreadyExists => [
                    b"another git command works in the repository, as ".as_slice(),
                    lock_path.as_os_str().as_bytes(),
                    b" says: try again, and when the file stays, someone must look at it outside the tent",
                ]
                .concat(),
                _ => failure("make", &lock_path, error),
            })?;
        let mut own = Self {
            folder: room.path().join(INDEX),
            git_folder: git_folder.to_path_buf(),
            lock,
            before: None,
            is_filled: false,
            is_placed: false,
        };
        DirBuilder::new()
            .mode(0o700)
            .create(&own.folder)
            .map_err(|error| failure("make", &own.folder, error))?;
        let real = git_folder.join(INDEX);
        own.copy(&real)
            .map_err(|error| failure("copy", &real, error))?;
        own.before = file_at(&own.path());
        Ok(own)
    }

    /// Copies the real index, when there is one.
    fn copy(&self, real: &Path) -> io::Result<()> {
        let flags = OFlags::RDONLY | OFlags::NONBLOCK | OFlags::NOCTTY | OFlags::CLOEXEC;
        let mut from = match without_links_as(CWD, real.as_os_str().as_bytes(), flags) {
            Err(Errno::NOENT) => return Ok(()),
            opened => File::from(opened?),
        };
        let mut to = File::options()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(self.path())?;
        copy_with_time(&mut from, &mut to)
    }

    /// Returns the folder that git must be able to write in.
    pub fn folder(&self) -> &Path {
        &self.folder
    }

    /// Returns the path that git must take for that of the index.
    pub fn path(&self) -> PathBuf {
        self.folder.join(INDEX)
    }

    /// Copies to the lock what git has written, and returns the path of the lock.
    /// It returns nothing when git has not written the index anew. It may be called once.
    pub fn fill_lock(&mut self) -> Result<Option<PathBuf>, Vec<u8>> {
        let own = self.path();
        let now = file_at(&own);
        if now.is_none() || now == self.before {
            return Ok(None);
        }
        let lock_path = self.git_folder.join(LOCK);
        let mut fill = || -> io::Result<()> {
            let mut from = File::open(&own)?;
            // Git has given its file the rights that the repository's settings ask for.
            let rights = from.metadata()?.mode() & 0o777;
            self.lock.set_permissions(Permissions::from_mode(rights))?;
            copy_with_time(&mut from, &mut self.lock)
        };
        fill().map_err(|error| failure("write", &lock_path, error))?;
        self.is_filled = true;
        Ok(Some(lock_path))
    }

    /// Makes the lock the real index when it holds what git has written, and unlocks the index.
    pub fn put_back(mut self) -> Result<(), Vec<u8>> {
        if self.is_filled {
            let real = self.git_folder.join(INDEX);
            fs::rename(self.git_folder.join(LOCK), &real)
                .map_err(|error| failure("write", &real, error))?;
            self.is_placed = true;
        }
        Ok(())
    }
}

impl Drop for OwnIndex {
    fn drop(&mut self) {
        if !self.is_placed {
            // A lock that cannot be removed stays, as one of git's own does, and the next command names it.
            let _ = fs::remove_file(self.git_folder.join(LOCK));
        }
    }
}

/// Copies the content of a file and the time when it was changed.
/// Git compares that time with those of the project's files, to tell which of them may have changed unseen.
fn copy_with_time(from: &mut File, to: &mut File) -> io::Result<()> {
    let about = from.metadata()?;
    if !about.is_file() {
        return Err(io::Error::other("it must be an ordinary file"));
    }
    io::copy(from, to)?;
    to.set_times(FileTimes::new().set_modified(about.modified()?))
}

/// Returns which file lies at the path, when one does.
fn file_at(path: &Path) -> Option<(u64, u64)> {
    let about = fs::symlink_metadata(path).ok()?;
    Some((about.dev(), about.ino()))
}

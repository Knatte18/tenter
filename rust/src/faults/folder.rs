//! Opens files in `.tenter` for the camp daemon, which does not take the lock on that folder.

use std::fs::{DirBuilder, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::fs::DirBuilderExt;
use std::path::PathBuf;

use rustix::fs::{AtFlags, CWD, Mode, OFlags, openat, renameat, unlinkat};

/// The file that keeps all of the folder out of git.
const IGNORE: &str = ".gitignore";

/// The name of that file until it is whole, which no other program uses for its own.
const UNFINISHED_IGNORE: &str = ".gitignore.program";

/// The `.tenter` folder of a camp's project.
/// An agent may have replaced it or what lies in it, so nothing in it is reached through a link.
pub(super) struct RecordsFolder {
    /// Need not exist.
    pub path: PathBuf,
}

impl RecordsFolder {
    /// Opens the file with the name for adding to it, and makes it and the folder when they are missing.
    /// A folder that it makes is ignored by git. It follows no link, never waits, and takes only an ordinary file.
    pub fn open_to_add(&self, name: &str) -> io::Result<File> {
        // The folder can have been replaced since the last time, so it is opened anew.
        let is_new = match DirBuilder::new().mode(0o700).create(&self.path) {
            Err(error) if error.kind() == ErrorKind::AlreadyExists => false,
            made => made.map(|()| true)?,
        };
        let to_read = OFlags::RDONLY | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
        let folder = File::from(openat(CWD, &self.path, to_read, Mode::empty())?);
        if is_new {
            // What is to be written matters more than this file, which `tenter up` makes when it is missing.
            let _ = ignore_all_in_git(&folder);
        }
        let to_add = OFlags::WRONLY
            | OFlags::APPEND
            | OFlags::CREATE
            | OFlags::NOFOLLOW
            | OFlags::NONBLOCK
            | OFlags::CLOEXEC;
        let file = File::from(openat(&folder, name, to_add, Mode::RUSR | Mode::WUSR)?);
        if !file.metadata()?.is_file() {
            return Err(ErrorKind::InvalidInput.into());
        }
        Ok(file)
    }
}

/// Makes a `.gitignore` in the open folder that keeps all of it out of git.
/// The folder must be one that this process has just made.
fn ignore_all_in_git(folder: &File) -> io::Result<()> {
    let to_make =
        OFlags::WRONLY | OFlags::CREATE | OFlags::EXCL | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    let mode = Mode::RUSR | Mode::WUSR;
    let mut file = File::from(openat(folder, UNFINISHED_IGNORE, to_make, mode)?);
    // The file gets its name only when it is whole, since a .gitignore that is there is never written again.
    let made = file
        .write_all(b"*\n")
        .and_then(|()| Ok(renameat(folder, UNFINISHED_IGNORE, folder, IGNORE)?));
    if made.is_err() {
        unlinkat(folder, UNFINISHED_IGNORE, AtFlags::empty())?;
    }
    made
}

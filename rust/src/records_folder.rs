//! Opens `.tenter` and the files in it without following a link that an agent may have put there.

use std::fs::{DirBuilder, File};
use std::io::{self, ErrorKind, Write};
use std::os::fd::AsFd;
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};

use rustix::fs::{AtFlags, CWD, Mode, OFlags, mkdirat, openat, renameat, unlinkat};
use rustix::io::Errno;

/// The file that keeps all of the folder out of git.
const IGNORE: &str = ".gitignore";

/// The name of that file until it is whole, which no other program uses for its own.
const UNFINISHED_IGNORE: &str = ".gitignore.program";

/// What only the owner of a file may do with it.
const OWN_FILE: Mode = Mode::RUSR.union(Mode::WUSR);

/// The `.tenter` folder of a camp's project, or the one in the home folder.
/// An agent may have replaced it or what lies in it, so nothing in it is reached through a link.
pub(crate) struct RecordsFolder {
    /// Need not exist.
    pub path: PathBuf,
}

impl RecordsFolder {
    /// Opens the file with the name for adding to it, and makes it and the folder when they are missing.
    /// A folder that it makes is ignored by git. It follows no link, never waits, and takes only an ordinary file.
    pub fn open_to_add(&self, name: &str) -> io::Result<File> {
        let to_add = OFlags::WRONLY | OFlags::APPEND | OFlags::CREATE;
        open_ordinary_file(&self.make()?, name, to_add)
    }

    /// Opens the folder, which must exist.
    pub fn open(&self) -> io::Result<File> {
        open_folder(CWD, &self.path)
    }

    /// Opens the folder, and makes it when it is missing. A folder that it makes is ignored by git.
    pub fn make(&self) -> io::Result<File> {
        let is_new = match DirBuilder::new().mode(0o700).create(&self.path) {
            Err(error) if error.kind() == ErrorKind::AlreadyExists => false,
            made => made.map(|()| true)?,
        };
        let folder = self.open()?;
        if is_new {
            // What is to be written matters more than this file, which `tenter up` makes when it is missing.
            let _ = write_new_file(&folder, IGNORE, UNFINISHED_IGNORE, b"*\n");
        }
        Ok(folder)
    }
}

/// Opens the folder with the name in the open folder, and makes it for this user alone when it is missing.
/// It follows no link.
pub(crate) fn make_folder_in(folder: &File, name: &str) -> io::Result<File> {
    match mkdirat(folder, name, Mode::RWXU) {
        Err(error) if error != Errno::EXIST => return Err(error.into()),
        _ => {}
    }
    open_folder(folder, Path::new(name))
}

/// Opens the folder at the path, which starts in the open folder, and which may not be a link itself.
pub(crate) fn open_folder(from: impl AsFd, path: &Path) -> io::Result<File> {
    let to_read = OFlags::RDONLY | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    Ok(openat(from, path, to_read, Mode::empty())?.into())
}

/// Opens the file with the name in the open folder in the way asked for.
/// It follows no link, never waits, and takes only an ordinary file. A file that it makes is for this user alone.
pub(crate) fn open_ordinary_file(folder: &File, name: &str, how: OFlags) -> io::Result<File> {
    let how = how | OFlags::NOFOLLOW | OFlags::NONBLOCK | OFlags::CLOEXEC;
    let file = match openat(folder, name, how, OWN_FILE) {
        Err(Errno::LOOP | Errno::NXIO | Errno::ISDIR) => return Err(not_ordinary()),
        opened => File::from(opened?),
    };
    if !file.metadata()?.is_file() {
        return Err(not_ordinary());
    }
    Ok(file)
}

/// Removes the file with the name from the open folder. A link is removed itself.
pub(crate) fn remove_file_in(folder: &File, name: &str) -> io::Result<()> {
    match unlinkat(folder, name, AtFlags::empty()) {
        Err(Errno::ISDIR) => Err(not_ordinary()),
        removed => Ok(removed?),
    }
}

/// Returns the error for something else than an ordinary file, in words that fit after its path and a colon.
fn not_ordinary() -> io::Error {
    let words = "it is no ordinary file and must be removed";
    io::Error::new(ErrorKind::InvalidInput, words)
}

/// Writes the file with the name in the open folder, in the place of what has that name.
/// Whoever reads the name meanwhile finds what was there before or all of the content.
/// `unfinished` is what the file is called until then, and nobody else may use that name.
pub(crate) fn write_new_file(
    folder: &File,
    name: &str,
    unfinished: &str,
    content: &[u8],
) -> io::Result<()> {
    match unlinkat(folder, unfinished, AtFlags::empty()) {
        Err(Errno::ISDIR) => {
            let words = format!("the folder {unfinished} beside it must be removed");
            return Err(io::Error::new(ErrorKind::InvalidInput, words));
        }
        Err(error) if error != Errno::NOENT => return Err(error.into()),
        _ => {}
    }
    let mut file = open_ordinary_file(
        folder,
        unfinished,
        OFlags::WRONLY | OFlags::CREATE | OFlags::EXCL,
    )?;
    let made = file
        .write_all(content)
        .and_then(|()| Ok(renameat(folder, unfinished, folder, name)?));
    if made.is_err() {
        unlinkat(folder, unfinished, AtFlags::empty())?;
    }
    made
}

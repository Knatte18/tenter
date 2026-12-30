//! Keeps a copy of the policy, the packs and the ready-made files that the last tent was made from.
//! A pack that was left out of that tent stays in the copy as it was,
//! and the copy can hold a mark for a pack that no tent has had.

use std::collections::BTreeMap;
use std::ffi::OsStr;
use std::fs::{self, DirBuilder, File};
use std::io::{ErrorKind, Read, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
use std::path::Path;

use rustix::fs::OFlags;

use super::Failure;

/// The name of the copy in the `.tenter` folder.
const LAST_FOLDER: &str = "last";

/// The name of a copy that is being written.
const NEW_FOLDER: &str = "last.new";

/// The name of the copy before, which counts as the copy while there is no other.
const OLD_FOLDER: &str = "last.old";

/// The content of files, by their paths in the `_tenter` folder.
pub type Files = BTreeMap<Vec<u8>, Vec<u8>>;

/// Returns the files of the copy in the `.tenter` folder, and nothing when none was made yet.
/// The folder must be locked.
pub fn read_last(records: &Path) -> Result<Option<Files>, Failure> {
    for name in [LAST_FOLDER, OLD_FOLDER] {
        let folder = records.join(name);
        if is_there(&folder)? {
            let mut files = Files::new();
            add_files(&folder, b"", &mut files)?;
            return Ok(Some(files));
        }
    }
    Ok(None)
}

/// Replaces the copy in the `.tenter` folder, which must be locked for one writer.
/// When this is cut off, the copy is still the old one or already the new one.
pub fn replace_last(records: &Path, files: &Files) -> Result<(), Failure> {
    let [last, new, old] = [LAST_FOLDER, NEW_FOLDER, OLD_FOLDER].map(|name| records.join(name));
    remove(&new)?;
    make_folders(&new)?;
    for (name, content) in files {
        let file = new.join(OsStr::from_bytes(name));
        make_folders(file.parent().unwrap_or(&new))?;
        File::options()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(&file)
            .and_then(|mut opened| opened.write_all(content))
            .map_err(Failure::at(&file))?;
    }
    if is_there(&last)? {
        remove(&old)?;
        fs::rename(&last, &old).map_err(Failure::at(&last))?;
    }
    fs::rename(&new, &last).map_err(Failure::at(&new))?;
    remove(&old)
}

/// Reports whether something lies at the path, which can also be a link that leads nowhere.
fn is_there(path: &Path) -> Result<bool, Failure> {
    match fs::symlink_metadata(path) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(false),
        found => found.map(|_| true).map_err(Failure::at(path)),
    }
}

/// Makes the folder, and those around it that are missing, for this user alone.
fn make_folders(folder: &Path) -> Result<(), Failure> {
    let mut builder = DirBuilder::new();
    let made = builder.mode(0o700).recursive(true).create(folder);
    made.map_err(Failure::at(folder))
}

/// Removes the folder with all that is in it, when it is there.
fn remove(folder: &Path) -> Result<(), Failure> {
    match fs::remove_dir_all(folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
        removed => removed.map_err(Failure::at(folder)),
    }
}

/// Adds the content of every file in the folder, whose path in the copy is `name` and is empty for the copy itself.
fn add_files(folder: &Path, name: &[u8], files: &mut Files) -> Result<(), Failure> {
    for entry in fs::read_dir(folder).map_err(Failure::at(folder))? {
        let entry = entry.map_err(Failure::at(folder))?;
        let path = entry.path();
        let mut inner = name.to_vec();
        if !inner.is_empty() {
            inner.push(b'/');
        }
        inner.extend(entry.file_name().as_bytes());
        if entry.file_type().map_err(Failure::at(&path))?.is_dir() {
            add_files(&path, &inner, files)?;
        } else {
            files.insert(inner, read_plain_file(&path)?);
        }
    }
    Ok(())
}

/// Returns the content of an ordinary file. It refuses a link, and does not wait for a writer when the file is a pipe.
fn read_plain_file(path: &Path) -> Result<Vec<u8>, Failure> {
    let flags = OFlags::NOFOLLOW | OFlags::NONBLOCK;
    let mut file = File::options()
        .read(true)
        .custom_flags(flags.bits().cast_signed())
        .open(path)
        .map_err(Failure::at(path))?;
    if !file.metadata().map_err(Failure::at(path))?.is_file() {
        return Err(Failure::about(path, " must be an ordinary file: remove it"));
    }
    let mut content = Vec::new();
    file.read_to_end(&mut content).map_err(Failure::at(path))?;
    Ok(content)
}

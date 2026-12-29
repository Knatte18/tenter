//! Reads and writes the file and the folder of a pack, and never writes through a link.

use std::fs::{self, DirBuilder, DirEntry, OpenOptions};
use std::io::{self, ErrorKind, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
use std::path::Path;

use super::{Failure, Pack, bytes_of};
use crate::sha256;

/// The end of the name of each pack's file.
pub(super) const FILE_ENDING: &str = ".yaml";

/// Returns the name of the file that holds the pack.
pub(super) fn name_of_file(name: &str) -> String {
    format!("{name}{FILE_ENDING}")
}

/// Reports whether something lies at the path, also a link that leads nowhere.
pub(super) fn is_there(path: &Path) -> Result<bool, Failure> {
    match fs::symlink_metadata(path) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(false),
        looked_at => looked_at.map(|_| true).map_err(Failure::at(path)),
    }
}

/// Returns the checksum of the pack whose file lies in `files` and whose folder lies in `folders`.
/// That of a pack without a folder is the SHA-256 of its file.
/// There is none for a pack that holds anything but ordinary files with names in UTF-8, which no shipped pack does.
pub(super) fn checksum(
    files: &Path,
    folders: &Path,
    name: &str,
) -> Result<Option<String>, Failure> {
    let file = files.join(name_of_file(name));
    let about = fs::symlink_metadata(&file).map_err(Failure::at(&file))?;
    if !about.is_file() {
        return Ok(None);
    }
    let mut content = fs::read(&file).map_err(Failure::at(&file))?;
    let folder = folders.join(name);
    if is_there(&folder)? {
        let about = fs::symlink_metadata(&folder).map_err(Failure::at(&folder))?;
        if !about.is_dir() || !add_folder(&mut content, &folder, name)? {
            return Ok(None);
        }
    }
    Ok(Some(sha256::hexadecimal(&content)))
}

/// Adds the path and the checksum of each file in the folder to the content, in the order of their paths.
/// `name` is the path of the folder, seen from the one that the pack's folder lies in.
/// It reports false when something in the folder is neither a folder nor an ordinary file, or has a name not in UTF-8.
fn add_folder(content: &mut Vec<u8>, folder: &Path, name: &str) -> Result<bool, Failure> {
    let mut entries = fs::read_dir(folder)
        .and_then(Iterator::collect::<io::Result<Vec<DirEntry>>>)
        .map_err(Failure::at(folder))?;
    entries.sort_by_key(DirEntry::file_name);
    for entry in entries {
        let Ok(inner) = entry.file_name().into_string() else {
            return Ok(false);
        };
        let (path, name) = (entry.path(), format!("{name}/{inner}"));
        let kind = entry.file_type().map_err(Failure::at(&path))?;
        if kind.is_dir() {
            if !add_folder(content, &path, &name)? {
                return Ok(false);
            }
        } else if kind.is_file() {
            let inside = fs::read(&path).map_err(Failure::at(&path))?;
            // Neither YAML nor a name can hold a zero byte, so no two packs give the same bytes.
            content.extend(format!("\0{name}\0{}", sha256::hexadecimal(&inside)).bytes());
        } else {
            return Ok(false);
        }
    }
    Ok(true)
}

/// Puts the pack in the folder, in place of whatever has its names there.
pub(super) fn write(pack: &Pack, folder: &Path) -> Result<(), Failure> {
    write_new_file(&folder.join(name_of_file(pack.name)), pack.file)?;
    let inner = folder.join(pack.name);
    remove_all(&inner)?;
    for (name, content) in pack.folder {
        let file = inner.join(name);
        if let Some(around) = file.parent() {
            make_folders(around)?;
        }
        write_new_file(&file, content)?;
    }
    Ok(())
}

/// Makes the folder when it is missing, and refuses a link or a file in its place.
pub(super) fn make_folder(folder: &Path) -> Result<(), Failure> {
    match new_folder().create(folder) {
        Err(error) if error.kind() != ErrorKind::AlreadyExists => {
            return Err(Failure::at(folder)(error));
        }
        _ => {}
    }
    let about = fs::symlink_metadata(folder).map_err(Failure::at(folder))?;
    if !about.is_dir() {
        let reason = b" must be a folder, and not a link or a file: remove it";
        return Err(Failure::new(&[bytes_of(folder), reason]));
    }
    Ok(())
}

/// Makes the folder, and those around it that are missing.
pub(super) fn make_folders(folder: &Path) -> Result<(), Failure> {
    new_folder()
        .recursive(true)
        .create(folder)
        .map_err(Failure::at(folder))
}

/// Removes what lies at the path, with all that is in it. A link is removed, and not what it leads to.
pub(super) fn remove_all(path: &Path) -> Result<(), Failure> {
    let removed = match fs::symlink_metadata(path) {
        Ok(about) if about.is_dir() => fs::remove_dir_all(path),
        Ok(_) => fs::remove_file(path),
        Err(error) => Err(error),
    };
    match removed {
        Err(error) if error.kind() != ErrorKind::NotFound => Err(Failure::at(path)(error)),
        _ => Ok(()),
    }
}

/// Moves what lies at `from` to `to`.
pub(super) fn rename(from: &Path, to: &Path) -> Result<(), Failure> {
    fs::rename(from, to).map_err(Failure::at(from))
}

/// Returns what makes a folder that others can read.
fn new_folder() -> DirBuilder {
    let mut builder = DirBuilder::new();
    builder.mode(0o755);
    builder
}

/// Puts the content in a new file, in place of whatever has its name.
fn write_new_file(path: &Path, content: &[u8]) -> Result<(), Failure> {
    remove_all(path)?;
    let mut options = OpenOptions::new();
    options.write(true).create_new(true).mode(0o644);
    options
        .open(path)
        .and_then(|mut file| {
            file.write_all(content)?;
            file.sync_all()
        })
        .map_err(Failure::at(path))
}

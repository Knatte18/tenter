//! Reads the `info/attributes` of a repository, and makes it when it is missing.

use std::fs::File;
use std::io::{self, Read};
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use rustix::fs::{CWD, Mode, OFlags, mkdirat, openat};
use rustix::io::Errno;

use crate::faults::failure;
use crate::tent::open::{without_links, without_links_as};

/// The names of the folder and the file in a git folder.
const INFO_FOLDER: &str = "info";
const ATTRIBUTES_FILE: &str = "attributes";

/// The line that turns every filter off, when it stands last.
const NO_FILTERS: &[u8] = b"\n* -filter\n";

/// The most bytes that the doorman reads of one file with settings.
const MOST_SETTINGS: u64 = 1 << 20;

/// Returns the content of the `info/attributes` in the git folder, with a line that turns filters off.
/// A mount needs a file to lie on, so it makes the file and its folder when they are missing.
/// The words of a refusal hold the bytes of the path as they are, so it is not safe to print.
pub(super) fn take_attributes(common: &Path) -> Result<Vec<u8>, Vec<u8>> {
    let path = common.join(INFO_FOLDER).join(ATTRIBUTES_FILE);
    let unusable = |error: String| failure("the git doorman cannot use", &path, error);
    make(common).map_err(unusable)?;
    let content = read_ordinary_file(path.as_os_str().as_bytes())
        .map_err(|error| unusable(error.to_string()))?;
    let mut content = content.ok_or_else(|| unusable("it must be an ordinary file".into()))?;
    content.extend_from_slice(NO_FILTERS);
    Ok(content)
}

/// Makes an empty `info/attributes` in the git folder when there is none, and follows no link on the way.
fn make(common: &Path) -> Result<(), String> {
    let text = |error: Errno| io::Error::from(error).to_string();
    let around = without_links(CWD, common.as_os_str().as_bytes()).map_err(text)?;
    match mkdirat(&around, INFO_FOLDER, Mode::from_raw_mode(0o755)) {
        Err(error) if error != Errno::EXIST => return Err(text(error)),
        _ => {}
    }
    let as_folder = OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    let folder = match openat(&around, INFO_FOLDER, as_folder, Mode::empty()) {
        Err(Errno::NOTDIR | Errno::LOOP) => {
            let path = common.join(INFO_FOLDER);
            return Err(format!("{} must be a folder", path.display()));
        }
        opened => opened.map_err(text)?,
    };
    let new_file =
        OFlags::CREATE | OFlags::EXCL | OFlags::WRONLY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    let mode = Mode::from_raw_mode(0o644);
    match openat(&folder, ATTRIBUTES_FILE, new_file, mode) {
        Err(error) if error != Errno::EXIST => Err(text(error)),
        _ => Ok(()),
    }
}

/// Returns the content of the file at a looked-up path, and nothing for anything but an ordinary file.
/// It never waits for a pipe, and refuses a file that is too large.
pub(super) fn read_ordinary_file(path: &[u8]) -> io::Result<Option<Vec<u8>>> {
    let flags = OFlags::RDONLY | OFlags::NONBLOCK | OFlags::NOCTTY | OFlags::CLOEXEC;
    let file = File::from(without_links_as(CWD, path, flags)?);
    if !file.metadata()?.is_file() {
        return Ok(None);
    }
    let mut content = Vec::new();
    file.take(MOST_SETTINGS + 1).read_to_end(&mut content)?;
    if content.len() as u64 > MOST_SETTINGS {
        return Err(Errno::FBIG.into());
    }
    Ok(Some(content))
}

//! Knows the protected names that are folders, and makes, knows and removes the empty folders
//! that hold the place of the missing ones at the top of a checkout.
//!
//! The sticky bit marks such a folder, so what a killed run leaves behind is known without a record.
//! It is set in the call that makes the folder, and goes away once something lies in it.

use std::fs;
use std::io;
use std::os::fd::OwnedFd;
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use rustix::fs::{
    AtFlags, CWD, Dir, Mode, OFlags, ResolveFlags, fchmod, fstat, mkdirat, openat, openat2,
    unlinkat,
};
use rustix::io::Errno;
use rustix::process::geteuid;

use crate::list::FullPath;

/// The protected names that are folders.
pub const NAMES: [&str; 6] = [
    ".claude",
    ".codex",
    ".vscode",
    ".idea",
    ".husky",
    ".githooks",
];

/// Reports whether an empty folder of this user's with the mark lies at the path, and not a link to one.
pub fn is_empty_with_mark(path: &Path) -> bool {
    let has_mark = fs::symlink_metadata(path).is_ok_and(|about| {
        about.is_dir()
            && about.uid() == geteuid().as_raw()
            && Mode::from_raw_mode(about.mode()).contains(Mode::SVTX)
    });
    has_mark && fs::read_dir(path).is_ok_and(|mut entries| entries.next().is_none())
}

/// Makes the folder at the looked-up path, with the mark, but no folder around it.
/// A folder that is there stays as it is.
/// It follows no link.
pub fn make(path: &FullPath) -> io::Result<()> {
    let path = path.as_path();
    let (Some(top), Some(name)) = (path.parent(), path.file_name()) else {
        return Err(Errno::INVAL.into());
    };
    let top = open_without_links(top)?;
    match mkdirat(&top, name, Mode::from_raw_mode(0o1755)) {
        Err(Errno::EXIST) => {
            let as_folder = OFlags::PATH | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
            openat(&top, name, as_folder, Mode::empty())?;
        }
        made => made?,
    }
    Ok(())
}

/// Clears up the folders with one of the names, and with the mark, at the looked-up top of a checkout:
/// one with something in it loses the mark, and an empty one is removed unless `is_in_use` holds for its path.
/// What cannot be changed is left as it is.
pub fn tidy(top: &Path, is_in_use: impl Fn(&Path) -> bool) {
    let Ok(opened) = open_without_links(top) else {
        return;
    };
    for name in NAMES {
        // The next tent that ends here tries again.
        let _ = tidy_folder(&opened, name, || is_in_use(&top.join(name)));
    }
}

/// Clears up the folder with the name in the open folder `top`.
fn tidy_folder(top: &OwnedFd, name: &str, is_in_use: impl FnOnce() -> bool) -> io::Result<()> {
    let to_read = OFlags::RDONLY | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    let folder = openat(top, name, to_read, Mode::empty())?;
    let about = fstat(&folder)?;
    let mode = Mode::from_raw_mode(about.st_mode);
    if about.st_uid != geteuid().as_raw() || !mode.contains(Mode::SVTX) {
        return Ok(());
    }
    for entry in Dir::read_from(&folder)? {
        if !matches!(entry?.file_name().to_bytes(), b"." | b"..") {
            return Ok(fchmod(&folder, mode.difference(Mode::SVTX))?);
        }
    }
    if !is_in_use() {
        unlinkat(top, name, AtFlags::REMOVEDIR)?;
    }
    Ok(())
}

/// Opens the folder at the full path, on which no link may lie.
fn open_without_links(path: &Path) -> io::Result<OwnedFd> {
    let flags = OFlags::PATH | OFlags::DIRECTORY | OFlags::CLOEXEC;
    Ok(openat2(
        CWD,
        path,
        flags,
        Mode::empty(),
        ResolveFlags::NO_SYMLINKS,
    )?)
}

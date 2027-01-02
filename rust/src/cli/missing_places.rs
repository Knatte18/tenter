//! Makes the folders and the empty files that are missing and that a policy or a pack has made,
//! without following a link that somebody put in the way.

use std::io::{self, ErrorKind};

use rustix::fs::{CWD, FileType, Mode, OFlags, ResolveFlags, fstat, mkdirat, openat, openat2};
use rustix::io::Errno;

use crate::list::FullPath;

/// Makes the folder at the looked-up path, and those around it that are missing. A folder that is there stays as it is.
/// A link or a file in the place of a folder is the error `ENOTDIR`.
pub fn make_folder(path: &FullPath) -> io::Result<()> {
    let flags = OFlags::PATH | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    let mut folder = openat(CWD, "/", flags, Mode::empty())?;
    for name in path.parts().filter(|name| !name.is_empty()) {
        let opened = match openat(&folder, name, flags, Mode::empty()) {
            Err(Errno::NOENT) => {
                match mkdirat(&folder, name, Mode::from_raw_mode(0o755)) {
                    // Somebody else can have made it meanwhile.
                    Ok(()) | Err(Errno::EXIST) => {}
                    Err(error) => return Err(error.into()),
                }
                openat(&folder, name, flags, Mode::empty())
            }
            opened => opened,
        };
        folder = opened?;
    }
    Ok(())
}

/// Makes an empty file at the looked-up path, but no folder around it. An ordinary file that is there stays as it is.
pub fn make_file(path: &FullPath) -> io::Result<()> {
    let open = |flags, mode| {
        let flags = flags | OFlags::CLOEXEC;
        openat2(CWD, path.as_path(), flags, mode, ResolveFlags::NO_SYMLINKS)
    };
    let to_make = OFlags::WRONLY | OFlags::CREATE | OFlags::EXCL;
    match open(to_make, Mode::from_raw_mode(0o644)) {
        // Somebody else can have made it meanwhile.
        Err(Errno::EXIST) => {
            let about = fstat(open(OFlags::PATH, Mode::empty())?)?;
            if !FileType::from_raw_mode(about.st_mode).is_file() {
                let reason = "what lies there is no ordinary file";
                return Err(io::Error::new(ErrorKind::AlreadyExists, reason));
            }
        }
        made => drop(made?),
    }
    Ok(())
}

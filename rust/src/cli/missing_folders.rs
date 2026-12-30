//! Makes the folders that a policy opens and that are missing, without following a link that somebody put in the way.

use std::io;

use rustix::fs::{CWD, Mode, OFlags, mkdirat, openat};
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

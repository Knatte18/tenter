//! Takes a lock on a file, which the kernel frees when its process ends, and tells whether somebody has one.

use std::fs::File;
use std::io::{self, ErrorKind};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

use rustix::fs::{FlockOperation, flock};
use rustix::io::{Errno, retry_on_intr};

/// A lock that is held until this is dropped. A program that this process starts does not get it.
pub struct Lock {
    /// The kernel frees the lock when the file is closed.
    _file: File,
}

impl Lock {
    /// Waits until nobody else has a lock on the file at the path, and takes it. A missing file is made.
    pub fn wait_for(path: &Path) -> io::Result<Self> {
        let file = File::options()
            .create(true)
            .truncate(false)
            .write(true)
            .mode(0o600)
            .open(path)?;
        retry_on_intr(|| flock(&file, FlockOperation::LockExclusive))?;
        Ok(Self { _file: file })
    }
}

/// Reports whether somebody holds the file at the path locked for one. A missing file is not locked.
pub fn is_locked(path: &Path) -> io::Result<bool> {
    let file = match File::open(path) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(false),
        opened => opened?,
    };
    // Two that ask at once must not take each other for the holder, so neither asks for a lock of its own.
    match retry_on_intr(|| flock(&file, FlockOperation::NonBlockingLockShared)) {
        Err(Errno::WOULDBLOCK) => Ok(true),
        tried => Ok(tried.map(|()| false)?),
    }
}

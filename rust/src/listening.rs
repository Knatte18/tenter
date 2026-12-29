//! Listens on a socket in the place of an earlier one, and takes its connections until the listening is to end.

use std::ffi::OsString;
use std::fs::{self, File};
use std::io::ErrorKind;
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;

use crate::guard::failure;
use crate::guard::waiting::{Ends, wait};

/// How long to wait before a connection is asked for again after an error.
const PAUSE_AFTER_FAILURE: Duration = Duration::from_secs(1);

/// Listens on a new socket with the name in the folder, in the place of an earlier one.
/// The words of an error hold the bytes of the path as they are.
pub fn listen(folder: &Path, name: &str) -> Result<UnixListener, Vec<u8>> {
    let opened = File::open(folder).map_err(|error| failure("open", folder, error))?;
    let socket = folder.join(name);
    // The path of a socket has a short limit, which the folder can pass. So it is made through the open folder.
    let short = OsString::from(format!("/proc/self/fd/{}/{name}", opened.as_raw_fd()));
    let short = PathBuf::from(short);
    match fs::remove_file(&short) {
        Err(error) if error.kind() != ErrorKind::NotFound => {
            return Err(failure("remove", &socket, error));
        }
        _ => {}
    }
    let listener = UnixListener::bind(&short).map_err(|error| failure("make", &socket, error))?;
    listener
        .set_nonblocking(true)
        .map_err(|error| failure("listen on", &socket, error))?;
    Ok(listener)
}

/// Waits for the next connection, which does not block, and returns nothing once the ends have come.
pub fn next_connection(listener: &UnixListener, ends: &Ends) -> Option<UnixStream> {
    let others = [(listener.as_fd(), PollFlags::IN)];
    loop {
        match wait(None, &mut [], &others, ends, None) {
            Ok(wake) if wake.has_ended => return None,
            Ok(wake) if !wake.ready[0] => continue,
            Ok(_) => match listener.accept() {
                Ok((connection, _)) => {
                    if connection.set_nonblocking(true).is_ok() {
                        return Some(connection);
                    }
                    continue;
                }
                Err(error)
                    if matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::Interrupted) =>
                {
                    continue;
                }
                Err(_) => {}
            },
            Err(_) => {}
        }
        // Such as when this process has too many open files, which can pass.
        let until = Instant::now() + PAUSE_AFTER_FAILURE;
        if wait(None, &mut [], &[], ends, Some(until)).is_ok_and(|wake| wake.has_ended) {
            return None;
        }
    }
}

//! Listens on a socket in the place of an earlier one, and takes its connections until the listening is to end.
//! It also reads the one request of a connection and answers it, each for a bounded time.

use std::ffi::OsString;
use std::fs::{self, File};
use std::io::{self, ErrorKind, Read};
use std::os::fd::{AsFd, AsRawFd, OwnedFd};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;
use serde::Serialize;

use crate::doors::git_door::doorman::failure;
use crate::doors::git_door::doorman::waiting::{Ends, Input, wait};

/// How long a request may take to come, and an answer to be taken.
pub const LONGEST_SENDING: Duration = Duration::from_secs(10);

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

/// Sends the answer on the connection, and closes it. It gives up when the answer is not taken in time,
/// or one of the ends comes.
pub fn reply(connection: UnixStream, answer: &impl Serialize, ends: &Ends) {
    let mut content = serde_json::to_vec(answer).expect("an answer has a form in JSON");
    content.push(b'\n');
    // Without the connection, nobody waits for the answer.
    let Ok(mut input) = Input::new(OwnedFd::from(connection), content) else {
        return;
    };
    let until = Instant::now() + LONGEST_SENDING;
    while !input.is_done() && Instant::now() < until {
        let woke = wait(Some(&mut input), &mut [], &[], ends, Some(until));
        if woke.map_or(true, |wake| wake.has_ended) {
            break;
        }
    }
}

/// A request as it comes on a socket that does not block, until the time is over or one of the ends comes.
pub struct Arriving<'a> {
    connection: &'a UnixStream,
    until: Instant,
    ends: Ends<'a>,
}

impl<'a> Arriving<'a> {
    /// Returns the request on the connection, whose time begins now.
    pub fn on(connection: &'a UnixStream, ends: &Ends<'a>) -> Self {
        Self {
            connection,
            until: Instant::now() + LONGEST_SENDING,
            ends: *ends,
        }
    }
}

impl Read for Arriving<'_> {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        let others = [(self.connection.as_fd(), PollFlags::IN)];
        let wake = wait(None, &mut [], &others, &self.ends, Some(self.until))?;
        if wake.has_ended {
            return Err(ErrorKind::ConnectionAborted.into());
        }
        if Instant::now() >= self.until {
            return Err(ErrorKind::TimedOut.into());
        }
        let mut connection = self.connection;
        match connection.read(buffer) {
            Err(error) if error.kind() == ErrorKind::WouldBlock => {
                Err(ErrorKind::Interrupted.into())
            }
            read => read,
        }
    }
}

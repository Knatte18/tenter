//! What a process that helps the camp daemon does whatever it serves: it takes the socket to the daemon,
//! reads what the daemon asks, answers and reports, and catches its own faults.

mod messages;

use std::cell::Cell;
use std::io::{self, BufRead, BufReader, ErrorKind, Write};
use std::os::fd::RawFd;
use std::os::unix::net::UnixStream;
use std::panic::{self, AssertUnwindSafe};
use std::sync::{Arc, Mutex, PoisonError};

use rustix::net::sockopt::socket_peercred;
use rustix::process::getppid;
use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::list::{Bytes, Object, Text};
use crate::refusal::Refusal;
use crate::{escape, kernel, limit};
pub(crate) use messages::FromDaemon;
use messages::{Answer, First, ToDaemon, VERSION, Version};

/// The number under which the daemon hands over the socket to it.
const DAEMON_SOCKET: RawFd = 3;

/// The environment variables that the camp was started with, each with its name and value.
pub(crate) type Variables = Vec<(Vec<u8>, Vec<u8>)>;

/// The camp daemon, as its helper hears from it.
pub(crate) struct Daemon {
    incoming: BufReader<UnixStream>,
    outgoing: Sender,
}

/// Says things to the camp daemon, from any thread.
#[derive(Clone)]
pub(crate) struct Sender(Arc<Mutex<UnixStream>>);

/// Makes this process a helper of the daemon that started it, and reads the first message.
/// It must be called while the process has one thread and has opened no file of its own.
/// Returns nothing when the daemon is of another version, which it has then been told.
pub(crate) fn start() -> Result<Option<(Daemon, Variables)>, Refusal> {
    kernel::keep_open_files()
        .map_err(|error| Refusal::because("the open files cannot be marked", error))?;
    limit::turn_off_core_dumps()
        .map_err(|error| Refusal::because("core dumps cannot be turned off", error))?;
    let socket = daemon_socket()?;
    kernel::keep_exit_statuses()
        .and_then(|()| limit::raise().map(drop))
        .map_err(|error| Refusal::because("the process cannot be set up", error))?;
    let failed = |error: io::Error| Refusal::because("the camp daemon cannot be heard", error);
    let outgoing = Sender(Arc::new(Mutex::new(socket.try_clone().map_err(failed)?)));
    let mut daemon = Daemon {
        incoming: BufReader::new(socket),
        outgoing,
    };
    let unread = |words: String| {
        let reason = escape::text(words.as_bytes());
        Refusal::because(
            "the first message of the camp daemon cannot be read",
            reason,
        )
    };
    let line = daemon
        .line()
        .map_err(unread)?
        .ok_or_else(|| Refusal::new("the camp daemon is gone"))?;
    let Version { version } = parse(&line).map_err(unread)?;
    if version != VERSION {
        let words =
            b"the camp daemon is of another version of tenter than the program that helps it";
        daemon.outgoing.answer(Some(words.to_vec()));
        return Ok(None);
    }
    let first: First = parse(&line).map_err(unread)?;
    let variables = first
        .environment
        .iter()
        .filter_map(|variable| {
            let variable = variable.as_bytes();
            let at = variable.iter().position(|&byte| byte == b'=')?;
            Some((variable[..at].to_vec(), variable[at + 1..].to_vec()))
        })
        .collect();
    Ok(Some((daemon, variables)))
}

/// Takes the socket to the daemon, which must be the parent of this process.
fn daemon_socket() -> Result<UnixStream, Refusal> {
    let failed = |error: io::Error| {
        Refusal::because("the socket to the camp daemon was not handed over", error)
    };
    let socket = UnixStream::from(kernel::take_open_file(DAEMON_SOCKET).map_err(failed)?);
    let peer = socket_peercred(&socket).map_err(|error| failed(error.into()))?;
    // Who made the socket pair is no longer the parent once it is gone.
    if getppid() != Some(peer.pid) {
        return Err(Refusal::new("the camp daemon is gone"));
    }
    Ok(socket)
}

/// Returns the object that the line holds.
fn parse<Message: DeserializeOwned>(line: &[u8]) -> Result<Message, String> {
    let Object(message) = serde_json::from_slice(line).map_err(|error| error.to_string())?;
    Ok(message)
}

impl Daemon {
    /// Returns what says things to the daemon.
    pub fn sender(&self) -> Sender {
        self.outgoing.clone()
    }

    /// Waits for what the daemon asks next, and returns nothing once it has closed the socket.
    /// The words of an error can hold a part of the message as it is, so they are not safe to print.
    pub fn next(&mut self) -> Result<Option<FromDaemon>, String> {
        self.line()?.map(|line| parse(&line)).transpose()
    }

    /// Returns the next line, and nothing once the daemon has closed the socket.
    fn line(&mut self) -> Result<Option<Vec<u8>>, String> {
        let mut line = Vec::new();
        match self.incoming.read_until(b'\n', &mut line) {
            // A daemon that ends with something unread resets the socket.
            Err(error) if error.kind() == ErrorKind::ConnectionReset => Ok(None),
            Err(error) => Err(error.to_string()),
            Ok(0) => Ok(None),
            Ok(_) => Ok(Some(line)),
        }
    }
}

impl Sender {
    /// Answers the first message: that the helper is ready, or why it is not.
    pub fn answer(&self, refusal: Option<Vec<u8>>) {
        self.send(&Answer {
            version: VERSION,
            refusal: refusal.map(Bytes::from),
        });
    }

    /// Says that the helper listens for the tent, or why it does not.
    pub fn serves(&self, tent: &Text, refusal: Option<Vec<u8>>) {
        let refusal = refusal.map(Bytes::from);
        self.send(&ToDaemon::Serves { tent, refusal });
    }

    /// Has the daemon tell the user the words, which need not be safe to print.
    pub fn report(&self, words: &[u8]) {
        let text = Bytes::from(words.to_vec());
        self.send(&ToDaemon::Report { text });
    }

    /// Writes the message on a line of its own.
    fn send(&self, message: &impl Serialize) {
        let mut line = serde_json::to_vec(message).expect("a message has a form in JSON");
        line.push(b'\n');
        let mut socket = self.0.lock().unwrap_or_else(PoisonError::into_inner);
        // This fails when the daemon is gone, and then nobody is left to tell.
        let _ = socket.write_all(&line);
    }
}

thread_local! {
    /// Where in the code the last panic of this thread was.
    static PANICKED_AT: Cell<Option<String>> = const { Cell::new(None) };
}

/// Has every panic of this process kept for `catch`, and none printed, since its value can hold a secret.
pub(crate) fn note_panics() {
    panic::set_hook(Box::new(|about| {
        PANICKED_AT.set(about.location().map(ToString::to_string));
    }));
}

/// Calls `work`, and returns for a panic in it where that was, with nothing of its value.
/// The process must note its panics.
pub(crate) fn catch<Done>(work: impl FnOnce() -> Done) -> Result<Done, String> {
    panic::catch_unwind(AssertUnwindSafe(work)).map_err(|_| {
        let place = PANICKED_AT.take();
        format!(
            "a panic at {}",
            place.as_deref().unwrap_or("an unknown place")
        )
    })
}

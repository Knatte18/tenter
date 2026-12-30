//! Holds the camp's own socket, where a `tenter run` asks the camp daemon to serve its tent, and both sides of that.
//! The socket is never mounted in a tent.

use std::ffi::OsStr;
use std::io::{self, BufRead, BufReader, ErrorKind, PipeReader, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use rustix::net::{AddressFamily, SocketAddrUnix, SocketFlags, SocketType, connect, socket_with};
use serde::{Deserialize, Serialize};

use super::serving::{NotServed, Serving};
use crate::guard::waiting::Ends;
use crate::list::Object;
use crate::listening::next_connection;

/// The name of the camp's socket in the camp's folder.
pub(super) const SOCKET: &str = "socket";

/// The form of a request, which changes with the form of the answer too.
/// It also changes when an older daemon does not give what a new tent needs, such as the camp's certificate in a file.
const VERSION: u64 = 5;

/// More bytes than a request has.
const LONGEST_REQUEST: u64 = 4096;

/// How long a request may take to come, and its answer to come and to be taken.
const LONGEST_SENDING: Duration = Duration::from_secs(30);

/// The version of a request, whose rest can have any form when it is another one than this program's.
#[derive(Deserialize)]
struct Version {
    version: u64,
}

/// Asks the daemon to serve a tent.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Request {
    version: u64,
    /// The name that the tent has in its camp.
    tent: String,
}

/// What the daemon says once to the one who started it, and to each request.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub(super) struct Answer {
    pub serves: bool,
    /// Why the daemon does not serve, and empty when it does.
    pub reason: String,
}

/// Why a tent is not served.
pub(crate) enum NotAsked {
    /// The daemon does not serve the tent, for this reason.
    Refused(Vec<u8>),
    /// The daemon gave no answer, as when another one is taking its place.
    /// The error is `WouldBlock` when the time ran out.
    NoAnswer(io::Error),
}

impl From<io::Error> for NotAsked {
    fn from(error: io::Error) -> Self {
        Self::NoAnswer(error)
    }
}

/// Asks the daemon of the camp with the folder to serve the tent with the name, and returns when it does.
/// A tent that is served already stays so. `SIGPIPE` must do nothing to this process.
pub(crate) fn ask_to_serve(camp_folder: &Path, tent: &OsStr) -> Result<(), NotAsked> {
    let file = socket_with(
        AddressFamily::UNIX,
        SocketType::STREAM,
        SocketFlags::CLOEXEC,
        None,
    )
    .map_err(io::Error::from)?;
    let mut connection = UnixStream::from(file);
    // This bounds the wait for the connection too.
    connection.set_write_timeout(Some(LONGEST_SENDING))?;
    connection.set_read_timeout(Some(LONGEST_SENDING))?;
    let address = SocketAddrUnix::new(camp_folder.join(SOCKET)).map_err(io::Error::from)?;
    connect(&connection, &address).map_err(io::Error::from)?;
    let request = Request {
        version: VERSION,
        tent: tent.to_string_lossy().into_owned(),
    };
    let mut line = serde_json::to_vec(&request).map_err(io::Error::from)?;
    line.push(b'\n');
    connection.write_all(&line)?;
    line.clear();
    BufReader::new(connection).read_until(b'\n', &mut line)?;
    if line.is_empty() {
        let reason = "it closed the connection";
        return Err(io::Error::new(ErrorKind::UnexpectedEof, reason).into());
    }
    let Object(answer): Object<Answer> = serde_json::from_slice(&line).map_err(io::Error::from)?;
    if !answer.serves {
        return Err(NotAsked::Refused(answer.reason.into_bytes()));
    }
    Ok(())
}

/// Writes that the daemon serves, or the reason why it does not.
pub(super) fn answer(mut to: impl Write, refusal: Option<&[u8]>) -> io::Result<()> {
    let answer = Answer {
        serves: refusal.is_none(),
        reason: String::from_utf8_lossy(refusal.unwrap_or_default()).into_owned(),
    };
    let mut line = serde_json::to_vec(&answer)?;
    line.push(b'\n');
    to.write_all(&line)
}

/// Answers each request on a thread of its own, until the other end of `ended` is closed.
pub(super) fn answer_requests(serving: &Arc<Serving>, listener: &UnixListener, ended: &PipeReader) {
    let ends = Ends {
        tent: Some(ended.as_fd()),
        ..Ends::default()
    };
    while let Some(connection) = next_connection(listener, &ends) {
        let all = Arc::clone(serving);
        // A thread that the system refuses drops the connection, and the one who asked then tries again.
        let _ = serving.faults.spawn(move || {
            // When this fails, the one who asked is gone, and its tent ends too.
            let _ = answer_request(&all, &connection);
        });
    }
}

/// Answers the one request that comes on the connection. One that cannot be read gets no answer.
fn answer_request(serving: &Arc<Serving>, connection: &UnixStream) -> io::Result<()> {
    connection.set_nonblocking(false)?;
    connection.set_read_timeout(Some(LONGEST_SENDING))?;
    connection.set_write_timeout(Some(LONGEST_SENDING))?;
    let mut line = Vec::new();
    BufReader::new(connection.take(LONGEST_REQUEST)).read_until(b'\n', &mut line)?;
    let Object(Version { version }) = serde_json::from_slice(&line)?;
    if version != VERSION {
        let reason = b"it is of another version of tenter, so run tenter up";
        return answer(connection, Some(reason));
    }
    let Object(Request { tent, .. }) = serde_json::from_slice(&line)?;
    if matches!(tent.as_str(), "" | "." | "..") || tent.contains(['/', '\0']) {
        return answer(connection, Some(b"the request names no tent"));
    }
    match serving.serve_named(OsStr::new(&tent)) {
        Ok(()) => answer(connection, None),
        // No answer means that this daemon cannot tell, since another one may take its place.
        Err(NotServed::Ending) => Ok(()),
        Err(NotServed::Ended) => answer(connection, Some(b"the tent has ended")),
        Err(NotServed::Because(reason)) => answer(connection, Some(&reason)),
    }
}

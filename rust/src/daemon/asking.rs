//! Has a `tenter run` ask a process of the camp, such as the camp daemon, to serve its tent, and holds both sides of that.
//! It also tells whether that process answers at all.
//! The socket for it lies in the camp's folder, and is never mounted in a tent.

use std::ffi::OsStr;
use std::io::{self, BufRead, BufReader, ErrorKind, PipeReader, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use rustix::net::{AddressFamily, SocketAddrUnix, SocketFlags, SocketType, connect, socket_with};
use serde::{Deserialize, Serialize};

use super::serving::NotServed;
use crate::doors::door::waiting::Ends;
use crate::faults::Faults;
use crate::list::Object;
use crate::listening::next_connection;

/// The name of the camp's socket in the camp's folder.
pub(crate) const SOCKET: &str = "socket";

/// The form of a request, which changes with the form of the answer too.
/// It also changes when an older daemon does not give what a new tent needs, such as the socket for proposals.
const VERSION: u64 = 6;

/// More bytes than a request has.
const LONGEST_REQUEST: u64 = 4096;

/// How long a request may take to come, and its answer to come and to be taken.
const LONGEST_SENDING: Duration = Duration::from_secs(30);

/// How long an answer may take before it counts as late, which is still waited for.
pub(crate) const LATE_AFTER: Duration = Duration::from_secs(5);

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

/// Asks at the socket with the name, in the folder of a camp, to have the tent served, and returns when it is.
/// A tent that is served already stays so. `SIGPIPE` must do nothing to this process.
/// `tell_late` is called when the daemon has not answered for `LATE_AFTER`, and the wait then goes on.
pub(crate) fn ask_to_serve(
    camp_folder: &Path,
    socket: &str,
    tent: &OsStr,
    tell_late: &dyn Fn(),
) -> Result<(), NotAsked> {
    let file = socket_with(
        AddressFamily::UNIX,
        SocketType::STREAM,
        SocketFlags::CLOEXEC,
        None,
    )
    .map_err(io::Error::from)?;
    let connection = UnixStream::from(file);
    let address = SocketAddrUnix::new(camp_folder.join(socket)).map_err(io::Error::from)?;
    wait_in_two_parts(&connection, tell_late, || {
        Ok(connect(&connection, &address)?)
    })?;
    let request = Request {
        version: VERSION,
        tent: tent.to_string_lossy().into_owned(),
    };
    let mut line = serde_json::to_vec(&request).map_err(io::Error::from)?;
    line.push(b'\n');
    (&connection).write_all(&line)?;
    line.clear();
    let mut answers = BufReader::new(&connection);
    wait_in_two_parts(&connection, tell_late, || {
        answers.read_until(b'\n', &mut line)
    })?;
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

/// Does the step on the connection, which may take up to `LONGEST_SENDING`, and returns what the step gives.
/// When `LATE_AFTER` of that has passed, `tell_late` is called and the step is begun again for the rest of the time.
fn wait_in_two_parts<Done>(
    connection: &UnixStream,
    tell_late: &dyn Fn(),
    mut step: impl FnMut() -> io::Result<Done>,
) -> io::Result<Done> {
    let wait_at_most = |time| {
        // The first of these bounds the wait for the connection too.
        connection.set_write_timeout(Some(time))?;
        connection.set_read_timeout(Some(time))
    };
    wait_at_most(LATE_AFTER)?;
    match step() {
        Err(error) if error.kind() == ErrorKind::WouldBlock => {
            tell_late();
            wait_at_most(LONGEST_SENDING - LATE_AFTER)?;
            step()
        }
        done => done,
    }
}

/// Reports whether the process that serves the camp of the folder answers at its socket, and serves no tent for it.
/// `SIGPIPE` must do nothing to this process.
pub(crate) fn is_answering(camp_folder: &Path) -> bool {
    // A request that names no tent is refused before anything is done for it.
    let asked = ask_to_serve(camp_folder, SOCKET, OsStr::new(""), &|| {});
    matches!(asked, Err(NotAsked::Refused(_)))
}

/// Writes that the daemon serves, or the reason why it does not.
pub(crate) fn answer(mut to: impl Write, refusal: Option<&[u8]>) -> io::Result<()> {
    let answer = Answer {
        serves: refusal.is_none(),
        reason: String::from_utf8_lossy(refusal.unwrap_or_default()).into_owned(),
    };
    let mut line = serde_json::to_vec(&answer)?;
    line.push(b'\n');
    to.write_all(&line)
}

/// Answers each request on a thread of its own, until the other end of `ended` is closed.
/// `serve` has the tent with the name served, and returns once it is.
pub(crate) fn answer_requests<Serve>(
    serve: &Arc<Serve>,
    faults: &Arc<Faults>,
    listener: &UnixListener,
    ended: &PipeReader,
) where
    Serve: Fn(&OsStr) -> Result<(), NotServed> + Send + Sync + 'static,
{
    let ends = Ends {
        tent: Some(ended.as_fd()),
        ..Ends::default()
    };
    while let Some(connection) = next_connection(listener, &ends) {
        let serve = Arc::clone(serve);
        // A thread that the system refuses drops the connection, and the one who asked then tries again.
        let _ = faults.spawn(move || {
            // When this fails, the one who asked is gone, and its tent ends too.
            let _ = answer_request(serve.as_ref(), &connection);
        });
    }
}

/// Answers the one request that comes on the connection. One that cannot be read gets no answer.
fn answer_request(
    serve: &impl Fn(&OsStr) -> Result<(), NotServed>,
    connection: &UnixStream,
) -> io::Result<()> {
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
    match serve(OsStr::new(&tent)) {
        Ok(()) => answer(connection, None),
        // No answer means that this daemon cannot tell, since another one may take its place.
        Err(NotServed::Ending) => Ok(()),
        Err(NotServed::Ended) => answer(connection, Some(b"the tent has ended")),
        Err(NotServed::Because(reason)) => answer(connection, Some(&reason)),
    }
}

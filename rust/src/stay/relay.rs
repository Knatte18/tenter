//! Listens at ports in the tent, and carries each connection to a socket that leads out.
//!
//! Nothing is judged here: whoever listens at a socket must do that.

use std::ffi::OsStr;
use std::io::{self, ErrorKind, Read, Write};
use std::net::{Ipv4Addr, Shutdown, TcpListener, TcpStream};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::thread;
use std::time::Duration;

use super::{SOCKET_FOLDER, carry};
use crate::list::Relay;

/// The open files that 256 connections take, with two for each and some to spare.
pub const OPEN_FILES: u64 = 2 * 256 + 64;

/// The wait after a connection that could not be taken.
const PAUSE: Duration = Duration::from_millis(10);

/// How long a connection that is carried nowhere may be silent before it is closed.
const LONGEST_SILENCE: Duration = Duration::from_secs(5);

/// What a program in the tent gets when nothing answers at the socket.
const NOT_SERVED: &str = "tenter's proxy outside this tent does not answer, so the tent has no network. \
     Try again in a few seconds, and when that does not help, someone outside the tent must run tenter up.\n";

/// What it gets when the socket cannot be reached for another reason.
const TOO_MANY: &str = "tenter cannot carry this connection, since this tent has too many open at once. \
     Try again when some of them are closed.\n";

/// Listens at the port of each relay on the tent's own address, and carries connections from then on.
/// A socket need not exist, and can be replaced at any time.
pub fn start(relays: &[Relay]) -> io::Result<()> {
    for relay in relays {
        let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, relay.port.get()))?;
        let socket = Path::new(SOCKET_FOLDER).join(OsStr::from_bytes(relay.socket.as_bytes()));
        thread::Builder::new().spawn(move || accept(&listener, &socket))?;
    }
    Ok(())
}

/// Carries each connection to the listener, for as long as this process lives.
fn accept(listener: &TcpListener, socket: &Path) {
    for connection in listener.incoming() {
        let started = connection.and_then(|connection| {
            // Otherwise the kernel holds a small part back until the program has acknowledged the one before,
            // and a program that is waiting for the rest acknowledges late.
            connection.set_nodelay(true)?;
            let socket: PathBuf = socket.into();
            thread::Builder::new().spawn(move || carry_out(&connection, &socket))
        });
        if started.is_err() {
            // The programs in the tent can have opened more connections than there are open files or threads for.
            thread::sleep(PAUSE);
        }
    }
}

/// Carries one connection to the socket and back, or answers why it cannot.
fn carry_out(connection: &TcpStream, socket: &Path) {
    let reason = match UnixStream::connect(socket) {
        Ok(out) => return carry::both(connection, &out),
        Err(error) => match error.kind() {
            ErrorKind::NotFound | ErrorKind::ConnectionRefused => NOT_SERVED,
            _ => TOO_MANY,
        },
    };
    // An error means that whoever would read the answer is gone.
    let _ = answer_unavailable(connection, reason);
}

/// Answers a request with 503 and the text. A connection that stays silent gets no answer.
fn answer_unavailable(mut connection: &TcpStream, text: &str) -> io::Result<()> {
    connection.set_read_timeout(Some(LONGEST_SILENCE))?;
    // Some programs drop an answer that comes before they have sent anything.
    connection.read_exact(&mut [0])?;
    let length = text.len();
    let answer = format!(
        "HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/plain; charset=utf-8\r\n\
         Content-Length: {length}\r\nConnection: close\r\n\r\n{text}"
    );
    connection.write_all(answer.as_bytes())?;
    connection.shutdown(Shutdown::Write)?;
    // The kernel would throw the answer away if the connection were closed with a part of the request unread.
    io::copy(&mut connection, &mut io::sink())?;
    Ok(())
}

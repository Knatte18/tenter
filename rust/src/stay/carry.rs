//! Carries bytes between a connection to a port and one to a socket, in both directions at once.

use std::io::{self, Read, Write};
use std::net::{Shutdown, TcpStream};
use std::os::unix::net::UnixStream;
use std::thread;

/// Carries what each connection gives to the other, until both have ended or one of them fails.
/// A side that ends is closed on the other connection too, while the other direction goes on.
/// Neither connection can be used when this returns.
pub fn both(port: &TcpStream, socket: &UnixStream) {
    let close_both = || {
        // Each fails only when the connection is gone already.
        let _ = port.shutdown(Shutdown::Both);
        let _ = socket.shutdown(Shutdown::Both);
    };
    thread::scope(|scope| {
        let outward = thread::Builder::new().spawn_scoped(scope, || {
            if one_way(port, socket, || socket.shutdown(Shutdown::Write)).is_err() {
                close_both();
            }
        });
        if outward.is_err() || one_way(socket, port, || port.shutdown(Shutdown::Write)).is_err() {
            close_both();
        }
    });
}

/// Copies everything from one to the other, and then calls `end`.
fn one_way(
    mut from: impl Read,
    mut to: impl Write,
    end: impl FnOnce() -> io::Result<()>,
) -> io::Result<()> {
    io::copy(&mut from, &mut to)?;
    end()
}

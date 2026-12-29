//! An order to run a program, and its answer. Each is one line, in the form that `docs/design/rust.md` describes.

use std::io::{self, BufRead, BufReader, ErrorKind, IoSlice, IoSliceMut, Write};
use std::mem::MaybeUninit;
use std::os::fd::{BorrowedFd, OwnedFd};
use std::os::unix::net::UnixStream;

use rustix::cmsg_space;
use rustix::io::{Errno, retry_on_intr};
use rustix::net::{
    RecvAncillaryBuffer, RecvAncillaryMessage, RecvFlags, SendAncillaryBuffer,
    SendAncillaryMessage, SendFlags, recvmsg, sendmsg,
};
use serde::{Deserialize, Serialize};

use crate::list::{FullPath, Object, Text, Variable, nullable, objects};

/// How many bytes of an order are read at first, with its open files.
const CHUNK: usize = 4 << 10;

/// The program to run, and what it is started with.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Order {
    pub path: FullPath,
    /// They begin with the name of the program.
    pub arguments: Vec<Text>,
    /// Every variable, also `PATH`.
    #[serde(deserialize_with = "objects")]
    pub environment: Vec<Variable>,
    /// Where the program starts.
    pub folder: FullPath,
}

/// The input, the output and the errors of the program, in this order.
pub type OrderFiles = [OwnedFd; 3];

impl Order {
    /// Gives the order to the tent at the other end of the socket, with the input, the output and the errors of its
    /// program. It returns what of the order is still to be written to the socket, which the caller must do.
    /// The tent must have answered the order before.
    pub fn send(&self, socket: &UnixStream, files: [BorrowedFd; 3]) -> io::Result<Vec<u8>> {
        let mut line = serde_json::to_vec(self)?;
        line.push(b'\n');
        let mut space = [MaybeUninit::uninit(); cmsg_space!(ScmRights(3))];
        let mut beside = SendAncillaryBuffer::new(&mut space);
        let fits = beside.push(SendAncillaryMessage::ScmRights(&files));
        assert!(fits, "the buffer has room for the three files");
        let parts = [IoSlice::new(&line)];
        let sent = retry_on_intr(|| sendmsg(socket, &parts, &mut beside, SendFlags::NOSIGNAL))?;
        Ok(line.split_off(sent))
    }
}

/// Waits for the next order, and returns it with the program's open files, or nothing when no more can come.
/// Nothing may be sent after an order before its answer. Anything but a whole order with its files is an error.
pub fn receive(socket: &UnixStream) -> io::Result<Option<(Order, OrderFiles)>> {
    let mut space = [MaybeUninit::uninit(); cmsg_space!(ScmRights(3))];
    let mut beside = RecvAncillaryBuffer::new(&mut space);
    let mut line = vec![0; CHUNK];
    let received = retry_on_intr(|| {
        let mut parts = [IoSliceMut::new(&mut line)];
        recvmsg(socket, &mut parts, &mut beside, RecvFlags::CMSG_CLOEXEC)
    })?;
    if received.bytes == 0 {
        return Ok(None);
    }
    line.truncate(received.bytes);
    let mut files = Vec::new();
    for message in beside.drain() {
        if let RecvAncillaryMessage::ScmRights(some) = message {
            files.extend(some);
        }
    }
    let files = files.try_into().map_err(|_| ErrorKind::InvalidData)?;
    if !line.ends_with(b"\n") {
        BufReader::new(socket).read_until(b'\n', &mut line)?;
    }
    // The reading also stops where the socket ends.
    if !line.ends_with(b"\n") {
        return Err(ErrorKind::UnexpectedEof.into());
    }
    let Object(order) = serde_json::from_slice(&line)?;
    Ok(Some((order, files)))
}

/// What came of an order. One of the two is there.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Answer {
    /// That of the program, or 128 and the number of the signal that ended it.
    #[serde(deserialize_with = "nullable")]
    exit_code: Option<u8>,
    /// The kernel's number for why the program never ran.
    #[serde(deserialize_with = "nullable")]
    error_number: Option<i32>,
}

impl Answer {
    /// Returns the answer that the line holds.
    pub fn read(line: &[u8]) -> io::Result<Self> {
        let Object(answer): Object<Self> = serde_json::from_slice(line)?;
        if answer.exit_code.is_some() == answer.error_number.is_some() {
            return Err(ErrorKind::InvalidData.into());
        }
        Ok(answer)
    }

    /// Returns the exit code of the program, or the kernel's number for why it never ran.
    pub fn result(&self) -> Result<u8, i32> {
        self.exit_code
            .ok_or_else(|| self.error_number.unwrap_or_default())
    }

    /// Returns the answer for a program that ended with the exit code.
    pub fn ended(code: u8) -> Self {
        Self {
            exit_code: Some(code),
            error_number: None,
        }
    }

    /// Returns the answer for a program that never ran because of the error.
    pub fn not_started(error: &io::Error) -> Self {
        let number = error.raw_os_error();
        Self {
            exit_code: None,
            error_number: Some(number.unwrap_or_else(|| Errno::INVAL.raw_os_error())),
        }
    }

    /// Writes the answer to whoever gave the order.
    pub fn send(&self, mut to: impl Write) -> io::Result<()> {
        let mut line = serde_json::to_vec(self)?;
        line.push(b'\n');
        to.write_all(&line)
    }
}

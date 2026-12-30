//! Passes the pipes of a call through a socket, with one byte that says that the work has begun.

use std::io::{self, ErrorKind, IoSlice, IoSliceMut, PipeReader, PipeWriter};
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, OwnedFd};
use std::os::unix::net::UnixStream;

use rustix::cmsg_space;
use rustix::io::retry_on_intr;
use rustix::net::{
    RecvAncillaryBuffer, RecvAncillaryMessage, RecvFlags, SendAncillaryBuffer,
    SendAncillaryMessage, SendFlags, recvmsg, sendmsg,
};

/// The byte that comes with the pipes. No answer in JSON begins with it.
const BEGUN: u8 = b'+';

/// The ends of a call's streams that the one who asks gets.
pub(super) struct Theirs {
    pub input: PipeWriter,
    pub output: PipeReader,
    pub errors: PipeReader,
}

/// What comes first on the connection of a call.
pub(super) enum First {
    Begun(Theirs),
    /// The first byte of an answer that comes without pipes.
    Byte(u8),
    /// The other side closed the connection.
    Nothing,
}

/// Sends the pipes. The connection must have nothing on its way that was not taken.
pub(super) fn send(connection: &UnixStream, pipes: &Theirs) -> io::Result<()> {
    let files = [
        pipes.input.as_fd(),
        pipes.output.as_fd(),
        pipes.errors.as_fd(),
    ];
    let mut space = [MaybeUninit::uninit(); cmsg_space!(ScmRights(3))];
    let mut beside = SendAncillaryBuffer::new(&mut space);
    beside.push(SendAncillaryMessage::ScmRights(&files));
    let parts = [IoSlice::new(&[BEGUN])];
    retry_on_intr(|| sendmsg(connection, &parts, &mut beside, SendFlags::NOSIGNAL))?;
    Ok(())
}

/// Waits for what comes first on the connection, and takes nothing of what follows it.
pub(super) fn receive(connection: &UnixStream) -> io::Result<First> {
    let mut byte = [0];
    let mut space = [MaybeUninit::uninit(); cmsg_space!(ScmRights(3))];
    let mut beside = RecvAncillaryBuffer::new(&mut space);
    let received = retry_on_intr(|| {
        let mut parts = [IoSliceMut::new(&mut byte)];
        recvmsg(connection, &mut parts, &mut beside, RecvFlags::CMSG_CLOEXEC)
    })?;
    if received.bytes == 0 {
        return Ok(First::Nothing);
    }
    let files: Vec<OwnedFd> = beside
        .drain()
        .filter_map(|message| match message {
            RecvAncillaryMessage::ScmRights(files) => Some(files),
            _ => None,
        })
        .flatten()
        .collect();
    if byte != [BEGUN] {
        return Ok(First::Byte(byte[0]));
    }
    let [input, output, errors] = <[OwnedFd; 3]>::try_from(files)
        .map_err(|_| io::Error::new(ErrorKind::InvalidData, "the pipes did not come"))?;
    Ok(First::Begun(Theirs {
        input: input.into(),
        output: output.into(),
        errors: errors.into(),
    }))
}

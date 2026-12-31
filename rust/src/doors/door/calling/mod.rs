//! A call from a tent for work that is done outside it: the form of the call and of what came of it,
//! and the side of the one who calls.

pub(crate) mod pass;

use std::fs::File;
use std::io::{self, ErrorKind, PipeReader, PipeWriter, Read, Write};
use std::net::Shutdown;
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::thread;

use rustix::event::{PollFd, PollFlags, poll};
use rustix::io::Errno;
use rustix::process::Signal;
use serde::{Deserialize, Serialize};

use crate::kernel::{self, Action};
use crate::list::{Object, Text};
use crate::terminal::{CHUNK, copy, write_all};
use pass::{First, Theirs, receive};

/// The folder in a tent with the sockets that lead out of it.
const SOCKETS_FOLDER: &str = "/run/tenter/sockets";

/// The version of the form that calls have.
const VERSION: u64 = 1;

/// The most bytes of a call, which is more than the kernel lets a program get as arguments.
const LONGEST_CALL: u64 = 16 << 20;

/// The most bytes that are passed on after the work has ended, which is the most that a pipe holds.
/// A process that lives on can write without end.
const MOST_LEFT: usize = 1 << 20;

/// What someone asks the door for.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Call {
    version: u64,
    /// What is asked for, and what goes with it. There is at least one word.
    pub words: Vec<Text>,
    /// The full path of the folder that the caller stands in.
    pub folder: Text,
}

/// What every form of a call has.
#[derive(Deserialize)]
struct Version {
    version: u64,
}

/// What the work of a call reads.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Input {
    /// The input of the process that calls.
    Own,
    /// Nothing, and the input of the process that calls is left as it is.
    Nothing,
}

/// What came of a call.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct Outcome {
    /// The exit code of the work. There is none when it was refused or stopped.
    pub code: Option<u8>,
    /// Why it was refused or stopped, which is not safe to print. It is empty when it was not.
    pub reason: String,
}

/// Why a call did not end by itself.
pub enum Failed {
    /// There is no socket.
    NoDoor,
    /// Nobody takes calls at the socket.
    Closed,
    /// The call was refused, for this reason, which is not safe to print.
    Refused(String),
    /// The work had begun and was stopped, for this reason, which is not safe to print.
    Stopped(String),
    /// The door was gone before the work had ended.
    Lost,
    /// The work had begun, and its streams could not be carried. `code` is its exit code when it ended.
    NotCarried {
        code: Option<u8>,
        error: io::Error,
    },
    Error(io::Error),
}

impl From<io::Error> for Failed {
    fn from(error: io::Error) -> Self {
        Self::Error(error)
    }
}

impl Call {
    /// Returns the call with the words, of which there is at least one, from someone who stands in the folder.
    pub fn new(words: Vec<Text>, folder: Text) -> Self {
        Self {
            version: VERSION,
            words,
            folder,
        }
    }

    /// Reads the call, or returns why it cannot be read.
    pub(crate) fn read(from: impl Read) -> Result<Self, String> {
        let mut content = Vec::new();
        from.take(LONGEST_CALL + 1)
            .read_to_end(&mut content)
            .map_err(|_| "the call was cut off".to_owned())?;
        if content.len() as u64 > LONGEST_CALL {
            return Err(format!("the call holds more than {LONGEST_CALL} bytes"));
        }
        if let Ok(Object(Version { version })) = serde_json::from_slice(&content)
            && version != VERSION
        {
            return Err("the camp is of another version of tenter than this tent: \
                 someone outside must run tenter up and start a new tent"
                .to_owned());
        }
        let read = serde_json::from_slice(&content).map(|Object(call): Object<Self>| call);
        read.ok()
            .filter(|call| !call.words.is_empty())
            .ok_or_else(|| "the call has no known form".to_owned())
    }

    /// Makes the call at the socket, with the input given and the output and errors of this process,
    /// and returns the exit code. A terminal of this process is not passed on.
    /// `SIGPIPE` does nothing to this process from then on.
    pub fn make(&self, socket: &Path, input: Input) -> Result<u8, Failed> {
        // A reader that has seen enough must not end this process before the work knows of it.
        kernel::set_action(Signal::PIPE, &Action::IGNORE)?;
        let connection = UnixStream::connect(socket).map_err(|error| match error.kind() {
            ErrorKind::NotFound => Failed::NoDoor,
            ErrorKind::ConnectionRefused => Failed::Closed,
            _ => Failed::Error(error),
        })?;
        let content = serde_json::to_vec(self).map_err(io::Error::from)?;
        // The door can refuse before it has read all, and what it says then tells more than these errors.
        let _ = (&connection).write_all(&content);
        let _ = connection.shutdown(Shutdown::Write);
        match receive(&connection) {
            Ok(First::Begun(pipes)) => carry(&connection, pipes, input),
            Ok(First::Byte(byte)) => match read_outcome(&connection, vec![byte])? {
                Some(outcome) => Err(Failed::Refused(outcome.reason)),
                None => Err(Failed::Closed),
            },
            Ok(First::Nothing) => Err(Failed::Closed),
            Err(error) if error.kind() == ErrorKind::ConnectionReset => Err(Failed::Closed),
            Err(error) => Err(error.into()),
        }
    }

    /// Does as `make`, for a caller that stands in the place of a command:
    /// the exit code of work that ended is returned also when a part of its output could not be written.
    pub(crate) fn make_in_place(&self, socket: &Path, input: Input) -> Result<u8, Failed> {
        match self.make(socket, input) {
            Err(Failed::NotCarried {
                code: Some(code), ..
            }) => Ok(code),
            made => made,
        }
    }
}

/// Returns where a tent sees the socket that has the name in its socket folder.
pub(crate) fn socket_in_tent(name: &str) -> PathBuf {
    Path::new(SOCKETS_FOLDER).join(name)
}

/// Reads what came of a call to the end of the connection, after the bytes that have come already.
/// There is nothing when the connection ends too early.
fn read_outcome(mut connection: &UnixStream, mut content: Vec<u8>) -> io::Result<Option<Outcome>> {
    match connection.read_to_end(&mut content) {
        Err(error) if error.kind() != ErrorKind::ConnectionReset => return Err(error),
        _ => {}
    }
    let read: Result<Object<Outcome>, _> = serde_json::from_slice(&content);
    Ok(read.ok().map(|Object(outcome)| outcome))
}

/// Copies between the pipes and the streams of this process until the work has ended, and returns its exit code.
fn carry(connection: &UnixStream, pipes: Theirs, read: Input) -> Result<u8, Failed> {
    let (outcome, lost) = copy_to_the_end(connection, pipes, read)
        .map_err(|error| Failed::NotCarried { code: None, error })?;
    match outcome {
        Some(Outcome {
            code: Some(code), ..
        }) => lost.map_or(Ok(code), |error| {
            Err(Failed::NotCarried {
                code: Some(code),
                error,
            })
        }),
        Some(outcome) => Err(Failed::Stopped(outcome.reason)),
        None => Err(Failed::Lost),
    }
}

/// Copies between the pipes and the streams of this process until the work has ended.
/// It returns what came of the work, when the connection held that,
/// and the first error that kept a part of the work's output from this process's own streams.
fn copy_to_the_end(
    connection: &UnixStream,
    pipes: Theirs,
    read: Input,
) -> io::Result<(Option<Outcome>, Option<io::Error>)> {
    let Theirs {
        input,
        output,
        errors,
    } = pipes;
    match read {
        // Input may still be waited for when the work has ended, so nobody waits for this thread.
        Input::Own => drop(thread::Builder::new().spawn(move || copy_input(input))?),
        Input::Nothing => drop(input),
    }
    let (output_ended, end_output) = io::pipe()?;
    let (errors_ended, end_errors) = io::pipe()?;
    // The standard library's own streams keep a part back, and give up on a full stream that does not block.
    let to_output = File::from(io::stdout().as_fd().try_clone_to_owned()?);
    let to_errors = File::from(io::stderr().as_fd().try_clone_to_owned()?);
    let copying = [
        thread::Builder::new().spawn(move || copy_output(output, &output_ended, to_output))?,
        thread::Builder::new().spawn(move || copy_output(errors, &errors_ended, to_errors))?,
    ];
    let outcome = read_outcome(connection, Vec::new());
    drop((end_output, end_errors));
    let mut lost = None;
    for thread in copying {
        let copied = thread.join().expect("copying never panics");
        lost = lost.or(copied.err());
    }
    Ok((outcome?, lost))
}

/// Copies the input of this process to the pipe until either ends.
fn copy_input(to: PipeWriter) {
    let Ok(input) = io::stdin().as_fd().try_clone_to_owned() else {
        return;
    };
    // The work sees the end of its input, and nobody is left to tell about an error.
    let _ = copy(File::from(input), to);
}

/// Copies the pipe to the stream until all of it has come, or until `ended` hangs up and the pipe is empty.
/// A stream that nobody reads is no error, and closes the pipe.
/// After another failed write, the rest is read and left out, and the error of that write is returned.
fn copy_output(mut from: PipeReader, ended: &PipeReader, mut to: impl Write) -> io::Result<()> {
    let mut chunk = vec![0; CHUNK];
    let mut left = MOST_LEFT;
    let mut failed = None;
    loop {
        let (can_read, has_ended) = wait_for_either(from.as_fd(), ended.as_fd())?;
        if !can_read || left == 0 {
            break;
        }
        let count = from.read(&mut chunk)?;
        if count == 0 {
            break;
        }
        if has_ended {
            left = left.saturating_sub(count);
        }
        // A closed pipe would end the work by a signal, in the middle of what it does.
        if failed.is_some() {
            continue;
        }
        match write_all(&mut to, &chunk[..count]) {
            Err(error) if error.kind() == ErrorKind::BrokenPipe => return Ok(()),
            written => failed = written.err(),
        }
    }
    failed.map_or(Ok(()), Err)
}

/// Waits until the pipe can be read or `ended` has hung up, and reports of each whether it has come to that.
fn wait_for_either(pipe: BorrowedFd, ended: BorrowedFd) -> io::Result<(bool, bool)> {
    let mut files = [
        PollFd::new(&pipe, PollFlags::IN),
        PollFd::new(&ended, PollFlags::IN),
    ];
    loop {
        match poll(&mut files, None) {
            Err(Errno::INTR) => {}
            polled => {
                polled?;
                return Ok((
                    !files[0].revents().is_empty(),
                    !files[1].revents().is_empty(),
                ));
            }
        }
    }
}

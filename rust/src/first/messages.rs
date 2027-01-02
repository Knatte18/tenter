//! What the first program in a tent and the one who made the tent say to each other.

use std::io::{self, BufRead, BufReader, ErrorKind, Read, Write};

use rustix::io::Errno;
use serde::{Deserialize, Serialize};

use crate::list::{FullPath, Program, Relay, Variable};

/// How many bytes a message has: its kind, and a number.
const SIZE: usize = 5;

/// What the first program says, and what it is told once the program runs.
/// It holds no text, so nothing in it can be a trick on whoever reads it.
pub enum Message {
    /// The tent is made, and the first program waits for the start message.
    Ready,
    /// The first program becomes the program now. The socket is closed when that has gone well.
    Becoming,
    /// No folder of the search path has the program.
    NotFound,
    /// The program could not be started, for the reason that has this number in the kernel.
    NotStarted(i32),
    /// The program runs beside the first one, or orders are taken.
    Started,
    /// The program has stopped, as it does each time that it gets a signal such as `SIGTSTP`.
    Stopped,
    /// The program goes on after a stop.
    Continued,
    /// The program has ended with this exit code, or with 128 and the number of the signal that ended it.
    Ended(u8),
    /// To the first program: the program's process group is to get the signal with this number.
    Signal(i32),
    /// The process that becomes the one that makes the tent is in the group that limits its memory, and waits.
    Grouped,
    /// To a process that waits, before the tent is made or after the program has ended: it need wait no longer.
    GoOn,
}

impl Message {
    /// Returns the message that the program was not started because of the error.
    pub fn not_started(error: &io::Error) -> Self {
        Self::NotStarted(
            error
                .raw_os_error()
                .unwrap_or_else(|| Errno::INVAL.raw_os_error()),
        )
    }

    /// Writes the message to the other side.
    pub fn send(&self, mut to: impl Write) -> io::Result<()> {
        let (kind, number) = match self {
            Self::Ready => (1, 0),
            Self::Becoming => (2, 0),
            Self::NotFound => (3, 0),
            Self::NotStarted(number) => (4, *number),
            Self::Started => (5, 0),
            Self::Stopped => (6, 0),
            Self::Continued => (7, 0),
            Self::Ended(code) => (8, i32::from(*code)),
            Self::Signal(number) => (9, *number),
            Self::Grouped => (10, 0),
            Self::GoOn => (11, 0),
        };
        let mut written = [kind; SIZE];
        written[1..].copy_from_slice(&number.to_le_bytes());
        to.write_all(&written)
    }

    /// Waits for the next message. It gives an error when the other side has ended.
    pub fn read(mut from: impl Read) -> io::Result<Self> {
        let mut written = [0; SIZE];
        from.read_exact(&mut written)?;
        Self::parse(written)
    }

    /// Returns the message that the bytes hold.
    fn parse(written: [u8; SIZE]) -> io::Result<Self> {
        let [kind, number @ ..] = written;
        let number = i32::from_le_bytes(number);
        match kind {
            1 => Ok(Self::Ready),
            2 => Ok(Self::Becoming),
            3 => Ok(Self::NotFound),
            4 => Ok(Self::NotStarted(number)),
            5 => Ok(Self::Started),
            6 => Ok(Self::Stopped),
            7 => Ok(Self::Continued),
            8 => u8::try_from(number)
                .map(Self::Ended)
                .map_err(|_| ErrorKind::InvalidData.into()),
            9 => Ok(Self::Signal(number)),
            10 => Ok(Self::Grouped),
            11 => Ok(Self::GoOn),
            _ => Err(ErrorKind::InvalidData.into()),
        }
    }
}

/// A message of which only a part may have come, so that nobody has to wait for the rest.
#[derive(Default)]
pub struct Arriving {
    written: [u8; SIZE],
    /// How many bytes have come, which is always less than a whole message.
    count: usize,
}

impl Arriving {
    /// Reads once, and returns the message when all of it has come. It gives an error when the other side has ended.
    pub fn read(&mut self, mut from: impl Read) -> io::Result<Option<Message>> {
        let count = match from.read(&mut self.written[self.count..]) {
            Ok(0) => return Err(ErrorKind::UnexpectedEof.into()),
            Ok(count) => count,
            Err(error) if error.kind() == ErrorKind::Interrupted => return Ok(None),
            Err(error) => return Err(error),
        };
        self.count += count;
        if self.count < SIZE {
            return Ok(None);
        }
        self.count = 0;
        Message::parse(self.written).map(Some)
    }
}

/// What the first program does once the tent is checked.
#[derive(Serialize, Deserialize)]
pub enum Role {
    /// It becomes the program, so that no process is left beside it.
    Becomes,
    /// It starts the program beside itself, runs the relays, and passes signals on.
    Stays,
    /// It takes orders from the second socket that it was started with, and there is no program.
    Serves,
}

/// What the first program is told, in one message.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Start {
    pub role: Role,
    pub program: Option<Program>,
    /// Every variable but `PATH`.
    pub environment: Vec<Variable>,
    pub search_path: Vec<FullPath>,
    pub start_folder: FullPath,
    /// The soft limit on open files that the program gets. `None` is no limit.
    pub open_files: Option<u64>,
    /// The folders in the tent whose sockets from outside can be used.
    pub socket_folders: Vec<FullPath>,
    /// They count only for a first program that stays.
    pub relays: Vec<Relay>,
    /// How much sooner than the first program the kernel must end the others when memory runs out,
    /// in thousandths of what the tent may use.
    /// Only a tent with a limit on its memory has it, and its first program then waits after the end
    /// until it is told to go on.
    pub raised_score: Option<u16>,
}

impl Start {
    /// Writes the start message to the first program.
    pub fn send(&self, mut to: impl Write) -> io::Result<()> {
        let mut line = serde_json::to_vec(self)?;
        line.push(b'\n');
        to.write_all(&line)
    }

    /// Waits for the start message, after which nothing more may be sent before an answer.
    pub fn read(from: impl Read) -> io::Result<Self> {
        let mut line = Vec::new();
        BufReader::new(from).read_until(b'\n', &mut line)?;
        Ok(serde_json::from_slice(&line)?)
    }
}

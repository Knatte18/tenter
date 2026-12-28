//! What the first program in a tent and the one who made the tent say to each other.

use std::io::{self, BufRead, BufReader, Read, Write};

use rustix::io::Errno;
use serde::{Deserialize, Serialize};

use crate::list::{FullPath, Program, Variable};

/// How many bytes a message has: its kind, and a number.
const SIZE: usize = 5;

/// What the first program says. It holds no text, so nothing in it can be a trick on whoever reads it.
pub enum Message {
    /// The tent is made, and the first program waits for the start message.
    Ready,
    /// The first program becomes the program now. The socket is closed when that has gone well.
    Becoming,
    /// No folder of the search path has the program.
    NotFound,
    /// The program could not be started, for the reason that has this number in the kernel.
    NotStarted(i32),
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
        };
        let mut written = [kind; SIZE];
        written[1..].copy_from_slice(&number.to_le_bytes());
        to.write_all(&written)
    }

    /// Waits for the next message. It gives an error when the other side has ended.
    pub fn read(mut from: impl Read) -> io::Result<Self> {
        let mut written = [0; SIZE];
        from.read_exact(&mut written)?;
        let [kind, number @ ..] = written;
        match kind {
            1 => Ok(Self::Ready),
            2 => Ok(Self::Becoming),
            3 => Ok(Self::NotFound),
            4 => Ok(Self::NotStarted(i32::from_le_bytes(number))),
            _ => Err(io::ErrorKind::InvalidData.into()),
        }
    }
}

/// What the first program does once the tent is checked.
#[derive(Clone, Copy, Serialize, Deserialize)]
pub enum Role {
    /// It becomes the program, so that no process is left beside it.
    Becomes,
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

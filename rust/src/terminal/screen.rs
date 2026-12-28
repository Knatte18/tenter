//! The side of the program's own terminal that stays outside the tent.

use std::fs::File;
use std::io::{self, ErrorKind, PipeReader, PipeWriter, Read, Write};
use std::os::fd::AsFd;
use std::sync::{Mutex, Weak};

use rustix::event::{PollFd, PollFlags, poll};
use rustix::io::{Errno, retry_on_intr};

use super::streams::{CHUNK, copy, write_all};

/// More chunks than it takes to empty a terminal that nobody writes to any more.
const MOST_WAITING: usize = 64;

/// The program's terminal, and this process's output, where what the program writes is shown.
/// The program's terminal hangs up when this is dropped.
pub struct Screen {
    terminal: File,
    output: File,
    /// Held while one chunk is copied, so that the chunks keep their order.
    chunk: Mutex<Vec<u8>>,
}

/// How the copying of one chunk went.
enum Step {
    Copied,
    /// The program has written nothing more yet.
    Nothing,
    /// Nobody holds the program's side any more.
    Ended,
}

impl Screen {
    /// Returns the screen of the program's terminal. Reading from the terminal must never wait.
    pub fn new(terminal: File, output: File) -> Self {
        Self {
            terminal,
            output,
            chunk: Mutex::new(vec![0; CHUNK]),
        }
    }

    /// Returns the program's terminal.
    pub fn terminal(&self) -> impl AsFd {
        &self.terminal
    }

    /// Copies what the program writes, until nobody holds the program's side or the other end of `hung_up` is closed.
    pub fn carry(&self, hung_up: &PipeReader) -> io::Result<()> {
        loop {
            let mut watched = [
                PollFd::new(&self.terminal, PollFlags::IN),
                PollFd::new(hung_up, PollFlags::IN),
            ];
            retry_on_intr(|| poll(&mut watched, None))?;
            let is_hung_up = !watched[1].revents().is_empty();
            if is_hung_up || matches!(self.copy_chunk()?, Step::Ended) {
                return Ok(());
            }
        }
    }

    /// Copies what the program has written already, and waits for nothing more.
    pub fn copy_what_waits(&self) {
        for _ in 0..MOST_WAITING {
            // Whoever carries the rest meets the same error.
            if !matches!(self.copy_chunk(), Ok(Step::Copied)) {
                return;
            }
        }
    }

    /// Copies one chunk when there is one. An error comes only from the output.
    fn copy_chunk(&self) -> io::Result<Step> {
        let mut chunk = self
            .chunk
            .lock()
            .expect("nobody panics while copying a chunk");
        let count = match (&self.terminal).read(&mut chunk) {
            Ok(count) if count > 0 => count,
            Err(error) if error.kind() == ErrorKind::WouldBlock => return Ok(Step::Nothing),
            Err(error) if error.kind() == ErrorKind::Interrupted => return Ok(Step::Copied),
            Ok(_) | Err(_) => return Ok(Step::Ended),
        };
        write_all(&mut &self.output, &chunk[..count])?;
        Ok(Step::Copied)
    }
}

/// Where what is typed is written to the program's terminal.
/// When this is dropped, whoever carries the screen is told, so that the program's terminal hangs up too.
pub struct Keys {
    pub screen: Weak<Screen>,
    #[expect(dead_code, reason = "it is held only to be closed with the rest")]
    pub hang_up: PipeWriter,
}

impl Write for Keys {
    fn write(&mut self, typed: &[u8]) -> io::Result<usize> {
        let screen = self.screen.upgrade().ok_or(ErrorKind::BrokenPipe)?;
        (&screen.terminal).write(typed)
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

/// Returns all that was written at the program's side of the terminal, once nobody holds that side.
pub fn read_all(terminal: File) -> io::Result<Vec<u8>> {
    let mut written = Vec::new();
    match copy(terminal, &mut written) {
        // The kernel answers so when nobody holds the other side.
        Err(error) if error.raw_os_error() == Some(Errno::IO.raw_os_error()) => {}
        copied => copied?,
    }
    // A terminal ends each line with two signs.
    let lines = written.split(|&byte| byte == b'\n');
    let lines: Vec<&[u8]> = lines
        .map(|line| line.strip_suffix(b"\r").unwrap_or(line))
        .collect();
    Ok(lines.join(&b'\n'))
}

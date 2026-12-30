//! Writes what a command is asked to print to output, and offers what writes the messages of tenter to errors.

use std::fs::File;
use std::io::{self, Write};
use std::os::fd::AsFd;

pub use crate::escape::readable;
pub use crate::messages::{tell, warn};
use crate::terminal;

/// The output of this process. A write waits while whoever reads it is slow, also when the stream is non-blocking.
/// Nothing is held back in memory.
pub struct Output(File);

impl Output {
    /// Returns the output of this process.
    pub fn open() -> io::Result<Self> {
        let output = io::stdout().as_fd().try_clone_to_owned()?;
        Ok(Self(output.into()))
    }
}

impl Write for Output {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        terminal::write_all(&mut self.0, bytes)?;
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

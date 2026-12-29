//! Writes what a command is asked to print to output, and what tenter says to errors.

use std::fs::File;
use std::io::{self, Write};
use std::os::fd::AsFd;

pub use crate::escape::readable;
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

/// Tells the user about something that is as it should be. The text can hold any bytes.
pub fn tell(text: &[u8]) {
    say("", text);
}

/// Tells the user about something that works, and that they should look at all the same. The text can hold any bytes.
pub fn warn(text: &[u8]) {
    say("warning: ", text);
}

/// Writes one line, in which `kind` stands before the text.
fn say(kind: &str, text: &[u8]) {
    // Nobody is left to tell when the errors have no reader.
    let _ = writeln!(io::stderr(), "tenter: {kind}{}", readable(text));
}

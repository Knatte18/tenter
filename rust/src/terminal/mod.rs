//! The terminal that a tent's program gets of its own, with job control.
//!
//! No field of the list asks for one, so there is nothing here to refuse: without this part, the program gets pipes.

use std::io;

use crate::tent::streams::{self, Inside, Outside};

/// Opens what the program reads and writes through, and returns both sides. It is always pipes, for now.
pub fn open() -> io::Result<(Outside, Inside)> {
    streams::pipes()
}

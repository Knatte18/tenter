//! Asks the user a question in the terminal.

use std::io::{self, BufRead, Write};

use rustix::termios::isatty;

use crate::refusal::Refusal;

/// Reports whether there is a terminal to ask in.
pub fn can_ask() -> bool {
    isatty(io::stdin()) && isatty(io::stderr())
}

/// Asks the question in the terminal as it stands, and reports whether the answer is a yes.
/// The end of the input is a no.
pub fn ask(question: &str) -> Result<bool, Refusal> {
    read_answer(question).map_err(|error| Refusal::because("the answer cannot be read", error))
}

/// Writes the question, and reports whether the line that follows on input is a yes.
fn read_answer(question: &str) -> io::Result<bool> {
    write!(io::stderr(), "{question} [y/N] ")?;
    let mut answer = Vec::new();
    io::stdin().lock().read_until(b'\n', &mut answer)?;
    let answer = answer.trim_ascii().to_ascii_lowercase();
    Ok(answer == b"y" || answer == b"yes")
}

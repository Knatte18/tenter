//! Writes what tenter says to the user: one line for each message on this process's errors, safe to print.

use std::io::{self, Write};

use crate::escape::readable;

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

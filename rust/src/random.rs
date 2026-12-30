//! Makes texts that no two processes make alike.

use std::fs::File;
use std::io::{self, Read};

/// The signs of a text, one for each value of five bits.
const SIGNS: &[u8; 32] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

/// Returns a text of so many capital letters and digits, which no one can guess when there are 26 of them.
pub fn text(length: usize) -> io::Result<String> {
    let mut bytes = vec![0; length];
    File::open("/dev/urandom")?.read_exact(&mut bytes)?;
    let signs = bytes.iter().map(|byte| SIGNS[usize::from(byte % 32)]);
    Ok(signs.map(char::from).collect())
}

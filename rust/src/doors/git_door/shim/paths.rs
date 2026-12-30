//! Reads the files that a command line names: one with a message, or one with paths in the form that git takes.

use std::ffi::OsStr;
use std::fs::File;
use std::io::{self, Read};
use std::os::unix::ffi::OsStrExt;

use crate::escape;
use crate::refusal::Refusal;

/// The name of a file that means what this process reads.
const STANDARD_INPUT: &str = "-";

/// The most bytes that are read of a file, which is more than the doorman takes.
const LONGEST_FILE: usize = 4 << 20;

/// Returns the content of the file with the name.
pub fn read_file(name: &OsStr) -> Result<Vec<u8>, Refusal> {
    let shown = escape::text(name.as_bytes());
    let mut content = Vec::new();
    let read = if name == STANDARD_INPUT {
        read_most(io::stdin(), &mut content)
    } else {
        File::open(name).and_then(|file| read_most(file, &mut content))
    };
    read.map_err(|error| Refusal::because(&format!("{shown} cannot be read"), error))?;
    if content.len() > LONGEST_FILE {
        let reason = format!("{shown} holds more than {LONGEST_FILE} bytes");
        return Err(Refusal::new(reason));
    }
    Ok(content)
}

/// Reads at most one byte more than a file may hold.
fn read_most(from: impl Read, content: &mut Vec<u8>) -> io::Result<usize> {
    from.take(LONGEST_FILE as u64 + 1).read_to_end(content)
}

/// Returns the paths in the file with the name, read as git reads them.
/// Each ends with a zero byte when `has_zero_bytes`, and otherwise with a line break, and can then stand in quotes.
pub fn read_paths(name: &OsStr, has_zero_bytes: bool) -> Result<Vec<Vec<u8>>, Refusal> {
    let content = read_file(name)?;
    let end = if has_zero_bytes { b'\0' } else { b'\n' };
    let mut paths = Vec::new();
    for path in content.split_inclusive(|&byte| byte == end) {
        let path = path.strip_suffix(&[end]).unwrap_or(path);
        if has_zero_bytes {
            paths.push(path.to_vec());
            continue;
        }
        let path = path.strip_suffix(b"\r").unwrap_or(path);
        let path = match path.strip_prefix(b"\"") {
            None => path.to_vec(),
            Some(quoted) => unquoted(quoted).ok_or_else(|| {
                let name = escape::text(name.as_bytes());
                Refusal::new(format!("a path in {name} has quotes that do not end"))
            })?,
        };
        paths.push(path);
    }
    Ok(paths)
}

/// Returns the path that git has put in quotes, given without the first quote.
/// It returns nothing when the text is not in that form.
fn unquoted(quoted: &[u8]) -> Option<Vec<u8>> {
    let mut path = Vec::new();
    let mut rest = quoted.strip_suffix(b"\"")?;
    loop {
        let byte;
        (byte, rest) = match rest {
            [] => return Some(path),
            [b'"', ..] => return None,
            [
                b'\\',
                a @ b'0'..=b'3',
                b @ b'0'..=b'7',
                c @ b'0'..=b'7',
                rest @ ..,
            ] => ((a - b'0') << 6 | (b - b'0') << 3 | (c - b'0'), rest),
            [b'\\', letter, rest @ ..] => (escaped_byte(*letter)?, rest),
            [b'\\'] => return None,
            [byte, rest @ ..] => (*byte, rest),
        };
        path.push(byte);
    }
}

/// Returns the byte that a letter after a backslash stands for.
fn escaped_byte(letter: u8) -> Option<u8> {
    let byte = match letter {
        b'a' => 0x07,
        b'b' => 0x08,
        b'f' => 0x0c,
        b'n' => b'\n',
        b'r' => b'\r',
        b't' => b'\t',
        b'v' => 0x0b,
        b'\\' | b'"' => letter,
        _ => return None,
    };
    Some(byte)
}

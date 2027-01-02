//! Reads what `strace` writes about the calls of a program, one line at a time.
//!
//! A program that nobody trusts chooses the names in such a line, and can write lines of its own.
//! So every text must be in hexadecimal digits, and what is not in the one form that is known counts as nothing.

/// What a line says, after the number of the process that it is about.
pub enum Entry<'a> {
    /// A call with its outcome.
    Whole(&'a [u8]),
    /// The start of a call that has not ended.
    Begun(&'a [u8]),
    /// What was missing of the call that the process had begun.
    Ended(&'a [u8]),
}

/// A call that has ended.
pub struct Call<'a> {
    pub name: &'a str,
    pub arguments: Vec<&'a [u8]>,
    pub outcome: Outcome,
}

/// How a call ended.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Outcome {
    /// It was done, and returned the number when that is a small one.
    Done(Option<u32>),
    /// Nothing lies at the path.
    Missing,
    /// The path may not be used in this way.
    Refused,
    /// It failed for another reason, or it is not known how it ended.
    Other,
}

/// What a line ends with when its call goes on.
const UNFINISHED: &[u8] = b"<unfinished ...>";

/// What a line with the rest of a call begins with, and what stands after the name of the call there.
const RESUMED: (&[u8], &[u8]) = (b"<... ", b" resumed>");

/// Returns the number of the process that the line is about, and what it says.
pub fn split_line(line: &[u8]) -> Option<(u32, Entry<'_>)> {
    let end = line.iter().position(|&byte| byte == b' ')?;
    let process = number(&line[..end])?;
    let said = line[end..].trim_ascii();
    if let Some(rest) = said.strip_prefix(RESUMED.0) {
        let after = RESUMED.1;
        let at = rest.windows(after.len()).position(|part| part == after)?;
        return Some((process, Entry::Ended(&rest[at + after.len()..])));
    }
    Some(match said.strip_suffix(UNFINISHED) {
        Some(begun) => (process, Entry::Begun(begun)),
        None => (process, Entry::Whole(said)),
    })
}

/// Returns the call in a text that holds all of it.
pub fn read_call(text: &[u8]) -> Option<Call<'_>> {
    let opening = text.iter().position(|&byte| byte == b'(')?;
    let name = str::from_utf8(&text[..opening]).ok()?;
    let is_name = |byte: u8| byte.is_ascii_lowercase() || byte.is_ascii_digit() || byte == b'_';
    if name.is_empty() || !name.bytes().all(is_name) {
        return None;
    }
    let (arguments, rest) = split_arguments(&text[opening + 1..])?;
    let outcome = rest.trim_ascii_start().strip_prefix(b"= ")?;
    Some(Call {
        name,
        arguments,
        outcome: outcome_in(outcome),
    })
}

/// Returns the arguments that stand before the closing bracket of a call, and what follows that.
fn split_arguments(text: &[u8]) -> Option<(Vec<&[u8]>, &[u8])> {
    let mut arguments = Vec::new();
    let (mut depth, mut start, mut is_quoted) = (0_usize, 0, false);
    for (at, &byte) in text.iter().enumerate() {
        match byte {
            b'"' => is_quoted = !is_quoted,
            _ if is_quoted => {}
            b'(' | b'[' | b'{' => depth += 1,
            b')' if depth == 0 => {
                arguments.push(text[start..at].trim_ascii());
                return Some((arguments, &text[at + 1..]));
            }
            b')' | b']' | b'}' => depth = depth.checked_sub(1)?,
            b',' if depth == 0 => {
                arguments.push(text[start..at].trim_ascii());
                start = at + 1;
            }
            _ => {}
        }
    }
    None
}

/// Returns the outcome that stands after the sign for it.
fn outcome_in(text: &[u8]) -> Outcome {
    let mut words = text.split(|&byte| byte == b' ');
    let first = words.next().unwrap_or_default();
    if first == b"-1" {
        return match words.next().unwrap_or_default() {
            b"ENOENT" | b"ENOTDIR" => Outcome::Missing,
            b"EACCES" | b"EPERM" | b"EROFS" => Outcome::Refused,
            _ => Outcome::Other,
        };
    }
    if first.first().is_none_or(|byte| !byte.is_ascii_digit()) {
        return Outcome::Other;
    }
    let end = first.iter().position(|byte| !byte.is_ascii_digit());
    Outcome::Done(number(&first[..end.unwrap_or(first.len())]))
}

/// Returns the number that the digits stand for.
fn number(digits: &[u8]) -> Option<u32> {
    str::from_utf8(digits).ok()?.parse().ok()
}

/// Returns the text that the argument holds, and nothing when it holds none or only a part of one.
pub fn text_of(argument: &[u8]) -> Option<Vec<u8>> {
    let inner = argument.strip_prefix(b"\"")?.strip_suffix(b"\"")?;
    decoded(inner)
}

/// Returns the path of the open file or folder that the argument names.
/// There is nothing for one that was removed since it was opened.
pub fn path_of_open(argument: &[u8]) -> Option<Vec<u8>> {
    let opening = argument.iter().position(|&byte| byte == b'<')?;
    let path = decoded(argument[opening + 1..].strip_suffix(b">")?)?;
    path.starts_with(b"/").then_some(path)
}

/// Returns the bytes of a text in which each is written as `\x` and two digits.
fn decoded(text: &[u8]) -> Option<Vec<u8>> {
    let bytes = text.chunks(4).map(|sign| match sign {
        [b'\\', b'x', digits @ ..] if digits.len() == 2 => {
            let digits = str::from_utf8(digits).ok()?;
            u8::from_str_radix(digits, 16)
                .ok()
                .filter(|&byte| byte != 0)
        }
        _ => None,
    });
    bytes.collect()
}

//! Tells a whole file in a form of another version of tenter from a damaged one,
//! for the finished list and for what is settled.

use std::ops::RangeInclusive;

use serde::Deserialize;

use crate::list::Object;

/// Why the content of a file is not taken.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum UnreadForm {
    /// The file is whole, and another version of tenter wrote it.
    OtherVersion,
    Damaged,
}

impl UnreadForm {
    /// Returns the reason in words that stand right after the name of the file.
    pub fn words(self) -> &'static str {
        match self {
            Self::OtherVersion => " was written by another version of tenter",
            Self::Damaged => " is damaged",
        }
    }
}

/// What every form in JSON has.
#[derive(Deserialize)]
struct Versioned {
    version: u64,
}

/// Returns why the content, which could not be read, is not taken.
/// `taken` holds the versions that are, and `old_name` is what `v1.1.0` called the form, which it wrote in gob.
pub(super) fn why_unread(content: &[u8], taken: RangeInclusive<u64>, old_name: &str) -> UnreadForm {
    let has_other_version = match serde_json::from_slice(content) {
        Ok(Object(Versioned { version })) => !taken.contains(&version),
        Err(_) => is_whole_gob(content, old_name),
    };
    if has_other_version {
        UnreadForm::OtherVersion
    } else {
        UnreadForm::Damaged
    }
}

/// Reports whether the content is one whole value of the type with the name, as Go's `encoding/gob` writes it.
/// The name must be shorter than 128 bytes.
fn is_whole_gob(content: &[u8], name: &str) -> bool {
    // A type that is a struct is told by its third field, whose first field begins with the name and its length.
    let named = [&[3, 1, 1, name.len() as u8], name.as_bytes()].concat();
    let mut left = content;
    let mut has_name = false;
    while let Some(mut message) = take_message(&mut left) {
        let Some(number) = take_number(&mut message) else {
            return false;
        };
        // The lowest bit is the sign, and only a message that tells a type has a negative number.
        let tells_type = number % 2 == 1;
        if !tells_type {
            return has_name && left.is_empty();
        }
        has_name |= message.starts_with(&named);
    }
    false
}

/// Takes the first message of a gob off the content, without its length. There is none when it is cut off.
fn take_message<'a>(content: &mut &'a [u8]) -> Option<&'a [u8]> {
    let length = usize::try_from(take_number(content)?).ok()?;
    let (message, rest) = content.split_at_checked(length)?;
    *content = rest;
    Some(message)
}

/// Takes the first number of a gob off the content. There is none when it is cut off or too large.
fn take_number(content: &mut &[u8]) -> Option<u64> {
    let (&first, rest) = content.split_first()?;
    if first < 128 {
        *content = rest;
        return Some(first.into());
    }
    // A larger number has the count of its bytes before it, as a negative number.
    let (bytes, rest) = rest.split_at_checked(first.wrapping_neg().into())?;
    *content = rest;
    let is_small = bytes.len() <= size_of::<u64>();
    is_small.then(|| {
        bytes
            .iter()
            .fold(0, |number, byte| number << 8 | u64::from(*byte))
    })
}

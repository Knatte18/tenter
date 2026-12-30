//! Reads the paths of a request as git does, with the signs that give a path another meaning.

use std::path::{Path, PathBuf};

use crate::look_up::clean;

/// The signs that make git match a path as a pattern.
const WILDCARDS: &[u8] = b"*?[\\";

/// A path as git takes it on its command line.
pub struct Pathspec {
    /// The path as the agent wrote it.
    pub written: Vec<u8>,
    /// What follows the signs or words that begin with a colon.
    pub text: Vec<u8>,
    /// Whether the path leaves out what it matches.
    pub excludes: bool,
    /// Whether the path starts in the top folder, and not in the working folder.
    pub is_from_top: bool,
    /// Whether a wildcard in the text stands for itself.
    pub is_literal: bool,
    /// Whether a word gives the path a meaning that its text alone does not tell.
    pub is_odd: bool,
    /// Whether a word has git match the path by the attributes of files.
    pub has_attributes: bool,
}

impl Pathspec {
    /// Returns the full path of the last folder before the first wildcard, for a path seen from `folder`,
    /// which must be full. Without a wildcard it returns the full path of all of it, and `true`.
    pub fn fixed_part(&self, folder: &Path) -> (PathBuf, bool) {
        let wildcard = self.text.iter().position(|byte| WILDCARDS.contains(byte));
        let (part, is_whole) = match wildcard.filter(|_| !self.is_literal) {
            Some(at) => {
                let slash = self.text[..at].iter().rposition(|&byte| byte == b'/');
                (&self.text[..slash.map_or(0, |slash| slash + 1)], false)
            }
            None => (self.text.as_slice(), true),
        };
        let full = if part.starts_with(b"/") {
            part.to_vec()
        } else {
            [folder.as_os_str().as_encoded_bytes(), part].join(&b'/')
        };
        (clean(&full), is_whole)
    }
}

/// Returns the path that `written` stands for.
pub fn read_pathspec(written: &[u8]) -> Pathspec {
    let mut read = Pathspec {
        written: written.to_vec(),
        text: written.to_vec(),
        excludes: false,
        is_from_top: false,
        is_literal: false,
        is_odd: false,
        has_attributes: false,
    };
    let Some(magic) = written.strip_prefix(b":") else {
        return read;
    };
    if let Some(long) = magic.strip_prefix(b"(") {
        let mut parts = long.splitn(2, |&byte| byte == b')');
        let words = parts.next().unwrap_or_default();
        read.text = parts.next().unwrap_or_default().to_vec();
        for word in words.split(|&byte| byte == b',') {
            match word {
                b"exclude" => read.excludes = true,
                b"top" => read.is_from_top = true,
                b"literal" => read.is_literal = true,
                b"glob" | b"" => {}
                _ => {
                    read.is_odd = true;
                    read.has_attributes |= word.starts_with(b"attr:");
                }
            }
        }
        return read;
    }
    let end = magic.iter().position(|byte| !b"/!^".contains(byte));
    let (signs, rest) = magic.split_at(end.unwrap_or(magic.len()));
    read.text = rest.strip_prefix(b":").unwrap_or(rest).to_vec();
    read.excludes = signs.contains(&b'!') || signs.contains(&b'^');
    read.is_from_top = signs.contains(&b'/');
    read
}

/// Returns the paths as the agent wrote them.
pub fn written_of(specs: &[Pathspec]) -> Vec<&[u8]> {
    specs.iter().map(|spec| spec.written.as_slice()).collect()
}

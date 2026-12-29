//! Reads the small files of a git folder, which can hold anything and can be of any type.

use std::fs::{self, OpenOptions};
use std::io::{ErrorKind, Read};
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};

use rustix::fs::OFlags;

/// The most bytes that are read of one file.
const MAX_SIZE: u64 = 1 << 20;

/// Returns the content of an ordinary file, and nothing for anything else and for one that is too large.
pub(super) fn read_small_file(path: &Path) -> Option<Vec<u8>> {
    // An agent can leave a pipe under the name, and opening one would otherwise wait for a writer.
    let flags = (OFlags::NOFOLLOW | OFlags::NONBLOCK).bits().cast_signed();
    let file = OpenOptions::new()
        .read(true)
        .custom_flags(flags)
        .open(path)
        .ok()?;
    if !file.metadata().ok()?.is_file() {
        return None;
    }
    let mut content = Vec::new();
    file.take(MAX_SIZE + 1).read_to_end(&mut content).ok()?;
    (content.len() as u64 <= MAX_SIZE).then_some(content)
}

/// Reports whether `path` is an ordinary file.
pub(super) fn is_file(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok_and(|found| found.is_file())
}

/// Reports whether `path` is a folder.
pub(super) fn is_folder(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok_and(|found| found.is_dir())
}

/// Reports whether anything lies at `path`, or may do so.
pub(super) fn exists(path: &Path) -> bool {
    !matches!(fs::symlink_metadata(path), Err(error) if error.kind() == ErrorKind::NotFound)
}

/// Returns the paths of the folders that lie in `folder`, sorted, and none when it cannot be read to its end.
pub(super) fn folders_in(folder: &Path) -> Vec<PathBuf> {
    let Ok(entries) = fs::read_dir(folder).and_then(Iterator::collect::<Result<Vec<_>, _>>) else {
        return Vec::new();
    };
    let mut folders: Vec<PathBuf> = entries
        .iter()
        .filter(|entry| entry.file_type().is_ok_and(|kind| kind.is_dir()))
        .map(fs::DirEntry::path)
        .collect();
    folders.sort();
    folders
}

/// Returns the last value of `core.worktree` in the content of a git config, when it is set.
pub(super) fn core_worktree(content: &[u8]) -> Option<Vec<u8>> {
    let content = without(&without_carriage_returns(content), b"\\\n");
    let mut value = None;
    let mut in_core = false;
    for line in content.split(|&byte| byte == b'\n') {
        let mut line = trim_space(line);
        if let Some(header) = line.strip_prefix(b"[") {
            let end = header.iter().position(|&byte| byte == b']');
            let (section, rest) = match end {
                Some(end) => (&header[..end], &header[end + 1..]),
                None => (header, &[][..]),
            };
            in_core = section.eq_ignore_ascii_case(b"core");
            line = trim_space(rest);
        }
        let Some(equals) = line.iter().position(|&byte| byte == b'=') else {
            continue;
        };
        if in_core && trim_space(&line[..equals]).eq_ignore_ascii_case(b"worktree") {
            value = Some(config_value(&line[equals + 1..]));
        }
    }
    value
}

/// Returns the content with each line ending of two bytes made a single newline.
fn without_carriage_returns(content: &[u8]) -> Vec<u8> {
    let mut kept = Vec::with_capacity(content.len());
    let mut bytes = content.iter().copied().peekable();
    while let Some(byte) = bytes.next() {
        if byte != b'\r' || bytes.peek() != Some(&b'\n') {
            kept.push(byte);
        }
    }
    kept
}

/// Returns the content without the places where the two bytes of `pair` stand, taken from left to right.
fn without(content: &[u8], pair: &[u8; 2]) -> Vec<u8> {
    let mut kept = Vec::with_capacity(content.len());
    let mut at = 0;
    while at < content.len() {
        if content[at..].starts_with(pair) {
            at += pair.len();
        } else {
            kept.push(content[at]);
            at += 1;
        }
    }
    kept
}

/// Returns the text without the white space of Unicode around it. A byte that is no part of UTF-8 is none.
fn trim_space(text: &[u8]) -> &[u8] {
    let mut start = text.len();
    let mut end = 0;
    let mut at = 0;
    for chunk in text.utf8_chunks() {
        for (offset, character) in chunk.valid().char_indices() {
            if !character.is_whitespace() {
                start = start.min(at + offset);
                end = at + offset + character.len_utf8();
            }
        }
        at += chunk.valid().len();
        if !chunk.invalid().is_empty() {
            start = start.min(at);
            at += chunk.invalid().len();
            end = at;
        }
    }
    &text[start.min(end)..end]
}

/// Returns the value that `text` stands for in a git config, without quotes and comments.
fn config_value(text: &[u8]) -> Vec<u8> {
    let mut value = Vec::new();
    let mut in_quotes = false;
    // The length of the value without the spaces that end it outside quotes.
    let mut kept = 0;
    let mut bytes = trim_space(text).iter().copied();
    while let Some(mut byte) = bytes.next() {
        match byte {
            b'"' => {
                in_quotes = !in_quotes;
                continue;
            }
            b'#' | b';' if !in_quotes => break,
            b'\\' => {
                if let Some(escaped) = bytes.next() {
                    byte = match escaped {
                        b'n' => b'\n',
                        b't' => b'\t',
                        b'b' => 0x08,
                        other => other,
                    };
                }
            }
            _ => {}
        }
        value.push(byte);
        if in_quotes || byte != b' ' && byte != b'\t' {
            kept = value.len();
        }
    }
    value.truncate(kept);
    value
}

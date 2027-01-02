//! Reads the network log of a camp, which another program writes: one file for each day, with one line for each entry.
//!
//! The form is described in `docs/design/rust.md`.

use std::collections::BTreeMap;
use std::fs::File;
use std::io::{self, BufRead, BufReader, Read};
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use jiff::Timestamp;
use jiff::civil::Date;
use rustix::fs::{CWD, Dir, Mode, OFlags, openat};
use rustix::io::Errno;
use serde::de::Error;
use serde::{Deserialize, Deserializer};

use crate::list::Object;

/// The most bytes of a line that is read. No line that tenter writes comes near it.
const LONGEST_LINE: u64 = 1 << 16;

/// One line of the log: a request, a count of requests, or a note that the file of the day is full.
/// A text that the line does not have is empty.
#[derive(Debug, PartialEq, Eq, Deserialize)]
pub struct Line {
    #[serde(deserialize_with = "timestamp")]
    pub time: Timestamp,
    /// Where the program of the tent was started, seen from the folder that the camp covers, or a full path.
    #[serde(default)]
    pub folder: String,
    /// The name that the camp has given the tent. A line that an earlier version wrote has none.
    #[serde(default)]
    pub tent: String,
    /// The address of the request, with its port when that is not 443.
    #[serde(default)]
    pub address: String,
    #[serde(default)]
    pub method: String,
    #[serde(default)]
    pub path: String,
    /// What happened to the request.
    #[serde(default)]
    pub outcome: String,
    /// How many more requests there were like this one in the same minute, and 0 for the line of the first.
    #[serde(default)]
    pub count: u64,
    /// How many requests have no line of their own, by outcome. The line then has no request.
    pub counts: Option<BTreeMap<String, u64>>,
    /// Whether the requests of the rest of the day are only counted.
    #[serde(rename = "full", default)]
    pub is_full: bool,
}

/// Why a part of the log cannot be read. The text can hold any bytes.
#[derive(Debug)]
pub struct Fault {
    pub text: Vec<u8>,
}

impl Fault {
    /// Returns the fault that puts the words after the path.
    fn about(path: &Path, words: &str) -> Self {
        let text = [path.as_os_str().as_bytes(), words.as_bytes()].concat();
        Self { text }
    }
}

/// Reports whether the outcome of a request is a refusal.
pub fn is_refused(outcome: &str) -> bool {
    outcome.starts_with("refused")
}

/// Reports whether the outcome is that of a request that was open, whether its address answered or not.
pub fn is_sent_on(outcome: &str) -> bool {
    matches!(outcome, "let through" | "not reached")
}

/// Reports whether the outcome is the refusal of an address that a line under `network` would open.
pub fn is_opened_by_line(outcome: &str) -> bool {
    outcome == "refused, not listed"
}

/// Gives each line of the log in the folder to `take`, oldest first. A missing folder has none.
/// For a folder, a file or a line that cannot be read, it gives a fault in the place of a line, and goes on.
/// A link in the place of the folder or of a file is not followed.
/// It stops at the first error that `take` returns, and returns that.
pub fn read(
    folder: &Path,
    mut take: impl FnMut(Result<Line, Fault>) -> io::Result<()>,
) -> io::Result<()> {
    let flags = OFlags::RDONLY | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    let opened = match openat(CWD, folder, flags, Mode::empty()) {
        Err(Errno::NOENT) => return Ok(()),
        Err(Errno::NOTDIR | Errno::LOOP) => {
            let words = " must be a folder, and not a link or a file: remove it";
            return take(Err(Fault::about(folder, words)));
        }
        Err(error) => return take(Err(unread(folder, error.into()))),
        Ok(opened) => File::from(opened),
    };
    let names = match names_of_days(&opened) {
        Err(error) => return take(Err(unread(folder, error))),
        Ok(names) => names,
    };
    for name in names {
        let path = folder.join(&name);
        match open_ordinary(&opened, &name, &path) {
            Err(fault) => take(Err(fault))?,
            Ok(file) => read_lines(file, &path, &mut take)?,
        }
    }
    Ok(())
}

/// Returns the names of the log's files in the open folder, those of the oldest days first.
fn names_of_days(folder: &File) -> io::Result<Vec<String>> {
    let mut names = Vec::new();
    for entry in Dir::read_from(folder)? {
        let entry = entry?;
        if let Ok(name) = entry.file_name().to_str()
            && is_day(name)
        {
            names.push(name.to_owned());
        }
    }
    names.sort();
    Ok(names)
}

/// Reports whether the name is that of the file for a day.
fn is_day(name: &str) -> bool {
    let day = name
        .strip_prefix("network-")
        .and_then(|rest| rest.strip_suffix(".log"));
    day.is_some_and(|day| {
        let signs = day.bytes().enumerate();
        let has_form = day.len() == "2000-01-01".len()
            && signs.into_iter().all(|(at, sign)| match at {
                4 | 7 => sign == b'-',
                _ => sign.is_ascii_digit(),
            });
        has_form && day.parse::<Date>().is_ok()
    })
}

/// Opens the ordinary file with the name in the open folder. It refuses a link, and does not wait for a pipe.
fn open_ordinary(folder: &File, name: &str, path: &Path) -> Result<File, Fault> {
    let not_ordinary = || Fault::about(path, " must be an ordinary file: remove it");
    let flags = OFlags::RDONLY | OFlags::NOFOLLOW | OFlags::NONBLOCK | OFlags::CLOEXEC;
    let file = match openat(folder, name, flags, Mode::empty()) {
        Err(Errno::LOOP | Errno::NXIO) => return Err(not_ordinary()),
        opened => File::from(opened.map_err(|error| unread(path, error.into()))?),
    };
    let found = file.metadata().map_err(|error| unread(path, error))?;
    if !found.is_file() {
        return Err(not_ordinary());
    }
    Ok(file)
}

/// Gives each line of the file to `take`, and a fault for the rest of a file that cannot be read to its end.
fn read_lines(
    file: File,
    path: &Path,
    take: &mut impl FnMut(Result<Line, Fault>) -> io::Result<()>,
) -> io::Result<()> {
    let mut file = BufReader::new(file);
    let mut text = Vec::new();
    for number in 1_u64.. {
        text.clear();
        match file
            .by_ref()
            .take(LONGEST_LINE)
            .read_until(b'\n', &mut text)
        {
            Err(error) => return take(Err(unread(path, error))),
            Ok(0) => break,
            Ok(_) => {}
        }
        if text.len() as u64 == LONGEST_LINE && !text.ends_with(b"\n") {
            let words = format!(":{number} is too long, so the rest of the file is not read");
            return take(Err(Fault::about(path, &words)));
        }
        let line = serde_json::from_slice(&text)
            .map(|Object(line)| line)
            .map_err(|error| Fault::about(path, &format!(":{number} cannot be read: {error}")));
        take(line)?;
    }
    Ok(())
}

/// Returns the fault for a folder or a file that the kernel gives an error about.
fn unread(path: &Path, error: io::Error) -> Fault {
    Fault::about(path, &format!(" cannot be read: {error}"))
}

/// Reads a time in the form of RFC 3339.
fn timestamp<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Timestamp, D::Error> {
    let written = String::deserialize(deserializer)?;
    written.parse().map_err(D::Error::custom)
}

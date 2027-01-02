//! Keeps what an agent could have written away from the commands that tenter starts outside the tents.
//! It checks the program of a command, takes folders out of the `PATH` of one that renews a login or pushes,
//! and tells whether an agent could have written a file that such a command reads.

use std::fs::{self, File};
use std::io::Read;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::sync::Arc;

use super::lines::{Gathered, text};
use super::look_up::{
    Found, as_path, clean, find_program, full_folders, is_dead_end, join, list_folder, look_up,
    parent, reached_before,
};
use super::making::{Refused, position_text};
use crate::finished::{Kind, List, Place};
use crate::list::Text;
use crate::policy::Position;

/// The most programs that the first lines of files lead through, as in the kernel.
const MOST_FIRST_LINES: usize = 5;

/// The most bytes of a file that the kernel looks at for a first line.
const LONGEST_FIRST_LINE: u64 = 256;

/// A tent whose agent can write in the places that its list opens for it.
pub struct Writer<'a> {
    pub list: &'a List,
    /// The words that say which live tent it is. A tent that is about to be made has none.
    pub tent: Option<&'a [u8]>,
}

/// A place that a tent opens for writing.
struct Opening<'a> {
    tent: Option<&'a [u8]>,
    place: &'a Place,
}

impl Opening<'_> {
    /// Returns the words that say which place it is and who opens it.
    fn text(&self) -> Vec<u8> {
        let path = self.place.path.as_bytes();
        let Some(tent) = self.tent else {
            return [path, b", which the line opens for writing"].concat();
        };
        let mut text = [path, b", which ", tent, b", opens for writing"].concat();
        if let Some(decider) = &self.place.decider {
            text.extend(b" (");
            text.extend(decider.file.as_bytes());
            text.extend(format!(":{})", decider.line).as_bytes());
        }
        text
    }
}

/// Why a command cannot be started outside the tents.
pub enum Unfit {
    /// An agent could replace what the command starts, through the place that the line at `decider` opens.
    Replaceable {
        decider: Option<Position>,
        reason: Vec<u8>,
    },
    /// Its program cannot be started.
    Unstartable(Vec<u8>),
}

impl Unfit {
    /// Returns the reason in words. A path in it need not be valid text.
    pub fn into_reason(self) -> Vec<u8> {
        match self {
            Self::Replaceable { reason, .. } | Self::Unstartable(reason) => reason,
        }
    }
}

/// Returns the full path of the program that a command begins with, before any link is followed.
/// It is looked up in `outside_path`, a value of `PATH`, when the word is a name.
pub fn find_command(word: &[u8], outside_path: &[u8]) -> Option<PathBuf> {
    let path = as_path(word);
    let (folders, name) = match (path.is_absolute(), path.file_name()) {
        (true, Some(name)) => (vec![clean(parent(word))], name),
        _ => (full_folders(outside_path), path.as_os_str()),
    };
    find_program(&folders, name)
}

/// Returns the full path that the program which a command begins with is started by.
/// The error says why an agent of one of the writers could replace what the command starts, or why it cannot be started.
/// The program is looked up in `outside_path`, a value of `PATH`, when the word is a name.
/// `purpose` says what tenter starts it for, as in `renew a login`.
pub fn check_program(
    word: &Text,
    outside_path: &[u8],
    writers: &[Writer],
    purpose: &str,
) -> Result<PathBuf, Unfit> {
    let command = word.as_bytes();
    let unstartable = |end: &[u8]| Unfit::Unstartable([command, end].concat());
    let Some(program) = find_command(command, outside_path) else {
        return Err(unstartable(b" is not a program on this machine"));
    };
    let failed = |path: &[u8], error: std::io::Error| {
        Unfit::Unstartable([path, format!(": {error}").as_bytes()].concat())
    };
    let mut way = program.as_os_str().as_bytes().to_vec();
    let mut found = look_up(&program).map_err(|error| failed(&way, error))?;
    for _ in 0..MOST_FIRST_LINES {
        if let Some(opening) = opening_of(&way, &found, writers) {
            return Err(replaceable(&way, &opening, purpose));
        }
        let Some(interpreter) = interpreter_of(&found.path)? else {
            return Ok(program);
        };
        found = look_up(as_path(&interpreter)).map_err(|error| failed(&interpreter, error))?;
        if !found.exists {
            let reason: [&[u8]; 5] = [
                b"the first line of ",
                &way,
                b" names ",
                &interpreter,
                b", which is not on this machine",
            ];
            return Err(Unfit::Unstartable(reason.concat()));
        }
        way = interpreter;
    }
    Err(unstartable(
        b" is run by too many programs, one after the other",
    ))
}

/// Returns why an agent could replace what lies at the way, since a tent opens it for writing.
fn replaceable(way: &[u8], opening: &Opening, purpose: &str) -> Unfit {
    let reason: [&[u8]; 6] = [
        b"tenter starts ",
        way,
        b" outside the tents to ",
        purpose.as_bytes(),
        b", and an agent could replace it, since it lies in ",
        &opening.text(),
    ];
    let decider = opening.place.decider.as_ref().map(|position| Position {
        file: Arc::from(position.file.as_bytes()),
        line: position.line as usize,
    });
    Unfit::Replaceable {
        decider,
        reason: reason.concat(),
    }
}

/// Returns the full path of the program that the first line of the file names, and nothing when it names none.
fn interpreter_of(file: &[u8]) -> Result<Option<Vec<u8>>, Unfit> {
    let mut start = Vec::new();
    File::open(as_path(file))
        .and_then(|opened| opened.take(LONGEST_FIRST_LINE).read_to_end(&mut start))
        .map_err(|error| Unfit::Unstartable([file, format!(": {error}").as_bytes()].concat()))?;
    let Some(line) = start.strip_prefix(b"#!") else {
        return Ok(None);
    };
    let line = line.split(|&byte| byte == b'\n').next().unwrap_or_default();
    let word = line
        .split(|&byte| matches!(byte, b' ' | b'\t' | 0))
        .find(|word| !word.is_empty());
    match word.filter(|word| word.starts_with(b"/")) {
        Some(word) => Ok(Some(word.to_vec())),
        None => {
            let reason: [&[u8]; 3] = [
                b"the first line of ",
                file,
                b" names no program by its full path",
            ];
            Err(Unfit::Unstartable(reason.concat()))
        }
    }
}

/// Says why an agent of one of the writers could have written what is read at the full path,
/// and nothing when none could.
pub fn why_file_writable(path: &Path, writers: &[Writer]) -> Option<Vec<u8>> {
    let found = match look_up(path) {
        Ok(found) => found,
        Err(error) => return Some(format!("it cannot be looked up: {error}").into_bytes()),
    };
    let opening = opening_of(path.as_os_str().as_bytes(), &found, writers)?;
    Some([b"it leads to or through ".as_slice(), &opening.text()].concat())
}

/// Returns the value of `PATH` without the folders in which an agent could have put a program.
/// Each of those is returned beside it once, with the reason.
pub fn clean_path(value: &[u8], writers: &[Writer]) -> (Vec<u8>, Vec<Vec<u8>>) {
    let mut kept: Vec<&[u8]> = Vec::new();
    let mut taken_out = Vec::new();
    // Splitting an empty value would give one folder.
    if value.is_empty() {
        return (Vec::new(), taken_out);
    }
    for folder in value.split(|&byte| byte == b':') {
        match why_unsafe(folder, writers) {
            None => kept.push(folder),
            Some(reason) => {
                let text = [b"\"", folder, b"\", since ", &reason].concat();
                if !taken_out.contains(&text) {
                    taken_out.push(text);
                }
            }
        }
    }
    (kept.join(&b':'), taken_out)
}

/// Says why a program that is found in the folder could be one that an agent wrote, and nothing when it cannot be.
fn why_unsafe(folder: &[u8], writers: &[Writer]) -> Option<Vec<u8>> {
    if !folder.starts_with(b"/") {
        return Some(b"it is no full path".to_vec());
    }
    let found = match look_up(as_path(folder)) {
        Ok(found) => found,
        Err(error) => return Some(format!("it cannot be looked up: {error}").into_bytes()),
    };
    if let Some(opening) = opening_of(folder, &found, writers) {
        return Some([b"it leads to or through ".as_slice(), &opening.text()].concat());
    }
    if !found.exists {
        return None;
    }
    for writer in writers {
        let opened = writer.list.widest.iter().find(|place| {
            let path = place.path.as_bytes();
            place.kind == Kind::Write
                && parent(path) == found.path
                && !fs::symlink_metadata(as_path(path)).is_ok_and(|about| about.is_dir())
        });
        if let Some(place) = opened {
            let tent = writer.tent;
            return Some([b"it holds ".as_slice(), &Opening { tent, place }.text()].concat());
        }
    }
    let mut entries = match list_folder(&found.path) {
        Ok(entries) => entries,
        Err(error) => return Some(format!("it cannot be listed: {error}").into_bytes()),
    };
    entries.retain(|(_, kind)| kind.is_symlink());
    entries.sort_by(|(one, _), (other, _)| one.cmp(other));
    entries
        .iter()
        .find_map(|(name, _)| why_link_unsafe(&join(&found.path, name), writers))
}

/// Says why the link at the path could lead to what an agent wrote, now or later, and nothing when it cannot.
fn why_link_unsafe(path: &[u8], writers: &[Writer]) -> Option<Vec<u8>> {
    let because = |reason: &[u8]| Some([b"the link ", path, b" in it ", reason].concat());
    let found = match look_up(as_path(path)) {
        Ok(found) => found,
        Err(error) if is_dead_end(&error) => {
            return because(b"leads to nothing that can be looked up");
        }
        // What lies behind a name that is closed to this user is out of reach for an agent too, but for the name itself.
        Err(error) => match reached_before(&error) {
            Some(found) => found,
            None => return because(format!("cannot be looked up: {error}").as_bytes()),
        },
    };
    let opening = opening_of(path, &found, writers)?;
    because(&[b"leads to or through ".as_slice(), &opening.text()].concat())
}

/// Returns a place that one of the writers can write in,
/// and that the way along `path` to what was found leads into or through.
fn opening_of<'a>(path: &[u8], found: &Found, writers: &[Writer<'a>]) -> Option<Opening<'a>> {
    let mut ways = vec![found.path.clone()];
    ways.extend(folders_left_in(b"/", path));
    for link in &found.links {
        ways.push(link.path.clone());
        ways.extend(folders_left_in(parent(&link.path), &link.target));
    }
    writers.iter().find_map(|&Writer { list, tent }| {
        let place = ways.iter().find_map(|way| list.open_for_writing(way))?;
        Some(Opening { tent, place })
    })
}

/// Returns the looked-up path of each folder that `path`, seen from `folder`, goes into and leaves by a `..`.
/// An agent that can replace such a folder by a link decides where the `..` leads.
fn folders_left_in(folder: &[u8], path: &[u8]) -> Vec<Vec<u8>> {
    let folder: &[u8] = if path.starts_with(b"/") { b"/" } else { folder };
    let parts: Vec<&[u8]> = path.split(|&byte| byte == b'/').collect();
    let left = (1..parts.len()).filter(|&at| parts[at] == b".." && parts[at - 1] != b"..");
    left.filter_map(|at| {
        // Joined as text, since a cleaned path would drop a .. together with a link before it.
        let above = [folder, &parts[..at].join(&b'/')].join(&b'/');
        look_up(as_path(&above)).ok().map(|found| found.path)
    })
    .collect()
}

impl Gathered<'_> {
    /// Refuses a `renew` line whose program an agent in a tent of the list could replace.
    /// It warns about one whose program cannot be started, since the login is then not renewed.
    pub fn check_renewals(&mut self, list: &List) -> Result<(), Refused> {
        let mut warnings = Vec::new();
        for entry in &self.entries {
            let renew = entry
                .rules
                .login
                .as_ref()
                .and_then(|login| login.renew.as_ref());
            let Some(renew) = renew else {
                continue;
            };
            let program = text(renew[0].as_bytes());
            let writer = Writer { list, tent: None };
            let outside_path = list.outside_path.as_bytes();
            match check_program(&program, outside_path, &[writer], "renew a login") {
                Ok(_) => {}
                Err(Unfit::Replaceable { decider, reason }) => {
                    return Err(match decider {
                        Some(decider) => decider.refuse(reason).into(),
                        None => Refused::without_line(&reason),
                    });
                }
                Err(Unfit::Unstartable(reason)) => {
                    let start = format!("the login for {} is not renewed (", entry.host);
                    let opener = position_text(Some(&entry.position));
                    let warning: [&[u8]; 4] = [start.as_bytes(), &opener, b"): ", &reason];
                    warnings.push(warning.concat());
                }
            }
        }
        for warning in warnings {
            self.warn(warning);
        }
        Ok(())
    }
}

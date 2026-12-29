//! Keeps what an agent could have written away from the command that renews a login.

use std::fs::File;
use std::io::Read;
use std::os::unix::ffi::OsStrExt;
use std::sync::Arc;

use super::lines::{Gathered, text};
use super::look_up::{Found, as_path, clean, find_program, full_folders, look_up, parent};
use super::making::{Refused, position_text};
use crate::finished::{List, Place};
use crate::list::Text;
use crate::policy::Position;

/// The most programs that the first lines of files lead through, as in the kernel.
const MOST_FIRST_LINES: usize = 5;

/// The most bytes of a file that the kernel looks at for a first line.
const LONGEST_FIRST_LINE: u64 = 256;

/// Why the command that renews a login cannot be used.
pub enum Unfit {
    /// An agent could replace what the command starts, through the place that the line at `decider` opens.
    Replaceable {
        decider: Option<Position>,
        reason: Vec<u8>,
    },
    /// Its program cannot be started.
    Unstartable(Vec<u8>),
}

/// Reports why an agent in a tent of the list could replace what the command starts, or why it cannot be started.
/// The command has at least one word, and its program is looked up in `outside_path`, a value of `PATH`,
/// when the word is a name.
pub fn check_program(renew: &[Text], outside_path: &[u8], list: &List) -> Result<(), Unfit> {
    let command = renew[0].as_bytes();
    let path = as_path(command);
    let (folders, name) = match (path.is_absolute(), path.file_name()) {
        (true, Some(name)) => (vec![clean(parent(command))], name),
        _ => (full_folders(outside_path), path.as_os_str()),
    };
    let unstartable = |end: &[u8]| Unfit::Unstartable([command, end].concat());
    let Some(program) = find_program(&folders, name) else {
        return Err(unstartable(b" is not a program on this machine"));
    };
    let failed = |path: &[u8], error: std::io::Error| {
        Unfit::Unstartable([path, format!(": {error}").as_bytes()].concat())
    };
    let mut way = program.as_os_str().as_bytes().to_vec();
    let mut found = look_up(&program).map_err(|error| failed(&way, error))?;
    for _ in 0..MOST_FIRST_LINES {
        if let Some(place) = opening_of(&way, &found, list) {
            return Err(replaceable(&way, place));
        }
        let Some(interpreter) = interpreter_of(&found.path)? else {
            return Ok(());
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

/// Returns why an agent could replace what lies at the way, since the place opens it for writing.
fn replaceable(way: &[u8], place: &Place) -> Unfit {
    let reason: [&[u8]; 5] = [
        b"tenter starts ",
        way,
        b" outside the tents to renew a login, and an agent could replace it, since it lies in ",
        place.path.as_bytes(),
        b", which the line opens for writing",
    ];
    let decider = place.decider.as_ref().map(|position| Position {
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

/// Returns a place that the list opens for writing, and that the way along `path` to what was found
/// leads into or through.
fn opening_of<'a>(path: &[u8], found: &Found, list: &'a List) -> Option<&'a Place> {
    let mut ways = vec![found.path.clone()];
    ways.extend(folders_left_in(b"/", path));
    for link in &found.links {
        ways.push(link.path.clone());
        ways.extend(folders_left_in(parent(&link.path), &link.target));
    }
    ways.iter().find_map(|way| list.open_for_writing(way))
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
            let renew: Vec<Text> = renew.iter().map(|word| text(word.as_bytes())).collect();
            match check_program(&renew, list.outside_path.as_bytes(), list) {
                Ok(()) => {}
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

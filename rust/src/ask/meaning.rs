//! Says in plain words what a line would open, and whether that is open already.

use std::ffi::OsStr;
use std::fs;
use std::os::unix::fs::FileTypeExt;

use super::{Bounds, Line, Opens};
use crate::finished::Kind;
use crate::look_up::{as_path, clean, find_program, full_folders, is_folder, look_up};

/// What follows the name of a path that a line under write cannot open for writing.
const HELD_TO_READING: &str = " stays closed for writing: the policy or one of its packs opens it only for reading, \
                               which wins over this line, so a yes opens nothing";

impl Bounds {
    /// Returns why a yes to a line under write would open nothing, when the policy holds its path to reading.
    pub fn why_held_to_reading(&self, line: &Line) -> Option<String> {
        if !matches!(line.opens, Opens::Writing) {
            return None;
        }
        let value = line.value();
        let found = look_up(&clean(&self.full_path(value))).ok()?;
        let is_held = self.closing.holds_to_reading(&found.path);
        is_held.then(|| format!("{value}{HELD_TO_READING}"))
    }

    /// Returns why a yes to a line under read would take writing away: its path leads through a link
    /// to a place that is open for writing. The words can hold the names of files as they are.
    pub fn why_takes_writing(&self, line: &Line) -> Option<Vec<u8>> {
        if !matches!(line.opens, Opens::Reading) || self.opened_already(line).is_some() {
            return None;
        }
        let value = line.value();
        let found = look_up(&clean(&self.full_path(value))).ok()?;
        // A line under read that opens nothing, such as one for a socket, takes nothing away.
        if self.open.decide(&found.path)?.kind != Kind::Write
            || self.why_no_line_opens(&found.path, false).is_some()
        {
            return None;
        }
        let place = self.seen_from_home(&found.path);
        let words = [
            value.as_bytes(),
            b" leads to ",
            &place,
            b", which is open for writing already, and this line would win over that and close it \
              for writing, so a yes changes nothing: an agent can use ",
            &place,
            b" by that path",
        ];
        Some(words.concat())
    }

    /// Returns in what way that which the line would open is open already, and nothing when it is not.
    /// The words follow the value of the line. The line must be one that an agent can ask for.
    pub fn opened_already(&self, line: &Line) -> Option<&'static str> {
        let is_open = match &line.opens {
            Opens::Address { host, port } => self.open.opens_address(host.as_bytes(), *port),
            Opens::Program => self.has_program(line.value()),
            Opens::Reading => return self.path_opened_already(line.value(), false),
            Opens::Writing => return self.path_opened_already(line.value(), true),
        };
        is_open.then_some("is open already")
    }

    /// Returns in one or two sentences what a yes to the line does, for a user who does not know the policy.
    /// They can hold the names of files as they are.
    pub fn meaning(&self, line: &Line) -> Vec<u8> {
        let value = line.value();
        if let Some(words) = self.opened_already(line) {
            let words = format!(
                "{value} {words}, so a yes adds nothing. An agent that lacks it must be started again."
            );
            return words.into_bytes();
        }
        if let Some(mut why) = self.why_takes_writing(line) {
            why.push(b'.');
            return why;
        }
        match &line.opens {
            Opens::Address { host, port } => {
                let port = if value.contains(':') {
                    format!(" on port {port}")
                } else {
                    String::new()
                };
                let does = format!("reach {host} and every name below it{port}");
                lets_agents(does.as_bytes())
            }
            Opens::Program => {
                let folders = full_folders(self.open.outside_path.as_bytes());
                if find_program(&folders, OsStr::new(value)).is_none() {
                    let words = format!(
                        "No program {value} is found in PATH now, so a yes opens nothing until there is one \
                         and the agents of this camp are started again."
                    );
                    return words.into_bytes();
                }
                let mut outside = self.open.outside.iter();
                if outside.any(|command| {
                    !command.is_git_doorman() && command.name.as_bytes() == value.as_bytes()
                }) {
                    let words = format!(
                        "A yes lets the agents of this camp run {value} by its full path, \
                         once they are started again. The name alone goes on running the command under outside."
                    );
                    return words.into_bytes();
                }
                lets_agents(format!("run {value}").as_bytes())
            }
            Opens::Reading => self.meaning_of_path(value, false),
            Opens::Writing => self.meaning_of_path(value, true),
        }
    }

    /// Returns the full path with a `~` in place of the home folder, when it lies there.
    pub fn seen_from_home(&self, path: &[u8]) -> Vec<u8> {
        let homes = self.homes.iter().filter(|home| home.len() > 1);
        let mut rests = homes.filter_map(|home| path.strip_prefix(home.as_slice()));
        match rests.find(|rest| rest.is_empty() || rest.starts_with(b"/")) {
            Some(rest) => [b"~", rest].concat(),
            None => path.to_vec(),
        }
    }

    /// Returns what a yes to the path does. The path must be open neither way that is asked for.
    fn meaning_of_path(&self, value: &str, is_writing: bool) -> Vec<u8> {
        let written = clean(&self.full_path(value)).into_os_string();
        let written = written.into_encoded_bytes();
        let Ok(found) = look_up(as_path(&written)) else {
            return format!("{value} cannot be looked up now.").into_bytes();
        };
        let mut name = value.as_bytes().to_vec();
        let place = self.seen_from_home(&found.path);
        let leads_elsewhere = place != self.seen_from_home(&written);
        if leads_elsewhere {
            name.extend([b", which leads to ", place.as_slice()].concat());
        }
        let comma: &[u8] = if leads_elsewhere { b"," } else { b"" };
        if let Some(why) = self.why_no_line_opens(&found.path, is_writing) {
            return [&name, comma, why, b"."].concat();
        }
        if !found.exists {
            let then: &[u8] = if is_writing {
                b" does not exist now. After a yes, tenter makes a folder there, \
                  which the agents of this camp can read and change once they are started again."
            } else {
                b" does not exist now, so a yes opens nothing until it does \
                  and the agents of this camp are started again."
            };
            return [&name, comma, then].concat();
        }
        let does: &[u8] = if is_writing {
            b"read and change "
        } else {
            b"read "
        };
        let inside: &[u8] = if is_folder(&found.path) {
            b" and what lies in it"
        } else {
            b""
        };
        lets_agents(&[does, &name, comma, inside].concat())
    }

    /// Returns why no line under read, or under write when writing is asked for, opens the looked-up path,
    /// in words that follow its name. There is nothing when such a line does open it.
    fn why_no_line_opens(&self, path: &[u8], is_writing: bool) -> Option<&'static [u8]> {
        if is_writing && self.closing.holds_to_reading(path) {
            return Some(HELD_TO_READING.as_bytes());
        }
        let place = self.open.decide(path);
        if place.is_some_and(|place| place.kind == Kind::PutIn) {
            return Some(
                b" is a file that a pack puts in: each tent has one of its own there, \
                  and a yes does not change that",
            );
        }
        let is_socket =
            fs::symlink_metadata(as_path(path)).is_ok_and(|about| about.file_type().is_socket());
        is_socket.then_some(
            b" is a socket, and a line under read or write opens none, so a yes opens nothing: \
              sockets takes the folder that it lies in",
        )
    }

    /// Reports whether the tent has a program with the name that it can start.
    fn has_program(&self, name: &str) -> bool {
        let mut listed = self.open.programs.iter();
        listed.any(|program| program.name.as_bytes() == name.as_bytes())
            || self.open.program_in_search_path(name.as_bytes()).is_some()
    }

    /// Returns in what way the path is open already, for reading or for writing too, and nothing when it is not.
    fn path_opened_already(&self, value: &str, is_writing: bool) -> Option<&'static str> {
        let found = look_up(as_path(&self.full_path(value))).ok()?;
        if !self.open.has_links(&found) {
            return None;
        }
        let is_open = match self.open.decide(&found.path).map(|place| place.kind) {
            Some(Kind::Write) => true,
            Some(Kind::Read | Kind::Locked | Kind::Sockets) => !is_writing,
            _ => false,
        };
        if is_open && found.exists {
            return Some("is open already");
        }
        if is_open {
            return Some("is open already, and nothing exists there");
        }
        let is_narrowed = is_writing && self.open.open_for_writing(&found.path).is_some();
        is_narrowed.then_some(
            "is open for writing in the policy already, and closed for it here by the --write of tenter run",
        )
    }
}

/// Returns the sentence that says what the agents can do after a yes.
fn lets_agents(does: &[u8]) -> Vec<u8> {
    let start = b"A yes lets the agents of this camp ".as_slice();
    [start, does, b", once they are started again."].concat()
}

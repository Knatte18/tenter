//! Looks up the login files, and refuses every line that would let the tent reach one.
//! It also gathers the entries with a login as they are written.

use std::fs;
use std::io::ErrorKind;
use std::os::unix::fs::MetadataExt;

use rustix::process::geteuid;

use super::levels::Level;
use super::lines::{Gathered, Source, UsedLink, matches, text};
use super::look_up::{as_path, explain, join, look_up, names, parent};
use super::making::{Refused, position_text};
use super::sources::Sources;
use crate::finished::WrittenLogin;
use crate::list::is_covered;
use crate::policy::{self, Key, Lines, PathLine, Position};

/// The file of a login that a line names.
pub struct LoginFile<'a> {
    line: &'a PathLine,
    /// Looked up, and the file need not exist.
    pub path: Vec<u8>,
}

/// A missing path that a line would open, and that has no rule.
pub struct MissingHit {
    pub path: Vec<u8>,
    pub from: Source,
    /// Whether the line opens no file.
    pub only_folders: bool,
}

/// A line with a `*` that opens what it matches.
pub struct StarredLine {
    pub from: Source,
    /// The looked-up path of the folder before the first name with a `*`.
    pub folder: Vec<u8>,
    /// The names of the line from that one on.
    pub names: Vec<Vec<u8>>,
    /// Whether the line opens no file.
    pub only_folders: bool,
}

impl StarredLine {
    /// Returns the path that the line would open to reach the file at `path`, which is the file or a folder above it,
    /// and nothing for a file that the line does not reach.
    fn opened(&self, path: &[u8]) -> Option<Vec<u8>> {
        if path == self.folder || !is_covered(path, &self.folder) {
            return None;
        }
        let below: Vec<&[u8]> = names(&path[self.folder.len()..]).collect();
        let count = self.names.len();
        if below.len() < count || self.only_folders && below.len() == count {
            return None;
        }
        let fits = self
            .names
            .iter()
            .zip(&below)
            .enumerate()
            .all(|(at, (pattern, &name))| {
                // A * matches no .git but as the last name.
                let is_passed_over = name == b".git" && at + 1 < count && pattern.contains(&b'*');
                !is_passed_over && matches(pattern, name)
            });
        let reached = below[..count]
            .iter()
            .fold(self.folder.clone(), |folder, name| join(&folder, name));
        fits.then_some(reached)
    }
}

/// Returns each entry with a login in the policy and the packs, as it is written, with the variables of its file.
/// The order of what a list or a map holds makes no two entries differ.
pub fn written_logins(sources: &Sources) -> Vec<WrittenLogin> {
    let files = [&sources.policy.lines]
        .into_iter()
        .chain(sources.packs.iter().map(|pack| &pack.lines));
    let mut logins = Vec::new();
    for lines in files {
        let environment = written_environment(lines);
        let entries = lines.entries.iter();
        logins.extend(entries.filter_map(|entry| written_login(entry, &environment)));
    }
    logins
}

/// Returns the lines that a file has under `env`, sorted.
fn written_environment(lines: &Lines) -> Vec<String> {
    let mut environment: Vec<String> = lines
        .env
        .iter()
        .map(|variable| match &variable.value {
            Some(value) => format!("{}={value}", variable.name),
            None => variable.name.clone(),
        })
        .collect();
    environment.sort();
    environment
}

/// Returns the entry as the list holds it, when it has a login.
fn written_login(entry: &policy::Entry, environment: &[String]) -> Option<WrittenLogin> {
    let login = entry.login.as_ref()?;
    let mut rules = vec![match &entry.trust {
        Some(trust) => format!("trust: {trust}"),
        None => format!("via: {}", entry.variable.as_deref().unwrap_or_default()),
    }];
    let mut allowed: Vec<String> = entry
        .allow
        .iter()
        .map(|request| format!("allow: {} {}", request.method, request.path))
        .collect();
    allowed.sort();
    allowed.dedup();
    let mut added: Vec<String> = login
        .adds
        .iter()
        .map(|header| format!("adds: {} from {}", header.name, header.field.join(".")))
        .collect();
    added.sort();
    rules.extend(allowed);
    rules.push(format!("file: {}", login.file.text));
    rules.push(format!("key: {}", login.key.join(".")));
    rules.push(format!("header: {}", login.header));
    rules.extend(added);
    if let Some(expires) = &login.expires {
        rules.push(format!("expires: {}", expires.join(".")));
    }
    if let Some(renew) = &login.renew {
        rules.push(format!("renew: {}", renew.join(" ")));
    }
    let all = |texts: &[String]| texts.iter().map(|one| text(one.as_bytes())).collect();
    let address = format!("{}:{}", entry.address.host, entry.address.port);
    Some(WrittenLogin {
        file: text(&entry.address.position.file),
        address: text(address.as_bytes()),
        rules: all(&rules),
        environment: all(environment),
    })
}

impl<'a> Gathered<'a> {
    /// Returns the looked-up path of the file that holds the login of the entry, and tells the user when it is missing.
    /// It refuses anything but an ordinary file of the user's with one name.
    pub fn add_login(
        &mut self,
        entry: &policy::Entry,
        login: &'a policy::Login,
        in_policy: bool,
    ) -> Result<Vec<u8>, Refused> {
        let line = &login.file;
        let written = self.file_named_by(line)?;
        let around = parent(&written);
        let folder = look_up(as_path(around)).map_err(|error| unusable(line, around, &error))?;
        let from = Source {
            position: Some(line.position.clone()),
            in_policy,
        };
        for link in &folder.links {
            self.used_links.push(UsedLink {
                path: link.path.clone(),
                from: from.clone(),
            });
        }
        let name = written
            .rsplit(|&byte| byte == b'/')
            .next()
            .unwrap_or_default();
        let path = join(&folder.path, name);
        self.logins.push(LoginFile {
            line,
            path: path.clone(),
        });

        if !is_login_file_there(line, &path)? {
            let end = format!(
                " is missing, so requests to {} are refused until you have logged in outside the tents",
                entry.address.host
            );
            self.warn([b"the login file ", path.as_slice(), end.as_bytes()].concat());
        }
        Ok(path)
    }

    /// Refuses a rule or a line that opens a login file or a folder above it, also when the file is missing.
    /// A second rule or line that closes it again does not help.
    pub fn check_logins(&self) -> Result<(), Refused> {
        for login in &self.logins {
            for (path, rules) in &self.rules {
                if !is_covered(&login.path, path) {
                    continue;
                }
                let opens = |level| !matches!(level, Level::Closed | Level::PutIn);
                if let Some(rule) = rules.iter().find(|rule| opens(rule.level)) {
                    return Err(refuse_opened(login, rule.from.position.as_ref(), path));
                }
            }
            for held in &self.held {
                for hit in &held.missing {
                    if held.line.key != Key::Exclude && is_covered(&login.path, &hit.path) {
                        let opener = held.from.position.as_ref();
                        return Err(refuse_opened(login, opener, &hit.path));
                    }
                }
            }
            for hit in &self.missing_hits {
                if is_covered(&login.path, &hit.path)
                    && !(hit.only_folders && hit.path == login.path)
                {
                    return Err(refuse_opened(login, hit.from.position.as_ref(), &hit.path));
                }
            }
            for line in &self.starred_lines {
                if let Some(path) = line.opened(&login.path) {
                    return Err(refuse_opened(login, line.from.position.as_ref(), &path));
                }
            }
        }
        Ok(())
    }
}

/// Reports whether there is a file at the path that the line names.
/// It refuses anything but an ordinary file of the user's with one name.
fn is_login_file_there(line: &PathLine, path: &[u8]) -> Result<bool, Refused> {
    let about = match fs::symlink_metadata(as_path(path)) {
        Ok(about) => about,
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(false),
        Err(error) => return Err(unusable(line, path, &error)),
    };
    let fault: &[u8] = if about.is_symlink() {
        b" is a link: name the file it leads to"
    } else if !about.is_file() || about.uid() != geteuid().as_raw() {
        b" is not an ordinary file of yours"
    } else if about.nlink() > 1 {
        b" has a second name, by which an agent could read it: remove that name"
    } else {
        return Ok(true);
    };
    let reason = [b"the login file ", path, fault].concat();
    Err(line.position.refuse(reason).into())
}

/// Refuses a line whose login file cannot be looked up, for the error that the full path gave.
fn unusable(line: &PathLine, path: &[u8], error: &std::io::Error) -> Refused {
    let start = b"the login file cannot be looked up: ";
    let reason = [start, explain(error, path).as_slice()].concat();
    line.position.refuse(reason).into()
}

/// Refuses the line at `opener`, which opens the path. It names the line of the login for a rule of tenter's own.
fn refuse_opened(login: &LoginFile, opener: Option<&Position>, path: &[u8]) -> Refused {
    let Some(opener) = opener else {
        let reason: [&[u8]; 5] = [
            b"the login file ",
            &login.path,
            b" lies in ",
            path,
            b", which tenter opens in the tent",
        ];
        return login.line.position.refuse(reason.concat()).into();
    };
    let line = position_text(Some(&login.line.position));
    let reason: [&[u8]; 7] = [
        b"the line opens ",
        path,
        b", and with it the login file ",
        &login.path,
        b" (",
        &line,
        b"), which no tent may hold, also when another line closes it",
    ];
    opener.refuse(reason.concat()).into()
}

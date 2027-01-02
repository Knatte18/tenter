//! Turns the bytes of a policy or a pack into typed lines, each with its file and line number.
//!
//! It refuses what breaks a rule of form, and it reads no file and looks up no path.
//! A path line keeps its text as written until it is resolved with the variables and the home folder of a run.

mod adding;
mod adding_packs;
mod entries;
mod keys;
mod misspaced;
mod outside;
mod paths;
mod spacing;
mod values;
mod yaml;

use std::sync::Arc;

pub(crate) use adding::written;
pub use adding::{add_value, line_with, lists_value};
pub use adding_packs::{AddedPacks, add_packs, lines_with_packs};
pub use entries::{AddedHeader, Entry, Login, Request};
use keys::{PACK_KEYS, POLICY_KEYS};
pub use outside::OutsideLine;
pub(crate) use paths::is_protected;
pub use paths::{Environment, FOLDER_AS_NAME, Key, Path, PathForm, PathLine, PutInFile};
pub use values::{Address, Memory, Variable};
use yaml::Node;

use crate::doors::git_door::table;

/// The pack that a policy must name to list commands of git.
const GIT_PACK: &str = "git";

/// A place in a policy or a pack.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Position {
    /// The file under the name that it was read by.
    pub file: Arc<[u8]>,
    /// Counts from 1.
    pub line: usize,
}

impl Position {
    /// Returns an error that gives `reason` for refusing what stands at the position.
    pub fn refuse(&self, reason: impl Into<Vec<u8>>) -> LineError {
        LineError {
            position: self.clone(),
            reason: reason.into(),
        }
    }
}

/// Says which line of which file breaks a rule, and why.
/// The reason can hold any byte that the file, a variable or a path holds, so it is not safe to print as it is.
#[derive(Debug)]
pub struct LineError {
    pub position: Position,
    pub reason: Vec<u8>,
}

/// A policy that keeps the rules of form.
#[derive(Debug)]
pub struct Policy {
    pub path: PathLine,
    pub packs: Vec<Name>,
    /// The commands that the git door takes, when the policy lists them.
    pub git: Option<Vec<Name>>,
    /// The most memory that each tent may use, when the policy limits it.
    pub memory: Option<Memory>,
    pub lines: Lines,
}

impl Policy {
    /// Reports whether the policy lists the pack for git and has no line for its commands, not even an empty one.
    pub fn lacks_git_line(&self) -> bool {
        self.git.is_none() && self.packs.iter().any(|pack| pack.text == GIT_PACK)
    }
}

/// What a policy and a pack can both list, each in the order of the file.
#[derive(Debug, Default)]
pub struct Lines {
    pub write: Vec<PathLine>,
    /// Always empty in a policy.
    pub cache: Vec<PathLine>,
    /// Always empty in a policy. Each has the same folder around it, as written, as a line under `cache` without a `*`.
    pub lock_files: Vec<PathLine>,
    pub read: Vec<PathLine>,
    pub sockets: Vec<PathLine>,
    pub exclude: Vec<PathLine>,
    pub scripts: Vec<PathLine>,
    pub commands: Vec<Name>,
    pub network: Vec<Address>,
    pub entries: Vec<Entry>,
    /// Where the policy opens every address, when it does.
    pub every_address: Option<Position>,
    pub env: Vec<Variable>,
    pub files: Vec<PutInFile>,
    /// No two have the same name.
    pub outside: Vec<OutsideLine>,
}

/// The name of a pack, a program or a command of git.
#[derive(Debug, PartialEq, Eq)]
pub struct Name {
    pub position: Position,
    pub text: String,
}

/// Returns the lines of the policy in `content`. `file` is the name that the policy has in positions and errors.
/// Variables in path lines are not looked up.
pub fn read_policy(file: &[u8], content: &[u8]) -> Result<Policy, LineError> {
    let reader = Reader::new(file, false);
    let mut path = None;
    let mut packs = Vec::new();
    let mut git = None;
    let mut memory = None;
    let mut lines = Lines::default();
    for (key, value) in &reader.pairs(content)? {
        match key.text() {
            "path" => path = Some(reader.path_line(Key::Path, value)?),
            "packs" => packs = reader.pack_names(value)?,
            "git" => git = Some((reader.at(key), reader.git_commands(value)?)),
            "memory" => memory = Some(reader.memory(value)?),
            "cache" => {
                let reason = "only a pack can have a cache line: a policy opens a folder for writing under write";
                return Err(reader.refuse(key, reason));
            }
            "lock-files" => {
                let reason = "only a pack can have a lock-files line: a policy opens a file that is there under write";
                return Err(reader.refuse(key, reason));
            }
            _ => reader.add_line(&mut lines, key, value)?,
        }
    }
    let path = path.ok_or_else(|| {
        let start = reader.position(1);
        start.refuse("the policy has no path line, such as path: ..")
    })?;
    if let Some((position, _)) = &git
        && packs.iter().all(|pack| pack.text != GIT_PACK)
    {
        let reason = format!(
            "the line git counts only with the pack {GIT_PACK}: add {GIT_PACK} to the line packs"
        );
        return Err(position.refuse(reason));
    }
    Ok(Policy {
        path,
        packs,
        git: git.map(|(_, commands)| commands),
        memory,
        lines,
    })
}

/// Returns the lines of the pack in `content`. `file` is the name that the pack has in positions and errors.
/// Variables in path lines are not looked up.
pub fn read_pack(file: &[u8], content: &[u8]) -> Result<Lines, LineError> {
    let reader = Reader::new(file, true);
    let mut lines = Lines::default();
    for (key, value) in &reader.pairs(content)? {
        if let word @ ("path" | "packs" | "git" | "memory") = key.text() {
            let reason = format!("only the policy can have a {word} line, not a pack");
            return Err(reader.refuse(key, reason));
        }
        reader.add_line(&mut lines, key, value)?;
    }
    check_lock_files(&lines)?;
    Ok(lines)
}

/// Reports whether a policy can list a pack with the name.
pub(crate) fn is_pack_name(name: &str) -> bool {
    name.starts_with(|first: char| first.is_ascii_alphanumeric()) && has_only(name, "-_.")
}

/// Refuses a lock file that does not lie beside a folder under `cache` in the same pack.
fn check_lock_files(lines: &Lines) -> Result<(), LineError> {
    let caches = lines.cache.iter().filter(|line| !line.text.contains('*'));
    let folders: Vec<_> = caches.map(|line| written_folder(&line.text)).collect();
    for line in &lines.lock_files {
        let folder = written_folder(&line.text);
        if folder.is_none() || !folders.contains(&folder) {
            let reason = format!(
                "{} must lie beside a folder that this pack lists under cache without a *, and be written the same way",
                line.text
            );
            return Err(line.position.refuse(reason));
        }
    }
    Ok(())
}

/// Returns what stands before the last name in the text of a path line.
fn written_folder(text: &str) -> Option<&str> {
    let (folder, _) = text.trim_end_matches('/').rsplit_once('/')?;
    Some(folder)
}

/// Makes typed lines of one file.
struct Reader {
    file: Arc<[u8]>,
    is_pack: bool,
}

impl Reader {
    /// Returns what reads the file with the name.
    fn new(file: &[u8], is_pack: bool) -> Self {
        Self {
            file: file.into(),
            is_pack,
        }
    }

    /// Returns the position of a line in the file.
    fn position(&self, line: usize) -> Position {
        Position {
            file: Arc::clone(&self.file),
            line,
        }
    }

    /// Returns the position of the node.
    fn at(&self, node: &Node) -> Position {
        self.position(node.line)
    }

    /// Returns an error that names the line of the node.
    fn refuse(&self, node: &Node, reason: impl Into<Vec<u8>>) -> LineError {
        self.at(node).refuse(reason)
    }

    /// Adds what one key lists to the lines.
    fn add_line(&self, lines: &mut Lines, key: &Node, value: &Node) -> Result<(), LineError> {
        match key.text() {
            "write" => lines.write = self.path_lines(Key::Write, value)?,
            "cache" => lines.cache = self.path_lines(Key::Cache, value)?,
            "lock-files" => lines.lock_files = self.path_lines(Key::LockFiles, value)?,
            "read" => lines.read = self.path_lines(Key::Read, value)?,
            "sockets" => lines.sockets = self.path_lines(Key::Sockets, value)?,
            "exclude" => lines.exclude = self.path_lines(Key::Exclude, value)?,
            "scripts" => lines.scripts = self.path_lines(Key::Scripts, value)?,
            "commands" => lines.commands = self.commands(value)?,
            "network" => self.add_network(lines, value)?,
            "env" => lines.env = self.variables(value)?,
            "files" => lines.files = self.put_in_files(value)?,
            "outside" => lines.outside = self.outside_lines(value)?,
            _ if self.is_pack => return Err(self.unknown_key(key, "", &PACK_KEYS)),
            _ => return Err(self.unknown_key(key, "", &POLICY_KEYS)),
        }
        Ok(())
    }

    /// Returns the packs that a list names.
    fn pack_names(&self, value: &Node) -> Result<Vec<Name>, LineError> {
        self.names("packs", value, |name| {
            (!is_pack_name(name)).then(|| {
                format!(
                    "{name} cannot be the name of a pack: use letters, digits, '-', '_' and '.'"
                )
            })
        })
    }

    /// Returns the commands of git that a list names.
    fn git_commands(&self, value: &Node) -> Result<Vec<Name>, LineError> {
        self.names("git", value, table::fault_of)
    }

    /// Returns the programs that a list names.
    fn commands(&self, value: &Node) -> Result<Vec<Name>, LineError> {
        self.names("commands", value, |name| {
            let is_wrong =
                matches!(name, "." | "..") || name.contains(['/', '*']) || name.contains("${");
            is_wrong.then(|| {
                format!("commands takes the bare names of programs, such as git, and not {name}")
            })
        })
    }

    /// Returns the names listed under `key`. `fault_of` says why a name is refused, and nothing for a right one.
    fn names(
        &self,
        key: &str,
        value: &Node,
        fault_of: impl Fn(&str) -> Option<String>,
    ) -> Result<Vec<Name>, LineError> {
        let named = self.entries(key, value)?.iter().map(|entry| {
            let text = entry.text();
            match fault_of(text) {
                Some(fault) => Err(self.refuse(entry, fault)),
                None => Ok(Name {
                    position: self.at(entry),
                    text: text.to_owned(),
                }),
            }
        });
        named.collect()
    }
}

/// Reports whether the text holds nothing but ASCII letters, digits and the signs in `others`.
fn has_only(text: &str, others: &str) -> bool {
    text.chars()
        .all(|sign| sign.is_ascii_alphanumeric() || others.contains(sign))
}

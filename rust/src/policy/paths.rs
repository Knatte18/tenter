//! Reads lines that name files and folders: their forms, the variables in them,
//! and the names that a line under `write`, `cache` or `lock-files` can never open.

use super::values::is_variable_name;
use super::yaml::{Content, Node};
use super::{LineError, Position, Reader};
use crate::held_folders;

/// The word in a path or a value that stands for the folder a tent is started in, written as one name.
pub const FOLDER_AS_NAME: &str = "${folder-as-name}";

/// The word at the start of a path that stands for the worktree a tent is started in.
const WORKTREE: &str = "${worktree}";

/// What a variable in a path line begins with.
pub(super) const VARIABLE_START: &str = "${env:";

/// The names of files that only a bare name in the policy opens for writing, as it does those of the protected folders.
/// `.git` is left out, since nothing opens it.
const PROTECTED_FILES: [&str; 2] = [".envrc", ".mcp.json"];

/// Says where a path starts.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum PathForm {
    /// In the folder that the policy's path line names. The path line itself starts in the folder with the policy.
    Relative,
    /// In the top folder of the worktree that the tent is started in.
    Worktree,
    Full,
    /// The path is a name, and covers every file and folder that has it.
    Bare,
}

/// A path line with its variables and the home folder filled in.
#[derive(Debug, PartialEq, Eq)]
pub struct Path {
    pub form: PathForm,
    /// Has no slash at its end, and can hold `*` and [`FOLDER_AS_NAME`].
    /// It holds `..` only when it comes from the policy's path line.
    pub text: Vec<u8>,
    /// Whether the line ends in a slash, and so names a folder.
    pub is_folder: bool,
}

/// The key that a path line stands under.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Key {
    Path,
    Write,
    /// Only a pack has it.
    Cache,
    /// Only a pack has it. It names one file, which is made when it is missing.
    LockFiles,
    Read,
    Sockets,
    Exclude,
    Scripts,
    /// The place in the tent of a file that is put in.
    Files,
    /// The file of a login.
    File,
}

impl Key {
    /// Returns the key as it is written.
    pub fn word(self) -> &'static str {
        match self {
            Self::Path => "path",
            Self::Write => "write",
            Self::Cache => "cache",
            Self::LockFiles => "lock-files",
            Self::Read => "read",
            Self::Sockets => "sockets",
            Self::Exclude => "exclude",
            Self::Scripts => "scripts",
            Self::Files => "files",
            Self::File => "file",
        }
    }

    /// Reports whether a line under the key opens its path for writing.
    pub(crate) fn opens_for_writing(self) -> bool {
        matches!(self, Self::Write | Self::Cache | Self::LockFiles)
    }

    /// Reports whether a line under the key names one file, and never a folder or several files.
    fn names_one_file(self) -> bool {
        matches!(self, Self::LockFiles | Self::Files | Self::File)
    }
}

/// A line that names a file or a folder, as written.
#[derive(Debug, PartialEq, Eq)]
pub struct PathLine {
    pub position: Position,
    pub key: Key,
    pub text: String,
    pub is_in_pack: bool,
}

/// A ready-made file and its place in the tent.
#[derive(Debug)]
pub struct PutInFile {
    pub place: PathLine,
    /// Relative to the folder that holds the ready-made files, and never leads out of it.
    pub source: String,
}

/// What path lines are resolved with.
pub struct Environment<'a> {
    /// The full path of the home folder.
    pub home: &'a [u8],
    /// Returns the value of an environment variable, when it is set.
    pub variable: &'a dyn Fn(&str) -> Option<Vec<u8>>,
}

/// A `${env:}` at the start of a path line.
struct Variable<'a> {
    name: &'a str,
    fallback: Option<&'a str>,
    /// What follows the variable in the line.
    rest: &'a str,
}

impl PathLine {
    /// Returns the path that the line names in the environment.
    pub fn resolve(&self, environment: &Environment) -> Result<Path, LineError> {
        let home = environment.home;
        if holds_sign(home) {
            return Err(self.refuse(&[
                b"the home folder ",
                home,
                b" has a * or ${ in its path, which tenter cannot use",
            ]));
        }
        let text = self.filled_in(home, |variable| {
            let name = variable.name.as_bytes();
            let value = (environment.variable)(variable.name).unwrap_or_default();
            if value.is_empty() {
                let fallback = variable
                    .fallback
                    .map(|fallback| fallback.as_bytes().to_vec());
                return fallback.ok_or_else(|| {
                    let reason = b" is not set, and the line gives no default";
                    self.refuse(&[b"the variable ", name, reason])
                });
            }
            if !value.starts_with(b"/") && value != b"~" && !value.starts_with(b"~/") {
                let reason = b" must hold a full path, and holds ";
                return Err(self.refuse(&[b"the variable ", name, reason, &value]));
            }
            if holds_sign(&value) {
                let reason = b" must hold a path without * and ${, and holds ";
                return Err(self.refuse(&[b"the variable ", name, reason, &value]));
            }
            Ok(value)
        })?;
        self.classify(&text, &text)
    }

    /// Reports whether the path starts in the worktree that a tent is started in.
    pub(crate) fn starts_in_worktree(&self) -> bool {
        self.text.starts_with(WORKTREE)
    }

    /// Refuses a line that breaks a rule whatever its variable holds.
    fn check_without_environment(&self) -> Result<(), LineError> {
        let text = self.filled_in(b"/home", |variable| {
            Ok(variable.fallback.unwrap_or("/variable").into())
        })?;
        self.classify(&text, self.text.as_bytes()).map(drop)
    }

    /// Returns the text of the line, with `home` for a leading `~`, a `.` for the worktree
    /// and what `value_of` returns for the variable.
    fn filled_in(
        &self,
        home: &[u8],
        value_of: impl Fn(&Variable) -> Result<Vec<u8>, LineError>,
    ) -> Result<Vec<u8>, LineError> {
        let mut text = self.text.as_bytes().to_vec();
        // What a variable holds has no ${, so only the rest of the line can break a rule about it.
        let mut written = self.text.as_str();
        if self.text.starts_with(VARIABLE_START) {
            let variable = self.split_variable()?;
            written = variable.rest;
            text = [&value_of(&variable)?, written.as_bytes()].concat();
        } else if self.starts_in_worktree() {
            written = self.path_in_worktree()?;
            text = [b".", written.as_bytes()].concat();
        }
        if text == b"~" || text.starts_with(b"~/") {
            text = [home, &text[1..]].concat();
        } else if text.starts_with(b"~") {
            let reason = b"a ~ stands only for your own home folder, as in ~/Code";
            return Err(self.refuse(&[reason]));
        }
        self.check_words(written)?;
        Ok(text)
    }

    /// Returns the variable that the line starts with.
    fn split_variable(&self) -> Result<Variable<'_>, LineError> {
        let refuse = |reason: &str| Err(self.refuse(&[reason.as_bytes()]));
        let Some((inside, rest)) = self.text[VARIABLE_START.len()..].split_once('}') else {
            return refuse("${env: has no } after it");
        };
        let (name, fallback) = match inside.split_once(":-") {
            Some((name, fallback)) => (name, Some(fallback)),
            None => (inside, None),
        };
        if name.is_empty() {
            return refuse("the name after ${env: is empty: write one, as in ${env:NAME}");
        }
        if !is_variable_name(name) {
            return refuse(&format!("{name} cannot be the name of a variable"));
        }
        if fallback == Some("") {
            return refuse("the default after :- is empty");
        }
        if fallback.is_some_and(|fallback| fallback.contains("${")) {
            return refuse("a default cannot hold another ${");
        }
        if !rest.is_empty() && !rest.starts_with('/') {
            return refuse("a variable holds a full path, so only a / can follow it");
        }
        Ok(Variable {
            name,
            fallback,
            rest,
        })
    }

    /// Returns what follows the worktree that the line starts with, which is empty or begins with a slash.
    fn path_in_worktree(&self) -> Result<&str, LineError> {
        let rest = &self.text[WORKTREE.len()..];
        let reason = if self.is_in_pack {
            format!("only a policy can hold {WORKTREE}, and not a pack")
        } else if !matches!(self.key, Key::Write | Key::Read | Key::Exclude) {
            let key = self.key.word();
            format!("{key} cannot hold {WORKTREE}, which works only under write, read and exclude")
        } else if !rest.is_empty() && !rest.starts_with('/') {
            format!("{WORKTREE} stands for a folder, so only a / can follow it")
        } else {
            return Ok(rest);
        };
        Err(self.position.refuse(reason))
    }

    /// Refuses a `${` that a path cannot hold in what is written after the variable or the worktree at the start.
    fn check_words(&self, written: &str) -> Result<(), LineError> {
        let reason = if written.contains(VARIABLE_START) {
            "a variable holds a full path, so ${env:} can stand only once, first in the line".into()
        } else if self.key == Key::Path && written.contains(FOLDER_AS_NAME) {
            format!("path cannot hold {FOLDER_AS_NAME}, since it is the same for every tent")
        } else if written.contains(WORKTREE) {
            format!(
                "{WORKTREE} stands for a full path, so it can stand only once, first in the line"
            )
        } else if written.replace(FOLDER_AS_NAME, "").contains("${") {
            format!(
                "the line holds a ${{ that is none of ${{env:NAME}}, {FOLDER_AS_NAME} and {WORKTREE}"
            )
        } else {
            return Ok(());
        };
        Err(self.position.refuse(reason))
    }

    /// Returns the path that `text` names, and refuses a form that the line's key does not take.
    /// A refusal shows the path as `shown`.
    fn classify(&self, text: &[u8], shown: &[u8]) -> Result<Path, LineError> {
        let parts: Vec<&[u8]> = text.split(|&byte| byte == b'/').collect();
        let form = match parts[0] {
            b"" => PathForm::Full,
            b"." if self.starts_in_worktree() => PathForm::Worktree,
            b"." => PathForm::Relative,
            b".." if self.key == Key::Path => PathForm::Relative,
            _ => PathForm::Bare,
        };
        let is_folder = text.ends_with(b"/");
        if self.key == Key::Path {
            if form == PathForm::Bare || text.contains(&b'*') {
                let reason =
                    b"path takes one folder, as a full path or one that starts with . or .., and not ";
                return Err(self.refuse(&[reason, shown]));
            }
            let text = trim_slashes(text);
            return Ok(Path {
                form,
                text: if text.is_empty() { b"/" } else { text }.to_vec(),
                is_folder,
            });
        }
        let Some(cleaned) = clean(text).filter(|_| !parts.contains(&b"..".as_slice())) else {
            let reason = b" holds a ..: write the full path of a place outside the policy's path";
            return Err(self.refuse(&[shown, reason]));
        };
        if form == PathForm::Relative && self.is_in_pack {
            let reason = b" is relative, and a pack takes only full paths";
            return Err(self.refuse(&[shown, reason]));
        }
        if self.key.names_one_file() && (is_folder || text.contains(&b'*')) {
            return Err(self.refuse(&[shown, b" must name one file"]));
        }
        if self.key.opens_for_writing() {
            self.check_write(form, &parts, shown)?;
        }
        if form == PathForm::Bare {
            self.check_own_folders(&parts, shown)?;
            self.check_bare(text, shown)?;
        }
        Ok(Path {
            form,
            text: cleaned,
            is_folder,
        })
    }

    /// Refuses a path to open for writing that names or leads into a name that tenter protects.
    /// `parts` are those between the slashes of the path, which a refusal shows as `shown`.
    fn check_write(&self, form: PathForm, parts: &[&[u8]], shown: &[u8]) -> Result<(), LineError> {
        if parts.contains(&b".git".as_slice()) {
            let reason = b" leads to a .git, and nothing opens a .git for writing";
            return Err(self.refuse(&[shown, reason]));
        }
        let is_in_camp = matches!(form, PathForm::Relative | PathForm::Worktree);
        if is_in_camp && parts.iter().any(|part| is_protected(part)) {
            let reason =
                b" leads to a name that tenter protects, which only its bare name opens, as in write: [.vscode]";
            return Err(self.refuse(&[shown, reason]));
        }
        Ok(())
    }

    /// Refuses a path without a start that leads to a folder of tenter's own,
    /// where the line's key refuses it with a start too.
    /// `parts` are those between the slashes of the path, which a refusal shows as `shown`.
    fn check_own_folders(&self, parts: &[&[u8]], shown: &[u8]) -> Result<(), LineError> {
        let is_taken = matches!(self.key, Key::Exclude | Key::Cache | Key::File);
        if !is_taken && parts.contains(&b".tenter".as_slice()) {
            let reason = b" leads to a .tenter, which is always closed";
            return Err(self.refuse(&[shown, reason]));
        }
        if self.key == Key::Write && parts.contains(&b"_tenter".as_slice()) {
            let reason =
                b" leads to a _tenter, and nothing opens a _tenter for writing: change the policy outside the tent";
            return Err(self.refuse(&[shown, reason]));
        }
        Ok(())
    }

    /// Refuses the bare name in `text` where the line's key takes none.
    /// A refusal shows the name as `shown`.
    fn check_bare(&self, text: &[u8], shown: &[u8]) -> Result<(), LineError> {
        let name = trim_slashes(text);
        let is_protected = self.key.opens_for_writing() && is_protected(name);
        if name.contains(&b'/') {
            return Err(self.refuse(&[shown, b" must start with ./, / or ~/"]));
        }
        if self.key == Key::Exclude || is_protected && !self.is_in_pack {
            return Ok(());
        }
        if is_protected {
            let reason = b" is a name that tenter protects, and a pack cannot open it";
            return Err(self.refuse(&[shown, reason]));
        }
        if self.is_in_pack {
            let reason = b" is a bare name, and a pack takes only full paths here";
            return Err(self.refuse(&[shown, reason]));
        }
        let key = self.key.word().as_bytes();
        Err(self.refuse(&[
            shown,
            b" is a bare name, which ",
            key,
            b" does not take: write ./",
            text,
        ]))
    }

    /// Returns an error at the line, whose reason is the parts put together.
    fn refuse(&self, reason: &[&[u8]]) -> LineError {
        self.position.refuse(reason.concat())
    }
}

impl Reader {
    /// Returns the line that the node holds under `key`.
    pub(super) fn path_line(&self, key: Key, node: &Node) -> Result<PathLine, LineError> {
        if matches!(&node.content, Content::Text { text, is_plain: true } if text == "~") {
            let reason =
                "a ~ alone means nothing in YAML: write \"~\" in quotes for your home folder";
            return Err(self.refuse(node, reason));
        }
        let line = PathLine {
            position: self.at(node),
            key,
            text: self.checked(key.word(), node)?.to_owned(),
            is_in_pack: self.is_pack,
        };
        line.check_without_environment()?;
        Ok(line)
    }

    /// Returns the lines listed under `key`.
    pub(super) fn path_lines(&self, key: Key, value: &Node) -> Result<Vec<PathLine>, LineError> {
        let entries = self.list(key.word(), value)?.iter();
        entries.map(|entry| self.path_line(key, entry)).collect()
    }

    /// Returns the files that a map puts in the tent.
    pub(super) fn put_in_files(&self, value: &Node) -> Result<Vec<PutInFile>, LineError> {
        let Content::Map(pairs) = &value.content else {
            self.check_not_empty("files", value)?;
            self.check_space_after_colon(value)?;
            let reason = "files takes a map, such as ~/.example/login.json: login.json";
            return Err(self.refuse(value, reason));
        };
        let files = pairs.iter().map(|(key, value)| {
            let place = self.path_line(Key::Files, key)?;
            let source = self.checked("files", value)?;
            let cleaned = clean(source.as_bytes())
                .filter(|cleaned| !source.starts_with('/') && cleaned != b".")
                .filter(|_| !source.contains("${"))
                .and_then(|cleaned| String::from_utf8(cleaned).ok());
            let source = cleaned.ok_or_else(|| {
                let reason = format!("{source} must name a file in the folder of ready-made files");
                self.refuse(value, reason)
            })?;
            Ok(PutInFile { place, source })
        });
        files.collect()
    }
}

/// Reports whether the name is one that only a bare name in the policy opens for writing.
/// It is false for `.git`, which nothing opens.
pub(crate) fn is_protected(name: &[u8]) -> bool {
    held_folders::NAMES
        .iter()
        .chain(&PROTECTED_FILES)
        .any(|protected| protected.as_bytes() == name)
}

/// Reports whether the path holds a sign that means something in a line: `*` or `${`.
fn holds_sign(path: &[u8]) -> bool {
    path.contains(&b'*') || path.windows(2).any(|signs| signs == b"${")
}

/// Returns the text without the slashes at its end.
fn trim_slashes(text: &[u8]) -> &[u8] {
    let end = text.iter().rposition(|&byte| byte != b'/');
    &text[..end.map_or(0, |last| last + 1)]
}

/// Returns the path without any `.`, `..` and empty part, and `.` when nothing is left of a relative one.
/// It returns nothing for a path that leads above where it starts.
fn clean(path: &[u8]) -> Option<Vec<u8>> {
    let mut parts: Vec<&[u8]> = Vec::new();
    for part in path.split(|&byte| byte == b'/') {
        match part {
            b"" | b"." => {}
            b".." => drop(parts.pop()?),
            _ => parts.push(part),
        }
    }
    let joined = parts.join(&b'/');
    Some(if path.starts_with(b"/") {
        [b"/", joined.as_slice()].concat()
    } else if joined.is_empty() {
        b".".to_vec()
    } else {
        joined
    })
}

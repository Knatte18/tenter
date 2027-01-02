//! Finds the folder that a policy settles for its camp.

use std::env;
use std::ffi::OsStr;
use std::fs::{self, OpenOptions};
use std::io::{self, Read};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

use rustix::fs::OFlags;

use crate::list::{Bytes, FullPath};
use crate::look_up::{explain, way_in};
use crate::packs::DEFAULT_PACK;
use crate::policy::{self, Environment, LineError, Name, PathForm, PathLine, Position};

/// The name of the policy in its folder.
pub(crate) const POLICY_NAME: &[u8] = b"policy.yaml";

/// The most bytes that a policy or a pack can hold.
const MAX_FILE_SIZE: u64 = 1 << 20;

/// The folder that the camp covers.
pub(crate) struct Settled {
    /// The path, looked up.
    pub path: Vec<u8>,
    /// Where the policy names it.
    pub position: WrittenPosition,
    /// The names of the packs in use, the default pack first and each once.
    pub packs: Vec<String>,
    /// Whether the policy lists the pack for git and has no line for its commands.
    pub lacks_git_line: bool,
    /// The content of the policy that the rest was read from.
    pub policy: Vec<u8>,
}

/// Why a policy settles nothing.
pub struct Reason {
    /// The line that is refused, when there is one.
    position: Option<WrittenPosition>,
    text: Bytes,
}

/// A place in a policy as it is written.
pub(crate) struct WrittenPosition {
    file: Bytes,
    line: usize,
}

impl WrittenPosition {
    /// Reports whether the place lies in the file, which must be named as the policy was read by.
    pub fn is_in(&self, file: &[u8]) -> bool {
        self.file.as_bytes() == file
    }
}

impl From<Position> for WrittenPosition {
    fn from(position: Position) -> Self {
        Self {
            file: position.file.to_vec().into(),
            line: position.line,
        }
    }
}

impl From<LineError> for Reason {
    fn from(error: LineError) -> Self {
        Self {
            position: Some(error.position.into()),
            text: error.reason.into(),
        }
    }
}

impl Reason {
    /// Returns a reason that no line is to blame for, which is the parts put together.
    pub(crate) fn without_line(text: &[&[u8]]) -> Self {
        Self {
            position: None,
            text: text.concat().into(),
        }
    }

    /// Returns the reason in words, which begin with the line that is refused when there is one.
    pub fn words(&self) -> Vec<u8> {
        words_at(self.position.as_ref(), &self.text)
    }
}

/// Returns the text after the position, when there is one. A position without a line gives the file alone.
pub(crate) fn words_at(position: Option<&WrittenPosition>, text: &Bytes) -> Vec<u8> {
    let Some(WrittenPosition { file, line }) = position else {
        return text.as_bytes().to_vec();
    };
    let line = match line {
        0 => String::new(),
        line => format!(":{line}"),
    };
    let words: [&[u8]; 4] = [file.as_bytes(), line.as_bytes(), b": ", text.as_bytes()];
    words.concat()
}

/// Reads the policy in the folder, and looks up the path that it names in the environment of this process.
/// The folder must be looked up.
pub(crate) fn settle(tenter_folder: &FullPath) -> Result<Settled, Reason> {
    let file = [tenter_folder.as_bytes(), POLICY_NAME].join(&b'/');
    let content = read_ordinary_file(&file)?;
    let policy = policy::read_policy(&file, &content)?;
    let lacks_git_line = policy.lacks_git_line();
    let line = policy.path;
    let home = env::var_os("HOME").unwrap_or_default().into_vec();
    if !home.starts_with(b"/") {
        return Err(Reason::without_line(&[
            b"HOME must hold a full path, and holds ",
            &home,
        ]));
    }
    let path = look_up(&line, &home, tenter_folder)?;
    Ok(Settled {
        path,
        position: line.position.into(),
        packs: packs_in_use(&policy.packs),
        lacks_git_line,
        policy: content,
    })
}

/// Returns the default pack and then those in `named`, each once.
fn packs_in_use(named: &[Name]) -> Vec<String> {
    let mut names = vec![DEFAULT_PACK];
    for name in named {
        if !names.contains(&name.text.as_str()) {
            names.push(&name.text);
        }
    }
    names.into_iter().map(str::to_owned).collect()
}

/// Returns the looked-up path of the folder that the line names. A relative one is seen from `start`.
fn look_up(line: &PathLine, home: &[u8], start: &FullPath) -> Result<Vec<u8>, LineError> {
    let resolved = line.resolve(&Environment {
        home,
        variable: &|name| env::var_os(name).map(OsStringExt::into_vec),
    })?;
    let named = match resolved.form {
        PathForm::Relative => [start.as_bytes(), &resolved.text].join(&b'/'),
        PathForm::Full | PathForm::Bare => resolved.text,
        PathForm::Worktree => unreachable!("the path line takes no worktree"),
    };
    let unusable = |error: io::Error| {
        let start = b"the path cannot be used: ";
        let reason = [start, explain(&error, &named).as_slice()].concat();
        line.position.refuse(reason)
    };
    let path = fs::canonicalize(OsStr::from_bytes(&named)).map_err(unusable)?;
    let is_folder = fs::metadata(&path).map_err(unusable)?.is_dir();
    let path = path.into_os_string().into_vec();
    if !is_folder {
        let reason = [path.as_slice(), b" is not a folder"];
        return Err(line.position.refuse(reason.concat()));
    }
    Ok(path)
}

/// Returns the content of a file that a policy or a pack can be.
/// It must be an ordinary file or a link to one, and hold at most [`MAX_FILE_SIZE`] bytes.
pub(crate) fn read_ordinary_file(path: &[u8]) -> Result<Vec<u8>, Reason> {
    let unreadable = |error: io::Error| {
        let way_in = way_in(&error, path);
        let error = format!(" cannot be read: {error}");
        Reason::without_line(&[path, error.as_bytes(), &way_in])
    };
    // Without the flag, opening a pipe waits until something writes to it.
    let flags = OFlags::NONBLOCK.bits().cast_signed();
    let file = OpenOptions::new()
        .read(true)
        .custom_flags(flags)
        .open(Path::new(OsStr::from_bytes(path)))
        .map_err(unreadable)?;
    if !file.metadata().map_err(unreadable)?.is_file() {
        return Err(Reason::without_line(&[path, b" must be an ordinary file"]));
    }
    // Some files of the system count as ordinary and hold far more than memory does, whatever size they report.
    let mut content = Vec::new();
    file.take(MAX_FILE_SIZE + 1)
        .read_to_end(&mut content)
        .map_err(unreadable)?;
    if content.len() as u64 > MAX_FILE_SIZE {
        let reason =
            format!(" holds more than {MAX_FILE_SIZE} bytes, which no policy or pack does");
        return Err(Reason::without_line(&[path, reason.as_bytes()]));
    }
    Ok(content)
}

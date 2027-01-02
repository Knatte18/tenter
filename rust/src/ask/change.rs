//! Changes the file of a policy, or leaves it as it is.

use std::fs::{self, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::process;

use super::Line;
use crate::policy::{add_value, lists_value};

/// A change of a policy, which is not made yet.
pub struct Change {
    /// The file itself, which the path of the policy can lead to through links.
    file: PathBuf,
    old: Vec<u8>,
    new: Vec<u8>,
}

/// Why a policy was not changed. The file is then as it was.
#[derive(Debug)]
pub enum NotChanged {
    /// The line cannot be put in this file with all the rest known to stay the same.
    Unclear,
    /// The file was changed after it was read.
    Meanwhile,
    /// The list holds the value already.
    Listed,
    Failed(io::Error),
}

impl From<io::Error> for NotChanged {
    fn from(error: io::Error) -> Self {
        Self::Failed(error)
    }
}

impl Change {
    /// Reads the policy at the path, and returns the change that adds the line to it.
    pub fn of(policy: &Path, line: &Line) -> Result<Self, NotChanged> {
        let file = fs::canonicalize(policy)?;
        let old = fs::read(&file)?;
        if lists_value(&old, line.key(), line.value()) {
            return Err(NotChanged::Listed);
        }
        let new = add_value(&old, line.key(), line.value()).ok_or(NotChanged::Unclear)?;
        Ok(Self { file, old, new })
    }

    /// Returns the change of the policy at the path from the content `old`, which was read there, to `new`.
    pub fn between(policy: &Path, old: Vec<u8>, new: Vec<u8>) -> Result<Self, NotChanged> {
        let file = fs::canonicalize(policy)?;
        Ok(Self { file, old, new })
    }

    /// Makes the change, unless the file has been changed since it was read, and returns the change that undoes it.
    /// Whoever reads the policy finds the old content or the new. The rights of the file stay as they are.
    pub fn make(self) -> Result<Self, NotChanged> {
        let mut unfinished = self.file.clone().into_os_string();
        unfinished.push(format!(".{}.new", process::id()));
        let unfinished = PathBuf::from(unfinished);
        let made = self.replace_by(&unfinished);
        if made.is_err() {
            match fs::remove_file(&unfinished) {
                Err(error) if error.kind() != ErrorKind::NotFound => return Err(error.into()),
                _ => {}
            }
        }
        made.map(|()| Self {
            file: self.file,
            old: self.new,
            new: self.old,
        })
    }

    /// Writes the new content at the path beside the file, and moves it to the place of the file.
    fn replace_by(&self, unfinished: &Path) -> Result<(), NotChanged> {
        let mut written = File::options()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(unfinished)?;
        written.write_all(&self.new)?;
        written.set_permissions(fs::metadata(&self.file)?.permissions())?;
        written.sync_all()?;
        if fs::read(&self.file)? != self.old {
            return Err(NotChanged::Meanwhile);
        }
        fs::rename(unfinished, &self.file)?;
        Ok(())
    }
}

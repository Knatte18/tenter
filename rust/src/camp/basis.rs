//! Notes what the daemon of a camp was started from,
//! and tells whether that daemon still fits when the camp's door process has ended.

use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use serde::{Deserialize, Serialize};

use super::held::{CampProcess, read_process};
use super::records::{read_object, replace_file};
use super::replace::Replacement;
use super::stop::look_at_process;
use super::{Failure, Files};
use crate::finished::{Agreement, settled_form};
use crate::sha256;

/// The file in a camp's folder with what its daemon was started from.
const BASIS_FILE: &str = "started-from";

/// The only form of that file that is taken.
const BASIS_VERSION: u32 = 1;

/// What the processes of a camp are started from, as a checksum. Two are equal only when nothing of it differs.
#[derive(PartialEq, Eq, Serialize, Deserialize)]
pub struct Basis(String);

impl Basis {
    /// Returns the basis for the files of the policy and its packs, what needs a yes in them, and the programs of tenter.
    /// A program that was replaced by another file counts as another, also when both hold the same.
    pub fn of(files: &Files, agreement: &Agreement, programs: &[&Path]) -> Result<Self, Failure> {
        let mut parts = Vec::new();
        for (name, content) in files {
            parts.push(sha256::hexadecimal(name));
            parts.push(sha256::hexadecimal(content));
        }
        let settled = serde_json::to_vec(&settled_form(agreement));
        parts.push(sha256::hexadecimal(
            &settled.expect("an agreement can be written as JSON"),
        ));
        for program in programs {
            let found = fs::metadata(program).map_err(Failure::at(program))?;
            let (seconds, nanoseconds) = (found.ctime(), found.ctime_nsec());
            let file = [found.dev(), found.ino(), found.size()];
            let state = format!("{file:?} {seconds} {nanoseconds} ");
            let program = program.as_os_str().as_bytes();
            parts.push(sha256::hexadecimal(&[state.as_bytes(), program].concat()));
        }
        Ok(Self(sha256::hexadecimal(parts.concat().as_bytes())))
    }
}

/// What a daemon was started from, as it is written.
/// The process tells it from a daemon that a tenter without such a file started later.
#[derive(Serialize, Deserialize)]
struct NotedBasis {
    version: u32,
    process_id: i32,
    process_start: u64,
    basis: Basis,
}

impl Replacement {
    /// Notes that the daemon that the camp has now was started from the basis.
    pub fn note_basis(&self, basis: Basis) -> Result<(), Failure> {
        let daemon = read_process(&self.folder, CampProcess::Daemon)?
            .ok_or_else(|| Failure::about(&self.folder, " has no record of the camp daemon"))?;
        let noted = NotedBasis {
            version: BASIS_VERSION,
            process_id: daemon.process_id,
            process_start: daemon.process_start,
            basis,
        };
        let file = self.folder.join(BASIS_FILE);
        replace_file(&file, &noted).map_err(Failure::at(&file))
    }

    /// Reports whether the camp has a live daemon that was started from the basis, and no live door process.
    /// A daemon counts as started from another basis when nothing readable is noted about it.
    pub fn lacks_only_door(&self, basis: &Basis) -> Result<bool, Failure> {
        let file = self.folder.join(BASIS_FILE);
        let content = match fs::read(&file) {
            Err(error) if error.kind() == ErrorKind::NotFound => return Ok(false),
            read => read.map_err(Failure::at(&file))?,
        };
        let (Some(noted), Some(daemon)) = (
            read_object::<NotedBasis>(&content),
            read_process(&self.folder, CampProcess::Daemon)?,
        ) else {
            return Ok(false);
        };
        let is_same_daemon =
            (noted.process_id, noted.process_start) == (daemon.process_id, daemon.process_start);
        Ok(noted.version == BASIS_VERSION
            && is_same_daemon
            && noted.basis == *basis
            && self.has_live(CampProcess::Daemon)?
            && !self.has_live(CampProcess::Door)?)
    }

    /// Reports whether the process of the camp has not ended.
    fn has_live(&self, process: CampProcess) -> Result<bool, Failure> {
        let now = look_at_process(&self.folder, process)?;
        now.is_live().map_err(Failure::at(&self.folder))
    }
}

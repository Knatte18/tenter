//! Tells why a program was not found in a tent.

use std::env;
use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;

use rustix::fs::{Access, access};
use serde::Serialize;

use crate::finished::List;
use crate::list::Text;

/// The key that programs are listed under.
const COMMANDS_KEY: &[u8] = b"commands";

/// Why a program was not found.
#[derive(Serialize)]
#[serde(rename_all = "kebab-case")]
pub enum Absence {
    /// It is neither listed nor on the machine.
    Unknown,
    /// It is on the machine, and no line lists it.
    NotListed,
    /// A line lists it, and the skipped lines of the list say why the tent does not hold it.
    ListedButMissing,
}

/// Returns why the tent of the list does not hold the program. `outside_path` is the value of `PATH` outside.
pub fn why_absent(list: &List, program: &Text, outside_path: &OsStr) -> Absence {
    let name = program.as_bytes();
    let is_skipped = list
        .skipped
        .iter()
        .any(|line| line.key.as_bytes() == COMMANDS_KEY && line.text.as_bytes() == name);
    if is_skipped {
        Absence::ListedButMissing
    } else if is_on_machine(name, outside_path) {
        Absence::NotListed
    } else {
        Absence::Unknown
    }
}

/// Reports whether a full folder of the path has a program with the name that this user can start.
fn is_on_machine(name: &[u8], outside_path: &OsStr) -> bool {
    env::split_paths(outside_path)
        .filter(|folder| folder.is_absolute())
        .map(|folder| folder.join(OsStr::from_bytes(name)))
        .any(|file| file.is_file() && access(&file, Access::EXEC_OK).is_ok())
}

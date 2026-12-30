//! Tells why a program was not found in a tent.

use std::env;
use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;

use rustix::fs::{Access, access};

use crate::finished::List;

/// The key that programs are listed under.
const COMMANDS_KEY: &[u8] = b"commands";

/// Returns why the tent of the list did not have the program with the name, as the machine and the variable `PATH`
/// of this process are now. The words can follow a colon.
pub fn explain_absence(list: &List, name: &[u8]) -> &'static str {
    let is_skipped = list
        .skipped
        .iter()
        .any(|line| line.key.as_bytes() == COMMANDS_KEY && line.text.as_bytes() == name);
    if is_skipped {
        "a line under commands lists it, but it was skipped, and tenter show says why"
    } else if is_on_machine(name, &env::var_os("PATH").unwrap_or_default()) {
        "it is on this machine, but no line under commands lists it"
    } else {
        "it is neither listed under commands nor found in PATH on this machine"
    }
}

/// Reports whether a full folder of the path has a program with the name that this user can start.
fn is_on_machine(name: &[u8], outside_path: &OsStr) -> bool {
    env::split_paths(outside_path)
        .filter(|folder| folder.is_absolute())
        .map(|folder| folder.join(OsStr::from_bytes(name)))
        .any(|file| file.is_file() && access(&file, Access::EXEC_OK).is_ok())
}

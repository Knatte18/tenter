//! Tells why a program was not found in a tent, and what to write in the policy to open it.

use std::env;
use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use rustix::fs::{Access, access};

use crate::camp_path::POLICY_NAME;
use crate::escape::readable;
use crate::finished::List;
use crate::packs::{Collection, DEFAULT_PACK};
use crate::policy::line_with;

/// The key that programs are listed under.
const COMMANDS_KEY: &str = "commands";

/// The key that packs are named under.
const PACKS_KEY: &str = "packs";

/// Returns why the tent of the list did not have the program with the name, as the machine and the variable `PATH`
/// of this process are now, and what to write in the policy in the `_tenter` folder to open one that is there.
/// `left_out` holds the names of the packs that the tent was started without.
/// The words can follow a colon, and are safe to print.
pub fn explain_absence(
    list: &List,
    name: &[u8],
    left_out: &[Vec<u8>],
    tenter_folder: &Path,
) -> String {
    let is_skipped = list
        .skipped
        .iter()
        .any(|line| line.key.as_bytes() == COMMANDS_KEY.as_bytes() && line.text.as_bytes() == name);
    if is_skipped {
        return "a line under commands lists it, but it was skipped, and tenter show says why"
            .to_owned();
    }
    if !is_on_machine(name, &env::var_os("PATH").unwrap_or_default()) {
        return "it is neither listed under commands nor found in PATH on this machine".to_owned();
    }
    // The policy already holds the line that would add this pack.
    if left_out.iter().any(|pack| pack == name) {
        let pack = readable(name);
        return format!("it is on this machine, but the pack {pack} was left out with --without");
    }
    let policy = tenter_folder.join(OsStr::from_bytes(POLICY_NAME));
    let advice = way_to_open(name, &readable(policy.as_os_str().as_bytes()));
    format!("it is on this machine, but no line under commands lists it: {advice}")
}

/// Returns what to write in the policy so that the tents have the program with the name.
/// `policy` is the path of that file, safe to print.
fn way_to_open(name: &[u8], policy: &str) -> String {
    let shown = readable(name);
    // A name that is printed in another form would make a line that opens another program.
    if shown.as_bytes() != name {
        return format!("add it under commands in {policy}");
    }
    // The program alone would lack the folders and addresses that its pack opens.
    if has_shipped_pack(&shown) {
        let line = line_with(PACKS_KEY, &shown);
        return format!("add its pack in {policy}, as in {line}");
    }
    let line = line_with(COMMANDS_KEY, &shown);
    format!("add it in {policy}, as in {line}")
}

/// Reports whether tenter ships a pack with the name that a policy can add.
fn has_shipped_pack(name: &str) -> bool {
    let packs = Collection::shipped().0;
    name != DEFAULT_PACK && packs.iter().any(|pack| pack.name == name)
}

/// Reports whether a full folder of the path has a program with the name that this user can start.
fn is_on_machine(name: &[u8], outside_path: &OsStr) -> bool {
    env::split_paths(outside_path)
        .filter(|folder| folder.is_absolute())
        .map(|folder| folder.join(OsStr::from_bytes(name)))
        .any(|file| file.is_file() && access(&file, Access::EXEC_OK).is_ok())
}

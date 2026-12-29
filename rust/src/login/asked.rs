//! Has a login file renewed by this same program, in a process of its own that lives on when this one ends.

use std::ffi::{OsStr, OsString};
use std::os::unix::process::CommandExt;
use std::path::Path;
use std::process::{Command, Output, Stdio};

use super::{Answer, WORD, not_renewed};
use crate::list::Object;
use crate::{NOT_STARTED, escape, kernel};

/// The file that this process runs from, also when another version has taken its place on the disk.
const RUNNING_FILE: &str = "/proc/self/exe";

/// The name that the process is started by.
const NAME: &str = "tenter-tent";

/// Renews the file for the live tents of the camp, and returns when the process that does it has ended.
/// `expires` leads to the end of the key in the file, with one name for each level.
/// The error says what went wrong, and holds no part of a login. The file can be renewed all the same.
pub(crate) fn have_renewed(
    camp_folder: &Path,
    file: &OsStr,
    expires: &[OsString],
) -> Result<(), Vec<u8>> {
    let mut command = Command::new(RUNNING_FILE);
    command
        .arg0(NAME)
        .arg(WORD)
        .arg(camp_folder)
        .arg(file)
        .args(expires)
        .current_dir("/")
        .env_clear()
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let ended = kernel::start_to_live_on(command)
        .and_then(std::process::Child::wait_with_output)
        .map_err(|error| {
            let reason = format!("the process that renews it cannot be run: {error}");
            not_renewed(file, reason.as_bytes())
        })?;
    if !ended.status.success() {
        return Err(not_renewed(file, &why_not_answered(&ended)));
    }
    let Object(Answer { fault }) = serde_json::from_slice(&ended.stdout).map_err(|error| {
        let start = "the process that renews it gave an answer that cannot be read";
        not_renewed(file, format!("{start}: {error}").as_bytes())
    })?;
    fault.map_or(Ok(()), |fault| Err(fault.as_bytes().to_vec()))
}

/// Returns why a process that failed gave no answer.
fn why_not_answered(ended: &Output) -> Vec<u8> {
    let said = ended.stderr.trim_ascii();
    // Only a process that ends with this code has written a reason for the user.
    let is_refused = ended.status.code() == Some(NOT_STARTED.into());
    let reason = said.strip_prefix(b"tenter: error: ").filter(|_| is_refused);
    reason.map_or_else(
        || {
            let start = "the process that renews it ended without a reason";
            format!("{start}: {}", ended.status).into_bytes()
        },
        |reason| escape::original(&String::from_utf8_lossy(reason)),
    )
}

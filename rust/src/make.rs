//! Makes one tent from a list in a file.

use std::fs;
use std::path::Path;
use std::process::ExitCode;

use crate::ending::{Ending, Origin};
use crate::list::List;
use crate::refusal::Refusal;
use crate::rooms::Orders;
use crate::stay::Signals;
use crate::{kernel, limit, tent};

/// The first argument that has this program make a tent. The path of the list follows it.
pub const WORD: &str = "make";

/// Makes the tent that the list in `file` describes,
/// runs its program or has it take orders when the list asks for either, and tells how that went.
/// The program gets the soft limit on open files that this process was started with, and the signals that come.
/// It returns the exit code when the list names no command that this process becomes.
/// A refusal means that the list itself cannot be followed, and that nothing it asks for was done.
pub fn make(file: &Path) -> Result<ExitCode, Refusal> {
    let mut files = kernel::keep_open_files()
        .map_err(|error| Refusal::because("the open files cannot be marked", error))?;
    // Who started this process may have set the signal to be ignored.
    kernel::keep_exit_statuses()
        .map_err(|error| Refusal::because("the exit statuses cannot be kept", error))?;
    let signals = Signals::catch()
        .map_err(|error| Refusal::because("the signals cannot be caught", error))?;
    let open_files = limit::raise()
        .map_err(|error| Refusal::because("the limit on open files cannot be raised", error))?;
    let content =
        fs::read(file).map_err(|error| Refusal::because("the list cannot be read", error))?;
    let mut list = List::read(&content)?;
    drop(content);
    let orders = Orders::take_from(&mut list, &mut files)?;
    let ending = Ending::take_from(&mut list, Origin { files, open_files });
    Ok(ending.finish(&tent::run(list, orders, open_files, signals)))
}

//! Makes one tent from a list in a file.

use std::fs;
use std::path::Path;
use std::process::ExitCode;

use crate::list::List;
use crate::refusal::Refusal;
use crate::stay::Signals;
use crate::{ending, kernel, limit, places, rooms, tent};

/// Makes the tent that the list in `file` describes, runs its program, and returns the program's exit code.
/// The program gets the soft limit on open files that this process was started with, and the signals that come.
pub fn make(file: &Path) -> Result<ExitCode, Refusal> {
    kernel::keep_open_files()
        .map_err(|error| Refusal::because("the open files cannot be marked", error))?;
    // Who started this process may have set the signal to be ignored.
    kernel::keep_exit_statuses()
        .map_err(|error| Refusal::because("the exit statuses cannot be kept", error))?;
    let signals = Signals::catch()
        .map_err(|error| Refusal::because("the signals cannot be caught", error))?;
    let content =
        fs::read(file).map_err(|error| Refusal::because("the list cannot be read", error))?;
    let list = List::read(&content)?;
    drop(content);
    places::refuse_unbuilt(&list)?;
    rooms::refuse_unbuilt(&list)?;
    ending::refuse_unbuilt(&list)?;
    let open_files = limit::raise()
        .map_err(|error| Refusal::because("the limit on open files cannot be raised", error))?;
    tent::run(list, open_files, signals)
}

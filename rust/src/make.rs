//! Makes one tent from a list in a file.

use std::fs;
use std::path::Path;
use std::process::ExitCode;

use crate::list::List;
use crate::refusal::Refusal;
use crate::{ending, places, rooms, shim, stay};

/// Makes the tent that the list in `file` describes, and returns the exit code of its program.
pub fn make(file: &Path) -> Result<ExitCode, Refusal> {
    let content = fs::read(file)
        .map_err(|error| Refusal::new(format!("the list cannot be read: {error}")))?;
    let list = List::read(&content)?;
    places::refuse_unbuilt(&list)?;
    stay::refuse_unbuilt(&list)?;
    shim::refuse_unbuilt(&list)?;
    rooms::refuse_unbuilt(&list)?;
    ending::refuse_unbuilt(&list)?;
    Err(Refusal::new("tenter-tent cannot make a tent yet"))
}

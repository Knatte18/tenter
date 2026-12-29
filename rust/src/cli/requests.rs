//! Does `tenter log`, which prints every line of the network log of the camp.

use std::ffi::OsStr;
use std::io;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::Path;

use super::columns::{Columns, Row};
use super::output::{tell, warn};
use super::{NO_VALUE, folder_in_camp, local_time, unwritten};
use crate::camp::Camp;
use crate::log::{self, Fault, Line};
use crate::refusal::Refusal;

/// Prints the log of the camp, oldest first, and says so when there is none.
pub fn show(found: &Camp) -> Result<(), Refusal> {
    print(found).map_err(|error| unwritten(&error))
}

/// Prints the log of the camp. An error is one of the output.
fn print(found: &Camp) -> io::Result<()> {
    let folder = found.records_folder();
    let camp_path = Path::new(OsStr::from_bytes(&found.path));
    let mut columns = Columns::new(["TIME", "FOLDER", "ADDRESS", "RESULT"])?;
    // The log can be too large for the memory, so it is read once for the widths and once more to be printed.
    log::read(&folder, |line| {
        if let Ok(line) = line {
            columns.fit(&row_of(&line, camp_path));
        }
        Ok(())
    })?;
    let mut is_whole = true;
    log::read(&folder, |line| match line {
        Ok(line) => columns.print(&row_of(&line, camp_path)),
        Err(fault) => {
            is_whole = false;
            warn_of(&fault);
            Ok(())
        }
    })?;
    if !columns.has_rows && is_whole {
        tell(b"nothing is logged");
    }
    columns.finish()
}

/// Warns of a part of the log that cannot be read.
pub fn warn_of(fault: &Fault) {
    warn(&[b"a part of the log is left out: ", fault.text.as_slice()].concat());
}

/// Returns the address of a request as it is printed.
pub fn address_text(address: &str) -> &str {
    if address.is_empty() {
        "no address"
    } else {
        address
    }
}

/// Returns the time, folder, address and result of a line, for a camp that covers `camp_path`.
fn row_of(line: &Line, camp_path: &Path) -> Row<4> {
    let folder = if line.folder.is_empty() {
        NO_VALUE.into()
    } else {
        let folder = folder_in_camp(camp_path, Path::new(&line.folder));
        folder.into_os_string().into_vec()
    };
    let (address, result) = if line.is_full {
        let full = "the log of this day is full, so the rest of the day is only counted";
        (NO_VALUE, full.into())
    } else if let Some(counts) = &line.counts {
        let counts: Vec<String> = counts
            .iter()
            .map(|(outcome, count)| format!("{count} {outcome}"))
            .collect();
        let counts = counts.join("; ");
        (NO_VALUE, format!("without a line of their own: {counts}"))
    } else {
        (address_text(&line.address), result_of(line))
    };
    [
        local_time(line.time).into_bytes(),
        folder,
        address.into(),
        result.into_bytes(),
    ]
}

/// Returns what happened to the request of a line, with what else is known about it.
fn result_of(line: &Line) -> String {
    let mut details = Vec::new();
    if !line.method.is_empty() {
        let request = format!("{} {}", line.method, line.path);
        details.push(request.trim().to_owned());
    }
    if line.count > 0 {
        details.push(format!("{} more in that minute", line.count));
    }
    if details.is_empty() {
        return line.outcome.clone();
    }
    format!("{} ({})", line.outcome, details.join("; "))
}

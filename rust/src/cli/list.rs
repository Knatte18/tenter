//! Does `tenter list`, which prints the live tents of the camp.

use std::ffi::OsStr;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::Path;

use super::columns::{Row, print_rows};
use super::output::{tell, warn};
use super::{
    NO_VALUE, UNKNOWN, current_camp, folder_in_camp, text_cell, time_cell, unread, unwritten,
};
use crate::camp::{Camps, State};
use crate::refusal::Refusal;

/// Prints the live tents of the camp that covers the current folder, those that were started first before the others.
/// It says so when the camp has crashed, since its tents then have no network.
pub fn list(camps: &Camps) -> Result<(), Refusal> {
    let found = current_camp(camps, ": tenter up starts one")?;
    if found.state == State::Crashed {
        let words: [&[u8]; 3] = [
            b"the camp of ",
            &found.tenter_folder,
            b" has crashed, so its tents have no network: run tenter up to start it again",
        ];
        warn(&words.concat());
    }
    let tents = camps.tents_of(&found).map_err(|failure| unread(&failure))?;
    if tents.is_empty() {
        tell(b"the camp has no live tents");
    }
    let camp_path = Path::new(OsStr::from_bytes(&found.path));
    let rows: Vec<Row<5>> = tents
        .iter()
        .map(|tent| {
            let mut folder = tent.start_folder.clone();
            if !folder.is_empty() {
                let shown = folder_in_camp(camp_path, Path::new(OsStr::from_bytes(&folder)));
                folder = shown.into_os_string().into_vec();
            }
            [
                text_cell(&tent.program),
                text_cell(&folder),
                time_cell(tent.started),
                tent.process_id.to_string().into_bytes(),
                packs_cell(tent.without.as_deref()),
            ]
        })
        .collect();
    print_rows(
        ["PROGRAM", "FOLDER", "STARTED", "PROCESS", "WITHOUT"],
        &rows,
    )
    .map_err(|error| unwritten(&error))
}

/// Returns the cell for the names of packs, which are not given when they are unknown.
fn packs_cell(names: Option<&[Vec<u8>]>) -> Vec<u8> {
    match names {
        None => UNKNOWN.into(),
        Some([]) => NO_VALUE.into(),
        Some(names) => names.join(b", ".as_slice()),
    }
}

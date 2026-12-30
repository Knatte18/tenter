//! Does `tenter camps`, which prints every camp of the user, as a table or as JSON.

use std::io::{self, Write};

use serde::Serialize;

use super::columns::{Row, print_rows};
use super::output::{Output, readable, tell, warn};
use super::{known_moment, text_cell, time_cell, unread, unwritten};
use crate::camp::{Camps, ListedCamp, State};
use crate::refusal::Refusal;

/// A camp as a program reads it. A field is `null` when its value is unknown.
#[derive(Serialize)]
struct CampForProgram {
    path: Option<String>,
    state: Option<&'static str>,
    tents: Option<usize>,
    /// In the form of RFC 3339, in UTC.
    started: Option<String>,
    policy: Option<String>,
    /// Whether the process that runs commands outside lives, which is left out for a camp without such commands.
    #[serde(skip_serializing_if = "Option::is_none")]
    door: Option<&'static str>,
    /// The text of the warning about the camp, which is left out when there is none.
    #[serde(skip_serializing_if = "Option::is_none")]
    fault: Option<String>,
}

/// Prints every camp, sorted by the path it covers. The current folder makes no difference.
/// With `is_for_program` it prints them for a program to read.
pub fn camps(camps: &Camps, is_for_program: bool) -> Result<(), Refusal> {
    let listed = camps.list().map_err(|failure| unread(&failure))?;
    if listed.is_empty() {
        tell(b"there is no camp");
    }
    for fault in listed.iter().filter_map(fault_text) {
        warn(&fault);
    }
    let printed = if is_for_program {
        print_as_json(&listed)
    } else {
        print_as_table(&listed)
    };
    printed.map_err(|error| unwritten(&error))
}

/// Returns the warning about a camp of which something could not be read.
fn fault_text(camp: &ListedCamp) -> Option<Vec<u8>> {
    if camp.faults.is_empty() {
        return None;
    }
    let faults: Vec<Vec<u8>> = camp.faults.iter().map(|fault| fault.text()).collect();
    let faults = faults.join(&b'\n');
    Some([b"not all is known about a camp: ", faults.as_slice()].concat())
}

/// Prints a row for each camp, in the order given.
fn print_as_table(listed: &[ListedCamp]) -> io::Result<()> {
    let rows: Vec<Row<5>> = listed
        .iter()
        .map(|camp| {
            [
                text_cell(&camp.path),
                camp.state.word().into(),
                camp.live_tents.to_string().into_bytes(),
                time_cell(camp.started),
                text_cell(&camp.tenter_folder),
            ]
        })
        .collect();
    print_rows(["PATH", "STATE", "TENTS", "STARTED", "POLICY"], &rows)
}

/// Prints the camps as one JSON array, in the order given.
fn print_as_json(listed: &[ListedCamp]) -> io::Result<()> {
    let described: Vec<CampForProgram> = listed
        .iter()
        .map(|camp| CampForProgram {
            path: known_text(&camp.path),
            state: camp.is_state_known.then(|| camp.state.word()),
            tents: camp.are_tents_counted.then_some(camp.live_tents),
            started: known_moment(camp.started).map(|moment| moment.to_string()),
            policy: known_text(&camp.tenter_folder),
            door: camp.has_door.map(|lives| {
                let state = if lives {
                    State::Running
                } else {
                    State::Crashed
                };
                state.word()
            }),
            fault: fault_text(camp).map(|text| readable(&text)),
        })
        .collect();
    let mut text = serde_json::to_vec_pretty(&described)?;
    text.push(b'\n');
    Output::open()?.write_all(&text)
}

/// Returns the bytes as text, with U+FFFD for each byte that is not UTF-8, and nothing when there are none.
fn known_text(bytes: &[u8]) -> Option<String> {
    let mut text = String::with_capacity(bytes.len());
    for chunk in bytes.utf8_chunks() {
        text.push_str(chunk.valid());
        text.extend(chunk.invalid().iter().map(|_| char::REPLACEMENT_CHARACTER));
    }
    (!text.is_empty()).then_some(text)
}

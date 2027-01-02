//! The git doorman: which requests it takes and in which checkout, the rooms that it runs git in,
//! the serving of the tents as a part of the camp daemon, and the clearing up after it.
//!
//! The clearing up reads the notes of the git commands that a killed camp daemon left running,
//! which `docs/design/git.md` tells about, ends what is left of them, and removes the locks that git left.

mod attributes;
mod branches;
mod changes;
pub mod commands;
mod covers;
mod far_git;
pub mod git_names;
mod history;
mod hooks;
mod index;
pub mod judge;
mod left_out;
mod links;
mod locks;
mod made;
pub mod maker;
mod notes;
mod objects;
pub mod pathspecs;
mod push;
pub mod push_address;
mod questions;
pub mod reach;
pub mod request;
pub mod rooms;
mod selection;
pub mod serve;
pub mod settings;
pub mod your_settings;

use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;
use std::time::Instant;

use crate::doors::door::doorway::stop_left;
use crate::faults::failure;
use crate::finished::List;

/// The name of the folder in the camp's that holds the notes.
const NOTES_FOLDER: &str = "commands";

/// The name of the folder in the camp's that holds the folders of the git rooms.
const ROOMS_FOLDER: &str = "rooms";

/// The name of the folder in the camp's that marks each git which reaches another machine.
const PUSHES_FOLDER: &str = "pushes";

/// What the name of a note ends with while it is written.
const UNFINISHED: &[u8] = b".new";

/// Ends the pushes and the other commands that are noted in the camp's folder, and removes their locks, their notes
/// and the folder of every room. The camp must have no daemon meanwhile.
/// It clears up all it can, and the error says in one line each what is left for the user to look at.
/// While one of the commands cannot be ended, it removes no lock, no note and no folder.
pub fn clear_killed(camp_folder: &Path) -> Result<(), Vec<u8>> {
    clear_killed_by(camp_folder, None)
}

/// Does what `clear_killed` does, and stops when the time `by` has come, when there is one.
/// What is noted then stays, with the locks, for the next time.
fn clear_killed_by(camp_folder: &Path, by: Option<Instant>) -> Result<(), Vec<u8>> {
    let folder = camp_folder.join(NOTES_FOLDER);
    let mut errors = Vec::new();
    let mut left = Vec::new();
    let mut may_live = false;
    if let Err(error) = stop_left(&camp_folder.join(PUSHES_FOLDER), far_git::GRACE) {
        errors.push(format!("a push may still run: {error}").into_bytes());
        may_live = true;
    }
    for path in notes::paths(&folder)? {
        // Git is started only after a note is finished.
        if path.as_os_str().as_bytes().ends_with(UNFINISHED) {
            continue;
        }
        if by.is_some_and(|by| Instant::now() >= by) {
            errors.push(
                b"the time to clear up is over, and what is left stays for the next start".to_vec(),
            );
            may_live = true;
            break;
        }
        match notes::read(&path) {
            Ok(note) => {
                if let Err(error) = note.end_first_process(by) {
                    errors.push(error);
                    may_live = true;
                }
                left.push(note);
            }
            Err(error) => errors.push(error),
        }
    }
    // Two commands can share a folder, so no lock is removed while any of them may live.
    if !may_live {
        for note in &left {
            locks::remove(note, &mut errors);
        }
        // A room for questions has a folder but no note, since git cannot write there.
        for folder in [folder, camp_folder.join(ROOMS_FOLDER)] {
            match fs::remove_dir_all(&folder) {
                Err(error) if error.kind() != ErrorKind::NotFound => {
                    errors.push(failure("remove", &folder, error));
                }
                _ => {}
            }
        }
    }
    if errors.is_empty() {
        Ok(())
    } else {
        Err(errors.join(&b'\n'))
    }
}

/// Reads a finished list in its JSON form.
fn read_list(content: &[u8]) -> Result<List, Vec<u8>> {
    serde_json::from_slice(content)
        .map_err(|error| format!("the finished list cannot be read: {error}").into_bytes())
}

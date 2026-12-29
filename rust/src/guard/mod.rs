//! The git guard: which requests it takes and in which checkout, the rooms that it runs git in,
//! the serving of the tents as a part of the camp daemon, and the clearing up after it.
//!
//! The clearing up reads the notes of the git commands that a killed camp daemon left running,
//! which `docs/design/git.md` tells about, ends what is left of them, and removes the locks that git left.

mod attributes;
pub mod commands;
mod covers;
pub mod git_names;
mod hooks;
pub mod judge;
mod left_out;
mod locks;
mod made;
pub mod maker;
mod notes;
pub mod pathspecs;
mod questions;
pub mod request;
pub mod rooms;
mod selection;
pub mod serve;
pub mod settings;
mod turns;
pub mod waiting;
pub mod your_settings;

use std::fmt::Display;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;
use std::time::Instant;

use serde::{Deserialize, Serialize};

use crate::finished::List;
use crate::list::{Bytes, FullPath};

/// The first argument that asks to clear up after the git commands of a camp whose daemon was killed.
pub(crate) const WORD: &str = "clear-up-after-git";

/// The name of the folder in the camp's that holds the notes.
const NOTES_FOLDER: &str = "commands";

/// The name of the folder in the camp's that holds the folders of the git rooms.
const ROOMS_FOLDER: &str = "rooms";

/// What the name of a note ends with while it is written.
const UNFINISHED: &[u8] = b".new";

/// Which camp is to be cleared up.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct Question {
    /// The folder of the camp, in the runtime folder.
    camp_folder: FullPath,
}

/// What is left for the user to look at, or nothing.
#[derive(Serialize)]
pub(crate) struct Answer {
    error: Option<Bytes>,
}

/// Clears up the camp that the question names.
pub(crate) fn answer(question: Question) -> Answer {
    let cleared = clear_killed(question.camp_folder.as_path());
    Answer {
        error: cleared.err().map(Bytes::from),
    }
}

/// Ends the commands that are noted in the camp's folder, and removes their locks, their notes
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

/// Returns the words that say what could not be done with the path, and why. A path need not be valid text.
pub(crate) fn failure(doing: &str, path: &Path, error: impl Display) -> Vec<u8> {
    let start = format!("{doing} ");
    let reason = format!(": {error}");
    [
        start.as_bytes(),
        path.as_os_str().as_bytes(),
        reason.as_bytes(),
    ]
    .concat()
}

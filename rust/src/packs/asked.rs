//! Answers the question that has the missing packs of a camp copied.

use std::os::unix::ffi::OsStringExt;

use serde::{Deserialize, Serialize};

use super::{Collection, Folders, Scope, Updated};
use crate::list::{Bytes, FullPath, Text};

/// The first argument that has the missing packs of a camp copied.
/// The number of the open lock on `.tenter` follows it.
pub const WORD: &str = "copy-missing-packs";

/// Which packs are to be copied.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Question {
    /// The folder that holds the policy, looked up.
    tenter_folder: FullPath,
    /// The names of the packs, each once. Those that are not shipped, or are there, are passed over.
    packs: Vec<Text>,
}

/// What was done.
#[derive(Serialize)]
pub struct Answer {
    copied: Vec<Copied>,
    /// Why the packs could not all be copied, when that is so.
    error: Option<Bytes>,
}

/// A pack that was copied.
#[derive(Serialize)]
struct Copied {
    name: Bytes,
    /// The full path of the copy's file.
    file: Bytes,
}

/// Finishes a move that was cut off, copies the packs that are missing, and returns what was done.
/// The lock on `.tenter` must be held for one writer.
pub fn answer(question: Question) -> Answer {
    let tenter_folder = question.tenter_folder.as_path();
    let folders = Folders {
        packs: tenter_folder.join("packs"),
        records: tenter_folder.with_file_name(".tenter"),
    };
    let names: Vec<&[u8]> = question.packs.iter().map(Text::as_bytes).collect();
    let mut done = Updated::default();
    let result =
        Collection::shipped().bring_up_to_date(&names, Scope::Missing, &folders, &mut done);
    let copied = done.copied.iter().map(|name| Copied {
        name: name.as_bytes().to_vec().into(),
        file: folders.copy_of(name).into_os_string().into_vec().into(),
    });
    Answer {
        copied: copied.collect(),
        error: result.err().map(|failure| failure.reason.into()),
    }
}

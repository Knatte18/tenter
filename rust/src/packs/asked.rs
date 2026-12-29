//! Answers the question that has the packs of a camp brought up to date.

use std::os::unix::ffi::OsStringExt;
use std::path::Path;

use serde::{Deserialize, Serialize};

use super::files::name_of_file;
use super::{Collection, Folders, Scope, Updated};
use crate::list::{Bytes, FullPath, Text};

/// The first argument that has the packs of a camp brought up to date.
/// The number of the open lock on `.tenter` follows it.
pub const WORD: &str = "bring-packs-up-to-date";

/// Which packs are to be brought up to date.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Question {
    /// The folder that holds the policy, looked up.
    tenter_folder: FullPath,
    /// The names of the packs, each once. Those that are not shipped are passed over.
    packs: Vec<Text>,
    /// Whether a copy that is there stays as it is.
    only_missing: bool,
}

/// What was done with each pack. One that was up to date is in none of the lists.
#[derive(Serialize)]
pub struct Answer {
    copied: Vec<Copied>,
    replaced: Vec<Bytes>,
    kept: Vec<Kept>,
    /// Why the packs could not all be brought up to date, when that is so.
    error: Option<Bytes>,
}

/// A pack that was copied.
#[derive(Serialize)]
struct Copied {
    name: Bytes,
    /// The full path of the copy's file.
    file: Bytes,
}

/// A pack whose copy stays as it is, since it is none that was ever shipped.
#[derive(Serialize)]
struct Kept {
    name: Bytes,
    /// The full path of the copy's file.
    file: Bytes,
    /// The full path of the file of the pack as this tenter ships it.
    shipped: Bytes,
}

/// Finishes a move that was cut off, brings the packs up to date, and returns what was done.
/// The lock on `.tenter` must be held for one writer.
pub fn answer(question: Question) -> Answer {
    let tenter_folder = question.tenter_folder.as_path();
    let folders = Folders {
        packs: tenter_folder.join("packs"),
        records: tenter_folder.with_file_name(".tenter"),
    };
    let names: Vec<&[u8]> = question.packs.iter().map(Text::as_bytes).collect();
    let scope = if question.only_missing {
        Scope::Missing
    } else {
        Scope::Old
    };
    let mut done = Updated::default();
    let result = Collection::shipped().bring_up_to_date(&names, scope, &folders, &mut done);
    let own = folders.own_copies();
    let copied = done.copied.iter().map(|name| Copied {
        name: written(name),
        file: path_of_file(&folders.packs, name),
    });
    let kept = done.kept.iter().map(|name| Kept {
        name: written(name),
        file: path_of_file(&folders.packs, name),
        shipped: path_of_file(&own, name),
    });
    Answer {
        copied: copied.collect(),
        replaced: done.replaced.iter().map(|name| written(name)).collect(),
        kept: kept.collect(),
        error: result.err().map(|failure| failure.reason.into()),
    }
}

/// Returns the name in the form that an answer has it in.
fn written(name: &str) -> Bytes {
    name.as_bytes().to_vec().into()
}

/// Returns the path of the pack's file in the folder, in the form that an answer has it in.
fn path_of_file(folder: &Path, name: &str) -> Bytes {
    let path = folder.join(name_of_file(name));
    path.into_os_string().into_vec().into()
}

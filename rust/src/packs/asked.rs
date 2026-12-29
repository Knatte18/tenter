//! Answers the question that has the packs of a camp brought up to date.

use serde::{Deserialize, Serialize};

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
    copied: Vec<Bytes>,
    replaced: Vec<Bytes>,
    kept: Vec<Bytes>,
    /// Why the packs could not all be brought up to date, when that is so.
    error: Option<Bytes>,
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
    Answer {
        copied: written(&done.copied),
        replaced: written(&done.replaced),
        kept: written(&done.kept),
        error: result.err().map(|failure| failure.reason.into()),
    }
}

/// Returns the names in the form that an answer has them in.
fn written(names: &[&str]) -> Vec<Bytes> {
    names
        .iter()
        .map(|name| name.as_bytes().to_vec().into())
        .collect()
}

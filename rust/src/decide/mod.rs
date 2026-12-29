//! Makes the finished list from a policy and its packs.
//! It also works out what a list means for the names that tenter protects, and for a program that a tent lacked.

mod absent;
mod caches;
mod folders;
mod levels;
mod lines;
mod links;
mod listed;
mod logins;
mod made;
mod making;
mod network;
mod programs;
mod put_in;
mod refused;
pub mod renewal;
mod repositories;
mod search;
mod second_names;
mod sources;

use std::env;
use std::os::unix::ffi::OsStringExt;
use std::path::PathBuf;

use serde::{Deserialize, Serialize};

use crate::finished::List;
use crate::list::{Bytes, Object, Text, nullable};
use crate::look_up;
use absent::Absence;
pub use listed::{WORD as LIST_WORD, answer as answer_list};

/// The first argument that asks about a tent that is gone.
pub const WORD: &str = "about-a-gone-tent";

/// What is asked about a tent that is gone.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Question {
    /// The finished list of the tent.
    list: Object<List>,
    /// The program that the tent did not find, without a slash. It has none when its program was started.
    #[serde(deserialize_with = "nullable")]
    program: Option<Text>,
}

/// What a tent that is gone has left behind, or why it did not find its program.
#[derive(Serialize)]
pub struct Answer {
    /// The protected names that were made since the list was. There are none when a program is asked about.
    names: Vec<Bytes>,
    /// The folders that could not be searched for such names to the end.
    unsearched: Vec<Bytes>,
    /// Why the program was not found, when one is asked about.
    absence: Option<Absence>,
}

/// Returns what is asked for, as the disk and the variable `PATH` of this process are now.
pub fn answer(question: Question) -> Answer {
    let Object(list) = question.list;
    if let Some(program) = question.program {
        let outside_path = env::var_os("PATH").unwrap_or_default();
        return Answer {
            names: Vec::new(),
            unsearched: Vec::new(),
            absence: Some(absent::why_absent(&list, &program, &outside_path)),
        };
    }
    let made = made::find_made_names(&list);
    Answer {
        names: written(made.names),
        unsearched: written(made.unsearched),
        absence: None,
    }
}

/// Returns the paths in the form that an answer has them in.
fn written(paths: Vec<PathBuf>) -> Vec<Bytes> {
    paths
        .into_iter()
        .map(|path| path.into_os_string().into_vec().into())
        .collect()
}

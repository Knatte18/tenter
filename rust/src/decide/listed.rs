//! Answers the question for the finished list of a tent.

use std::env;
use std::os::unix::ffi::OsStringExt;

use serde::de::Error;
use serde::{Deserialize, Deserializer, Serialize};

use super::logins::written_logins;
use super::making::{self, Input, Refused};
use super::sources::{self, Sources, State, Unread};
use crate::camp_path::Reason;
use crate::finished::{List, WrittenLogin};
use crate::list::{Bytes, FullPath, Text, nullable};

/// The first argument that asks for the finished list. The number of the open lock on `.tenter` follows it.
pub const WORD: &str = "finished-list";

/// Which finished list is asked for.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Question {
    /// The folder that holds the policy, looked up, as the other folders here are.
    pub tenter_folder: FullPath,
    pub project_folder: FullPath,
    pub start_folder: FullPath,
    /// The folder `tenter` in the user's folder under `/run/user`.
    pub runtime_folder: FullPath,
    /// The name of the user.
    pub user: Text,
    /// The paths given with `--write`, when there are any: full ones, as they were written.
    #[serde(deserialize_with = "written_paths")]
    pub only_write: Option<Vec<Text>>,
    /// The programs that tenter starts or is, as far as they were found.
    pub own_programs: Vec<FullPath>,
    /// What stands for a key, when a tent is made.
    #[serde(deserialize_with = "nullable")]
    pub false_key: Option<Text>,
    /// Whether a shipped pack without a copy is read from the program itself.
    pub with_uncopied: bool,
}

/// Takes paths that start at the top folder, and may hold `.` and `..`, or `null`.
fn written_paths<'de, D: Deserializer<'de>>(
    deserializer: D,
) -> Result<Option<Vec<Text>>, D::Error> {
    let paths: Option<Vec<Text>> = nullable(deserializer)?;
    if paths
        .iter()
        .flatten()
        .any(|path| !path.as_bytes().starts_with(b"/"))
    {
        return Err(D::Error::custom("a path is not full"));
    }
    Ok(paths)
}

/// The finished list, or why there is none. Exactly one of the three is there.
#[derive(Default, Serialize)]
pub struct Answer {
    /// The policy or a pack cannot be read.
    pub refusal: Option<Reason>,
    /// Packs must be copied first.
    unready: Option<Unready>,
    pub read: Option<Read>,
}

/// Which copying is left to do.
#[derive(Serialize)]
struct Unready {
    is_cut_off: bool,
    missing: Vec<Bytes>,
}

/// What was read, and what came of it.
#[derive(Serialize)]
pub struct Read {
    /// In the order they count.
    pub packs: Vec<Pack>,
    files: Vec<ReadFile>,
    /// Every login of the policy and the packs.
    pub logins: Vec<WrittenLogin>,
    /// Exactly one of this and `refused` is there.
    pub list: Option<List>,
    pub refused: Option<Refused>,
}

impl Read {
    /// Returns what was read from the file with the path in the `_tenter` folder, when it was read.
    pub(crate) fn content_of(&self, path: &[u8]) -> Option<&[u8]> {
        let mut files = self.files.iter();
        let file = files.find(|file| file.path.as_bytes() == path)?;
        Some(file.content.as_bytes())
    }
}

/// A pack in use.
#[derive(Serialize)]
pub struct Pack {
    pub name: Bytes,
    pub state: State,
}

/// A file that was read.
#[derive(Serialize)]
struct ReadFile {
    /// The path in the `_tenter` folder.
    path: Bytes,
    content: Bytes,
}

/// Returns the finished list of the policy, with the home folder and the variables of this process.
pub fn answer(question: Question) -> Answer {
    let folder = question.tenter_folder.as_path();
    let sources = match sources::read(folder, question.with_uncopied) {
        Ok(sources) => sources,
        Err(Unread::Refused(reason)) => return refusal(reason),
        Err(Unread::Unready {
            is_cut_off,
            missing,
        }) => {
            let missing = missing.into_iter().map(|name| name.into_bytes().into());
            return Answer {
                unready: Some(Unready {
                    is_cut_off,
                    missing: missing.collect(),
                }),
                ..Answer::default()
            };
        }
    };
    Answer {
        read: Some(made(&question, sources)),
        ..Answer::default()
    }
}

/// Returns the answer that the policy or a pack cannot be read.
fn refusal(reason: Reason) -> Answer {
    Answer {
        refusal: Some(reason),
        ..Answer::default()
    }
}

/// Makes the list from what was read.
fn made(question: &Question, mut sources: Sources) -> Read {
    let variable = |name| env::var_os(name).unwrap_or_default().into_vec();
    let (home, outside_path) = (variable("HOME"), variable("PATH"));
    let input = Input {
        sources: &sources,
        user: question.user.as_bytes(),
        false_key: question.false_key.as_ref().map_or(b"", Text::as_bytes),
        tenter_folder: &question.tenter_folder,
        project_folder: &question.project_folder,
        start_folder: &question.start_folder,
        runtime_folder: &question.runtime_folder,
        home: &home,
        outside_path: &outside_path,
        only_write: question.only_write.as_deref().unwrap_or_default(),
        own_programs: &question.own_programs,
    };
    let mut read_files = Vec::new();
    let (list, refused) = match making::make(&input, &mut read_files) {
        Ok(list) => (Some(list), None),
        Err(refused) => (None, Some(refused)),
    };
    let logins = written_logins(&sources);
    for (path, content) in read_files {
        if sources.files.iter().all(|(known, _)| *known != path) {
            sources.files.push((path, content));
        }
    }
    let packs = sources.packs.iter().map(|pack| Pack {
        name: pack.name.clone().into_bytes().into(),
        state: pack.state,
    });
    let packs = packs.collect();
    let files = sources.files.into_iter().map(|(path, content)| ReadFile {
        path: path.into(),
        content: content.into(),
    });
    Read {
        packs,
        files: files.collect(),
        logins,
        list,
        refused,
    }
}

//! Writes the list that a tent or a git room is made from, in the one exact form that the reader takes.

use serde::Serialize;

use super::{Bytes, FullPath, Program, User, VERSION, Variable};
use crate::filter::Made;
use crate::finished;

/// What differs between the lists of the git rooms.
pub(crate) struct ForRoom {
    pub kind: Made,
    /// No two have the same path.
    pub places: Vec<finished::Place>,
    /// Every variable but `PATH`.
    pub environment: Vec<Variable>,
    pub start_folder: FullPath,
    pub bwrap: FullPath,
    pub user: User,
    /// What the room runs, unless it takes orders.
    pub program: Option<Program>,
    /// The number of the open socket that orders come on.
    pub orders: Option<u32>,
}

/// What every tent is made from, but for its program and its way out.
pub(crate) struct ForTent {
    pub finished: finished::List,
    pub bwrap: FullPath,
    pub user: User,
    /// What the agent can read about its tent.
    pub explanation: Vec<u8>,
    /// What the tent has of git, when it has a program of that name.
    pub git: Option<GitOfTent>,
}

/// What a tent has of git.
pub(crate) struct GitOfTent {
    /// The looked-up path of the file that the name `git` leads to in the tent, and that the git shim is laid over.
    pub path: FullPath,
    /// The settings that hold for the whole tent, as the content of a file of settings. It can be empty.
    pub settings: Vec<u8>,
}

/// A list as it is written. What is always absent has the type that is written as `null` or an empty list.
#[derive(Serialize)]
struct Form<'a> {
    version: u64,
    kind: Made,
    finished: finished::List,
    bwrap: &'a FullPath,
    user: &'a User,
    explanation: Bytes,
    certificates: Option<()>,
    git: Option<&'a FullPath>,
    git_settings: Option<Bytes>,
    program: Option<&'a Program>,
    socket_folder: Option<()>,
    relays: [(); 0],
    outcome_file: &'a FullPath,
    first_process_file: Option<&'a FullPath>,
    at_end: Option<()>,
    orders: Option<u32>,
}

impl ForRoom {
    /// Returns the list, with the files where it is written how the room went and which its first process is.
    pub fn written(self, outcome_file: &FullPath, first_process_file: &FullPath) -> Vec<u8> {
        let finished = finished::List {
            places: self.places,
            environment: self.environment,
            ..finished::List::that_opens_nothing(self.start_folder)
        };
        encode(&Form {
            version: VERSION,
            kind: self.kind,
            finished,
            bwrap: &self.bwrap,
            user: &self.user,
            explanation: Bytes::default(),
            certificates: None,
            git: None,
            git_settings: None,
            program: self.program.as_ref(),
            socket_folder: None,
            relays: [],
            outcome_file,
            first_process_file: Some(first_process_file),
            at_end: None,
            orders: self.orders,
        })
    }
}

impl ForTent {
    /// Returns the list of a tent without a program, which is made, checked and ended.
    /// How that went is written in the file given.
    pub fn written_to_try(self, outcome_file: &FullPath) -> Vec<u8> {
        let (git, git_settings) = match self.git {
            // Without settings, the tent has no file for them.
            Some(GitOfTent { path, settings }) => {
                (Some(path), (!settings.is_empty()).then(|| settings.into()))
            }
            None => (None, None),
        };
        encode(&Form {
            version: VERSION,
            kind: Made::Tent,
            finished: self.finished,
            bwrap: &self.bwrap,
            user: &self.user,
            explanation: self.explanation.into(),
            certificates: None,
            git: git.as_ref(),
            git_settings,
            program: None,
            socket_folder: None,
            relays: [],
            outcome_file,
            first_process_file: None,
            at_end: None,
            orders: None,
        })
    }
}

/// Returns the list as the reader takes it.
fn encode(form: &Form) -> Vec<u8> {
    serde_json::to_vec(form).expect("a list holds nothing that JSON cannot")
}

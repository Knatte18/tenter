//! Writes the list that a tent or a git room is made from, in the one exact form that the reader takes.

use serde::Serialize;

use super::{Bytes, Command, FullPath, Moved, Program, Relay, User, VERSION, Variable};
use crate::filter::Made;
use crate::finished;

/// What a git room holds. No two of all these have the same path in the room.
#[derive(Default)]
pub(crate) struct RoomPlaces {
    pub places: Vec<finished::Place>,
    /// Only the room for the command has any.
    pub moved: Vec<Moved>,
}

/// What differs between the lists of the git rooms.
pub(crate) struct ForRoom {
    pub kind: Made,
    pub holds: RoomPlaces,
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
    /// The program that gives the tent a group of its own, when the finished list limits its memory and only then.
    pub systemd_run: Option<FullPath>,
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
    /// The content of the ignore file that the settings name, when they name one.
    pub ignored: Option<Vec<u8>>,
}

/// What a tent has when a program runs in it, and its way out.
pub(crate) struct ForProgram {
    pub program: Program,
    /// The certificates that programs in the tent trust, when an entry needs them.
    pub certificates: Option<Vec<u8>>,
    /// The folder with the sockets that lead out of the tent.
    pub socket_folder: FullPath,
    /// No two have the same port.
    pub relays: Vec<Relay>,
    /// Where the tent's first process is written before the program starts.
    pub first_process_file: FullPath,
    /// What the process that made the tent becomes when the tent is gone. It gets the exit code as its last argument.
    pub at_end: Command,
}

/// A list as it is written.
#[derive(Serialize)]
struct Form<'a> {
    version: u64,
    kind: Made,
    finished: finished::List,
    moved: Vec<Moved>,
    bwrap: &'a FullPath,
    systemd_run: Option<&'a FullPath>,
    user: &'a User,
    explanation: Bytes,
    certificates: Option<Bytes>,
    git: Option<&'a FullPath>,
    git_settings: Option<Bytes>,
    git_ignored: Option<Bytes>,
    program: Option<&'a Program>,
    socket_folder: Option<&'a FullPath>,
    relays: &'a [Relay],
    outcome_file: &'a FullPath,
    first_process_file: Option<&'a FullPath>,
    at_end: Option<&'a Command>,
    orders: Option<u32>,
}

impl ForRoom {
    /// Returns the list, with the files where it is written how the room went and which its first process is.
    pub fn written(self, outcome_file: &FullPath, first_process_file: &FullPath) -> Vec<u8> {
        let finished = finished::List {
            places: self.holds.places,
            environment: self.environment,
            ..finished::List::that_opens_nothing(self.start_folder)
        };
        encode(&Form {
            version: VERSION,
            kind: self.kind,
            finished,
            moved: self.holds.moved,
            bwrap: &self.bwrap,
            systemd_run: None,
            user: &self.user,
            explanation: Bytes::default(),
            certificates: None,
            git: None,
            git_settings: None,
            git_ignored: None,
            program: self.program.as_ref(),
            socket_folder: None,
            relays: &[],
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
        self.written_with(outcome_file, None)
    }

    /// Returns the list of a tent that runs a program. How that went is written in the file given.
    pub fn written(self, outcome_file: &FullPath, run: ForProgram) -> Vec<u8> {
        self.written_with(outcome_file, Some(run))
    }

    /// Returns the list, with what the tent has for its program when it runs one.
    fn written_with(self, outcome_file: &FullPath, mut run: Option<ForProgram>) -> Vec<u8> {
        let certificates = run.as_mut().and_then(|run| run.certificates.take());
        let run = run.as_ref();
        let (git, git_settings, git_ignored) = match self.git {
            // Without settings, the tent has no file for them.
            Some(git) => (
                Some(git.path),
                (!git.settings.is_empty()).then(|| git.settings.into()),
                git.ignored.map(Bytes::from),
            ),
            None => (None, None, None),
        };
        encode(&Form {
            version: VERSION,
            kind: Made::Tent,
            finished: self.finished,
            moved: Vec::new(),
            bwrap: &self.bwrap,
            systemd_run: self.systemd_run.as_ref(),
            user: &self.user,
            explanation: self.explanation.into(),
            certificates: certificates.map(Bytes::from),
            git: git.as_ref(),
            git_settings,
            git_ignored,
            program: run.map(|run| &run.program),
            socket_folder: run.map(|run| &run.socket_folder),
            relays: run.map_or(&[], |run| &run.relays),
            outcome_file,
            first_process_file: run.map(|run| &run.first_process_file),
            at_end: run.map(|run| &run.at_end),
            orders: None,
        })
    }
}

/// Returns the list as the reader takes it.
fn encode(form: &Form) -> Vec<u8> {
    serde_json::to_vec(form).expect("a list holds nothing that JSON cannot")
}

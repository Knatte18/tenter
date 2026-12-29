//! Writes the list that a git room is made from, in the one exact form that the reader takes.

use serde::Serialize;

use super::{Bytes, FullPath, Program, Text, User, VERSION, Variable};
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

/// A list as it is written. What is always absent in a room has the type that is written as `null` or an empty list.
#[derive(Serialize)]
struct Form<'a> {
    version: u64,
    kind: Made,
    finished: finished::List,
    bwrap: &'a FullPath,
    user: &'a User,
    explanation: Bytes,
    certificates: Option<()>,
    git: Option<()>,
    git_settings: Option<()>,
    program: Option<&'a Program>,
    socket_folder: Option<()>,
    relays: [(); 0],
    outcome_file: &'a FullPath,
    first_process_file: &'a FullPath,
    at_end: Option<()>,
    orders: Option<u32>,
}

impl ForRoom {
    /// Returns the list, with the files where it is written how the room went and which its first process is.
    pub fn written(self, outcome_file: &FullPath, first_process_file: &FullPath) -> Vec<u8> {
        let empty = || Text::new(Vec::new()).expect("an empty text holds no zero byte");
        let finished = finished::List {
            version: finished::VERSION,
            places: self.places,
            skipped: Vec::new(),
            folders_to_make: Vec::new(),
            repositories: Vec::new(),
            warnings: Vec::new(),
            notes: Vec::new(),
            environment: self.environment,
            search_path: Vec::new(),
            programs: Vec::new(),
            start_folder: self.start_folder,
            project_folder: empty(),
            protected_names: Vec::new(),
            policy_folders: Vec::new(),
            caches: Vec::new(),
            opened_in_caches: Vec::new(),
            network: Vec::new(),
            every_address: false,
            entries: Vec::new(),
            logins: Vec::new(),
            false_key: None,
            home: empty(),
            outside_path: empty(),
            widest: Vec::new(),
        };
        let form = Form {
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
            first_process_file,
            at_end: None,
            orders: self.orders,
        };
        serde_json::to_vec(&form).expect("a list holds nothing that JSON cannot")
    }
}

//! Reads the policy and the packs of a tent, and makes its finished list of them.

use std::collections::BTreeMap;

use super::closing::Closing;
use super::logins::written_logins;
use super::looser::Looser;
use super::making::{self, Finished, Input, Refused};
use super::outside::outside_commands;
use super::programs::ReplacedValue;
use super::sources::{self, Sources, State, Unread};
use crate::finished::{Agreement, List};
use crate::list::{FullPath, Text};

/// Which finished list is asked for.
pub struct Question {
    /// The folder that holds the policy, looked up, as the other folders here are.
    pub tenter_folder: FullPath,
    pub project_folder: FullPath,
    pub start_folder: FullPath,
    /// The folder `tenter` in the user's folder under `/run/user`.
    pub runtime_folder: FullPath,
    /// The name of the user.
    pub user: Text,
    /// The paths given with `--write`, when there are any: full ones, which may hold `.` and `..`.
    pub only_write: Option<Vec<Text>>,
    /// The packs given with `--without`, which count as ones that the policy does not name.
    pub without: Vec<Text>,
    /// The programs that tenter starts or is, as far as they were found.
    pub own_programs: Vec<FullPath>,
    /// The program that tenter starts besides for a tent with a limit on its memory, when it was found.
    pub systemd_run: Option<FullPath>,
    /// What stands for a key, when a tent is made.
    pub false_key: Option<Text>,
    /// Whether a shipped pack without a copy is read from the program itself.
    pub with_uncopied: bool,
    /// What the list opens beyond the lines, when it is to be a looser one.
    pub looser: Option<Looser>,
}

/// What was read, and what came of it.
pub struct Read {
    /// In the order they count.
    pub packs: Vec<Pack>,
    /// The content of each file that was read, by its path in the `_tenter` folder.
    pub files: BTreeMap<Vec<u8>, Vec<u8>>,
    /// Everything in the policy and the packs that needs a yes from the user.
    pub agreement: Agreement,
    pub list: Result<List, Refused>,
    /// What the lines close, and nothing when they give no list.
    pub closing: Closing,
    /// The values of packs that the policy gives others in place of. There are none when the lines give no list.
    pub replaced_values: Vec<ReplacedValue>,
}

/// A pack in use.
pub struct Pack {
    pub name: String,
    pub state: State,
}

/// Returns what the policy and its packs give for the question.
/// `variable` returns the value of an environment variable outside the tent, when it is set.
pub fn read_list(
    question: &Question,
    variable: &dyn Fn(&str) -> Option<Vec<u8>>,
) -> Result<Read, Unread> {
    let folder = question.tenter_folder.as_path();
    let sources = sources::read(folder, &question.without, question.with_uncopied)?;
    let (made, read_files) = made(question, &sources, variable);
    let (list, closing, replaced_values) = match made {
        Ok(made) => (Ok(made.list), made.closing, made.replaced_values),
        Err(refused) => (Err(refused), Closing::default(), Vec::new()),
    };
    let agreement = Agreement {
        logins: written_logins(&sources),
        outside: outside_commands(&sources, &variable("PATH").unwrap_or_default()),
        // These stand in the settings of the repositories.
        pushes: Vec::new(),
    };
    let packs = sources.packs.into_iter().map(|pack| Pack {
        name: pack.name,
        state: pack.state,
    });
    let packs = packs.collect();
    let mut files: BTreeMap<_, _> = sources.files.into_iter().collect();
    for (path, content) in read_files {
        // What the lines were read from counts, also when the file has changed since.
        files.entry(path).or_insert(content);
    }
    Ok(Read {
        packs,
        files,
        agreement,
        list,
        closing,
        replaced_values,
    })
}

/// A path in the `_tenter` folder, and what the file there holds.
type ReadFile = (Vec<u8>, Vec<u8>);

/// Makes the list from what was read, and returns it with what the lines say beside it,
/// and with the ready-made files that were read for it.
fn made(
    question: &Question,
    sources: &Sources,
    variable: &dyn Fn(&str) -> Option<Vec<u8>>,
) -> (Result<Finished, Refused>, Vec<ReadFile>) {
    let home = variable("HOME").unwrap_or_default();
    let outside_path = variable("PATH").unwrap_or_default();
    let input = Input {
        sources,
        user: question.user.as_bytes(),
        false_key: question.false_key.as_ref().map_or(b"", Text::as_bytes),
        tenter_folder: &question.tenter_folder,
        project_folder: &question.project_folder,
        start_folder: &question.start_folder,
        runtime_folder: &question.runtime_folder,
        home: &home,
        outside_path: &outside_path,
        variable,
        only_write: question.only_write.as_deref().unwrap_or_default(),
        own_programs: &question.own_programs,
        systemd_run: question.systemd_run.as_ref(),
        looser: question.looser.as_ref(),
    };
    let mut read_files = Vec::new();
    let list = making::make(&input, &mut read_files);
    (list, read_files)
}

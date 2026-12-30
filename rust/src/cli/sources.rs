//! Reads the policy and the packs for a tent, and copies the shipped packs that are missing first.
//! Whoever reads or writes them holds the lock on `.tenter`, so that nobody sees a part of a pack.

use std::path::Path;

use super::output::{readable, tell};
use super::starting::list_for;
use super::unread;
use crate::camp::{Camp, Lock, lock_records, records_folder};
use crate::decide::{ListQuestion, ReadList, Unread};
use crate::look_up::as_path;
use crate::packs::{Collection, Folders, Scope, Updated};
use crate::refusal::Refusal;

/// The name of the folder in `_tenter` that holds the packs.
const PACKS_NAME: &str = "packs";

/// Returns where the packs lie of the project with the `_tenter` folder.
pub fn pack_folders(tenter_folder: &Path) -> Folders {
    Folders {
        packs: tenter_folder.join(PACKS_NAME),
        records: records_folder(tenter_folder),
    }
}

/// Tells the user which packs were copied.
pub fn tell_copied(done: &Updated, folders: &Folders) {
    for name in &done.copied {
        let file = folders.copy_of(name);
        let words: [&[u8]; 4] = [
            b"copied the pack ",
            name.as_bytes(),
            b" to ",
            file.as_os_str().as_encoded_bytes(),
        ];
        tell(&words.concat());
    }
}

/// Returns what was read for the question, which must be about the camp and read no pack without a copy.
/// Nobody changes the policy or the packs until the lock is dropped.
/// It first finishes a copying that was cut off, and copies the shipped packs that are missing.
pub fn open_sources(camp: &Camp, question: &ListQuestion) -> Result<(Lock, ReadList), Refusal> {
    let tenter_folder = as_path(&camp.tenter_folder);
    // The packs that were to be copied so far, once anything was.
    let mut copied: Option<Vec<String>> = None;
    loop {
        let missing = match read_sources(camp, question, copied.as_deref())? {
            Sources::Read(opened) => return Ok(*opened),
            Sources::Missing(names) => names,
        };
        complete_packs(&missing, tenter_folder)?;
        copied.get_or_insert_default().extend(missing);
    }
}

/// What one reading of the policy and the packs gave.
enum Sources {
    Read(Box<(Lock, ReadList)>),
    /// These packs must be copied first, or a copying must be finished when there are none.
    Missing(Vec<String>),
}

/// Reads the policy and the packs once. `copied` holds the packs that were to be copied before, once anything was,
/// and it is refused when one of them is missing again.
fn read_sources(
    camp: &Camp,
    question: &ListQuestion,
    copied: Option<&[String]>,
) -> Result<Sources, Refusal> {
    let Some(lock) = camp.share_records().map_err(|failure| unread(&failure))? else {
        return Ok(Sources::Missing(Vec::new()));
    };
    let (is_cut_off, missing) = match list_for(question) {
        Ok(read) => return Ok(Sources::Read(Box::new((lock, read)))),
        Err(Unread::Refused(reason)) => return Err(Refusal::new(readable(&reason.words()))),
        Err(Unread::Unready {
            is_cut_off,
            missing,
        }) => (is_cut_off, missing),
    };
    let is_copied = |name: &String| copied.unwrap_or_default().contains(name);
    if is_cut_off && copied.is_some() || missing.iter().any(is_copied) {
        return Err(Refusal::new(
            "the packs were changed while tenter copied them, so run the command again",
        ));
    }
    Ok(Sources::Missing(missing))
}

/// Finishes a copying that was cut off, copies those of the shipped packs that are missing, and tells the user about it.
fn complete_packs(names: &[String], tenter_folder: &Path) -> Result<(), Refusal> {
    let _lock = lock_records(tenter_folder).map_err(|failure| unread(&failure))?;
    let folders = pack_folders(tenter_folder);
    let names: Vec<&[u8]> = names.iter().map(String::as_bytes).collect();
    let mut done = Updated::default();
    let result =
        Collection::shipped().bring_up_to_date(&names, Scope::Missing, &folders, &mut done);
    tell_copied(&done, &folders);
    result.map_err(|failure| Refusal::new(readable(&failure.reason)))
}

//! The files that say what a camp and a tent are. Another program writes them, and `docs/design/rust.md` tells their forms.

use std::fs;
use std::io::ErrorKind;
use std::path::Path;

use serde::Deserialize;
use serde::de::DeserializeOwned;

use crate::list::{Bytes, Object};

/// The only form of a tent's record that is read in full.
const TENT_VERSION: i64 = 4;

/// The name of a camp's record in the camp's folder.
pub(super) const CAMP_FILE: &str = "camp.json";

/// What a camp's record tells about the camp's name.
#[derive(Deserialize)]
struct CampForm {
    tenter_folder: Option<Bytes>,
}

/// What every form of a tent's record has.
#[derive(Deserialize)]
struct KeptForm {
    version: i64,
    process_id: i64,
    first_process_start: u64,
}

/// The file about a tent's first process, which goes before the tent's record.
#[derive(Deserialize)]
struct FirstProcessForm {
    first_process_start: u64,
}

/// What the record of the one form that is read in full tells beside that.
#[derive(Deserialize)]
struct ShownForm {
    program: Bytes,
    start_folder: Bytes,
    /// In seconds since 1970, and 0 when it is unknown.
    started: i64,
}

/// What the record of a tent says.
pub(super) struct Tent {
    /// The process that made the tent, and ends with it.
    process_id: i64,
    /// In the kernel's clock ticks since the machine started, and 0 until the tent is made.
    pub first_process_start: u64,
    /// Whether another version of tenter wrote the record in a form of its own.
    pub has_other_form: bool,
    /// Can be missing in a record of another form.
    shown: Option<ShownForm>,
}

impl Tent {
    /// Returns what the files in the folder of a tent say, and nothing when they cannot be read.
    pub fn read(folder: &Path) -> Option<Self> {
        let content = fs::read(folder.join("tent.json")).ok()?;
        let kept: KeptForm = read_object(&content)?;
        let has_other_form = kept.version != TENT_VERSION;
        let shown = read_object(&content);
        if shown.is_none() && !has_other_form {
            return None;
        }
        let first_process_start = match fs::read(folder.join("first-process")) {
            Ok(content) => read_object::<FirstProcessForm>(&content)?.first_process_start,
            Err(error) if error.kind() == ErrorKind::NotFound => kept.first_process_start,
            Err(_) => return None,
        };
        Some(Self {
            process_id: kept.process_id,
            first_process_start,
            has_other_form,
            shown,
        })
    }

    /// Returns when the tent was asked for, in seconds since 1970, and 0 when that is unknown.
    pub fn started(&self) -> i64 {
        self.shown.as_ref().map_or(0, |shown| shown.started)
    }

    /// Returns the words that tell the user which tent is meant.
    pub fn describe(&self) -> Vec<u8> {
        let ending = format!(", which process {} runs", self.process_id);
        let known = self.shown.as_ref();
        let is_told = |text: &Bytes| !text.as_bytes().is_empty();
        match known.filter(|shown| is_told(&shown.program) && is_told(&shown.start_folder)) {
            Some(shown) => {
                let words: [&[u8]; 5] = [
                    b"the tent of ",
                    shown.program.as_bytes(),
                    b" in ",
                    shown.start_folder.as_bytes(),
                    ending.as_bytes(),
                ];
                words.concat()
            }
            None => format!("a tent{ending}").into_bytes(),
        }
    }
}

/// Returns the path of the `_tenter` of the camp with the folder given, and nothing when its record does not tell.
pub(super) fn tenter_folder_of(camp_folder: &Path) -> Option<Bytes> {
    let content = fs::read(camp_folder.join(CAMP_FILE)).ok()?;
    let form: CampForm = read_object(&content)?;
    form.tenter_folder
        .filter(|folder| !folder.as_bytes().is_empty())
}

/// Returns the one object that the content holds, and nothing when it has another form.
pub(super) fn read_object<Form: DeserializeOwned>(content: &[u8]) -> Option<Form> {
    let Object(form) = serde_json::from_slice(content).ok()?;
    Some(form)
}

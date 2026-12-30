//! The files that say what a camp and a tent are. Another version of tenter can have written them,
//! and `docs/design/rust.md` tells their forms.

use std::fs::{self, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;
use std::process;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};

use super::Failure;
use crate::list::{Bytes, Object, Text};

/// The only form of a camp's record that is read without a failure.
const CAMP_VERSION: i64 = 1;

/// The only form of a tent's record that is read in full.
const TENT_VERSION: i64 = 4;

/// The name of a camp's record in the camp's folder.
pub(super) const CAMP_FILE: &str = "camp.json";

/// The name of a tent's record in the tent's folder.
pub(super) const TENT_FILE: &str = "tent.json";

/// The name of the file with a tent's finished list in the tent's folder.
pub(super) const LIST_FILE: &str = "list";

/// The name of the file about a tent's first process in the tent's folder.
pub(crate) const FIRST_PROCESS_FILE: &str = "first-process";

/// The word in a camp's record for one that was started.
const STARTED: &str = "started";

/// The word in a camp's record for one that is stopping.
const STOPPING: &str = "stopping";

/// What the record of a camp says. A path is empty when the record does not tell it.
#[derive(Default)]
pub(super) struct CampRecord {
    pub tenter_folder: Vec<u8>,
    pub path: Vec<u8>,
    /// Whether the record tells whether the camp was started or is stopping.
    pub has_state: bool,
    pub is_stopping: bool,
    /// In seconds since 1970, and 0 when it is unknown.
    pub started: i64,
}

/// The form in which a camp's record is written.
#[derive(Serialize)]
struct CampForm {
    version: i64,
    tenter_folder: Bytes,
    path: Bytes,
    state: &'static str,
    started: i64,
}

/// What every form of a tent's record has.
#[derive(Deserialize)]
struct KeptForm {
    version: i64,
    process_id: i64,
    #[serde(default)]
    first_process: i64,
    first_process_start: u64,
}

/// The file about a tent's first process, which goes before the tent's record.
#[derive(Deserialize)]
pub struct FirstProcess {
    /// Its number outside the tent, and 0 when it is not told.
    #[serde(default)]
    pub first_process: i64,
    /// In the kernel's clock ticks since the machine started.
    pub first_process_start: u64,
}

/// Returns what the file about the first process in the folder of a tent says, and nothing when there is none.
pub fn read_first_process(folder: &Path) -> io::Result<Option<FirstProcess>> {
    let content = match fs::read(folder.join(FIRST_PROCESS_FILE)) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(None),
        read => read?,
    };
    read_object(&content)
        .map(Some)
        .ok_or_else(|| io::Error::new(ErrorKind::InvalidData, "it has another form"))
}

/// What the record of the one form that is read in full tells beside that.
#[derive(Deserialize)]
struct ShownForm {
    program: Bytes,
    start_folder: Bytes,
    /// In seconds since 1970, and 0 when it is unknown.
    started: i64,
    #[serde(default)]
    bwrap: Bytes,
    #[serde(default)]
    git: Bytes,
    #[serde(default)]
    without: Vec<Bytes>,
    #[serde(default)]
    only_write: Vec<Bytes>,
    #[serde(default)]
    label: Bytes,
}

/// What is written down about a tent that is about to be made. The paths are full.
pub struct NewTent<'a> {
    /// The name of the program as the user gave it.
    pub program: &'a [u8],
    /// The looked-up path of the folder that the program starts in.
    pub start_folder: &'a [u8],
    /// When the tent was asked for, in seconds since 1970.
    pub started: i64,
    /// The `bwrap` that makes the tent.
    pub bwrap: &'a [u8],
    /// The real git outside, which is empty when the machine has none.
    pub git: &'a [u8],
    /// The program that makes the tent.
    pub maker: &'a [u8],
    /// The packs of the policy that the tent is started without.
    pub without: &'a [Text],
    /// The looked-up paths of the folders given with `--write`.
    pub only_write: &'a [Text],
    /// The label that the user gave, and empty without one.
    pub label: &'a [u8],
}

/// The form in which a tent's record is written.
#[derive(Serialize)]
struct TentForm {
    version: i64,
    process_id: u32,
    first_process: i64,
    first_process_start: u64,
    program: Bytes,
    start_folder: Bytes,
    started: i64,
    bwrap: Bytes,
    git: Bytes,
    maker: Bytes,
    without: Vec<Bytes>,
    only_write: Vec<Bytes>,
    label: Bytes,
}

/// Writes the record of a tent that this process makes in the tent's folder.
pub(super) fn write_tent(folder: &Path, tent: &NewTent) -> io::Result<()> {
    let bytes = |text: &[u8]| Bytes::from(text.to_vec());
    let all = |texts: &[Text]| texts.iter().map(|text| bytes(text.as_bytes())).collect();
    let form = TentForm {
        version: TENT_VERSION,
        process_id: process::id(),
        // The first process is not known before the tent is made, and a file of its own then tells it.
        first_process: 0,
        first_process_start: 0,
        program: bytes(tent.program),
        start_folder: bytes(tent.start_folder),
        started: tent.started,
        bwrap: bytes(tent.bwrap),
        git: bytes(tent.git),
        maker: bytes(tent.maker),
        without: all(tent.without),
        only_write: all(tent.only_write),
        label: bytes(tent.label),
    };
    replace_file(&folder.join(TENT_FILE), &form)
}

/// What the record of a tent says.
pub(super) struct Tent {
    /// The process that made the tent, and ends with it.
    pub process_id: i64,
    /// The number that the tent's first process has outside, and 0 until the tent is made.
    pub first_process: i64,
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
        let content = fs::read(folder.join(TENT_FILE)).ok()?;
        let kept: KeptForm = read_object(&content)?;
        let has_other_form = kept.version != TENT_VERSION;
        let shown = read_object(&content);
        if shown.is_none() && !has_other_form {
            return None;
        }
        let first = read_first_process(folder).ok()?.unwrap_or(FirstProcess {
            first_process: kept.first_process,
            first_process_start: kept.first_process_start,
        });
        Some(Self {
            process_id: kept.process_id,
            first_process: first.first_process,
            first_process_start: first.first_process_start,
            has_other_form,
            shown,
        })
    }

    /// Returns when the tent was asked for, in seconds since 1970, and 0 when that is unknown.
    pub fn started(&self) -> i64 {
        self.shown.as_ref().map_or(0, |shown| shown.started)
    }

    /// Returns the name of the tent's program as the user gave it, which is empty when it is unknown.
    pub fn program(&self) -> &[u8] {
        let shown = self.shown.as_ref();
        shown.map_or(b"", |shown| shown.program.as_bytes())
    }

    /// Returns the path of the folder that the program started in, which is empty when it is unknown.
    pub fn start_folder(&self) -> &[u8] {
        let shown = self.shown.as_ref();
        shown.map_or(b"", |shown| shown.start_folder.as_bytes())
    }

    /// Returns the path of the `bwrap` that makes the tent, which is empty when it is unknown.
    pub fn bwrap(&self) -> &[u8] {
        let shown = self.shown.as_ref();
        shown.map_or(b"", |shown| shown.bwrap.as_bytes())
    }

    /// Returns the path of the real git outside, which is empty when the machine has none.
    pub fn git(&self) -> &[u8] {
        let shown = self.shown.as_ref();
        shown.map_or(b"", |shown| shown.git.as_bytes())
    }

    /// Returns the folders that the tent was narrowed to with `--write`, and none when it was not or that is unknown.
    pub fn only_write(&self) -> impl Iterator<Item = &[u8]> {
        let shown = self.shown.iter();
        shown.flat_map(|shown| shown.only_write.iter().map(Bytes::as_bytes))
    }

    /// Returns the label that the user gave the tent, which is empty without one and when that is unknown.
    pub fn label(&self) -> &[u8] {
        let shown = self.shown.as_ref();
        shown.map_or(b"", |shown| shown.label.as_bytes())
    }

    /// Returns the packs of the policy that the tent was started without, and nothing when that is unknown.
    pub fn without(&self) -> Option<Vec<Vec<u8>>> {
        let names = self.shown.as_ref()?.without.iter();
        Some(names.map(|name| name.as_bytes().to_vec()).collect())
    }

    /// Returns the words that tell the user which tent is meant.
    pub fn describe(&self) -> Vec<u8> {
        let ending = format!(", which process {} runs", self.process_id);
        if self.program().is_empty() || self.start_folder().is_empty() {
            return format!("a tent{ending}").into_bytes();
        }
        let words: [&[u8]; 5] = [
            b"the tent of ",
            self.program(),
            b" in ",
            self.start_folder(),
            ending.as_bytes(),
        ];
        words.concat()
    }
}

/// Returns what the record of the camp with the folder given says, and why not all of it could be read.
pub(super) fn read_camp(camp_folder: &Path) -> (CampRecord, Option<Failure>) {
    let file = camp_folder.join(CAMP_FILE);
    let unread = |error: String| {
        let folder = camp_folder.display();
        let advice = format!(
            "end every tenter run of that camp, delete the folder {folder}, and run tenter up for that camp"
        );
        Failure::about(&file, format!(" cannot be read: {error}: {advice}"))
    };
    let content = match fs::read(&file) {
        Err(error) => return (CampRecord::default(), Some(unread(error.to_string()))),
        Ok(content) => content,
    };
    let mut fields: Map<String, Value> = match serde_json::from_slice(&content) {
        Err(error) => return (CampRecord::default(), Some(unread(error.to_string()))),
        Ok(fields) => fields,
    };
    let mut wrong = None;
    let state: String = take_field(&mut fields, "state", &mut wrong).unwrap_or_default();
    let mut take_path = |name| {
        let path: Option<Bytes> = take_field(&mut fields, name, &mut wrong);
        path.map_or_else(Vec::new, |path| path.as_bytes().to_vec())
    };
    let record = CampRecord {
        tenter_folder: take_path("tenter_folder"),
        path: take_path("path"),
        has_state: state == STARTED || state == STOPPING,
        is_stopping: state == STOPPING,
        started: take_field(&mut fields, "started", &mut wrong).unwrap_or_default(),
    };
    let version: Option<i64> = take_field(&mut fields, "version", &mut wrong);
    let paths = [
        ("tenter_folder", &record.tenter_folder),
        ("path", &record.path),
    ];
    let failure = match (version, wrong) {
        (None | Some(CAMP_VERSION), Some(error)) => Some(unread(error.to_string())),
        // An empty path would count as one that every other lies in.
        (Some(CAMP_VERSION), None) => paths
            .iter()
            .find(|(_, path)| path.is_empty())
            .map(|(name, _)| unread(format!("missing field `{name}`"))),
        _ => Some(Failure::about(
            &file,
            " was written by another version of tenter: stop that camp with that version",
        )),
    };
    (record, failure)
}

/// Writes the record of the camp with the folder given. The caller must hold the lock on all camps.
pub(super) fn write_camp(camp_folder: &Path, record: CampRecord) -> Result<(), Failure> {
    let form = CampForm {
        version: CAMP_VERSION,
        tenter_folder: record.tenter_folder.into(),
        path: record.path.into(),
        state: if record.is_stopping {
            STOPPING
        } else {
            STARTED
        },
        started: record.started,
    };
    let file = camp_folder.join(CAMP_FILE);
    replace_file(&file, &form).map_err(Failure::at(&file))
}

/// Puts the content in the file as JSON. A reader finds the old content or the new, and nothing between.
pub(super) fn replace_file(file: &Path, content: &impl Serialize) -> io::Result<()> {
    let mut unfinished = file.as_os_str().to_owned();
    unfinished.push(".new");
    File::options()
        .create(true)
        .truncate(true)
        .write(true)
        .mode(0o600)
        .open(&unfinished)?
        .write_all(&serde_json::to_vec(content)?)?;
    fs::rename(unfinished, file)
}

/// Takes the value with the name out of the fields. There is none when it is missing, `null` or of another type.
/// The first value of another type is told in `wrong`.
fn take_field<T: DeserializeOwned>(
    fields: &mut Map<String, Value>,
    name: &str,
    wrong: &mut Option<serde_json::Error>,
) -> Option<T> {
    let value = fields.remove(name)?;
    match serde_json::from_value(value) {
        Ok(read) => read,
        Err(error) => {
            wrong.get_or_insert(error);
            None
        }
    }
}

/// Returns the one object that the content holds, and nothing when it has another form.
pub(super) fn read_object<Form: DeserializeOwned>(content: &[u8]) -> Option<Form> {
    let Object(form) = serde_json::from_slice(content).ok()?;
    Some(form)
}

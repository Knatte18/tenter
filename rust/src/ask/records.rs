//! Keeps the waiting proposals in `.tenter`, one file for each, with the last number that was given.

use std::fs::File;
use std::io::{self, ErrorKind, Read};
use std::path::{Path, PathBuf};

use rustix::fs::{AtFlags, Dir, OFlags, unlinkat};
use serde::{Deserialize, Serialize};

use super::{Line, Proposal};
use crate::list::{FullPath, Object, Text};
use crate::records_folder::{
    RecordsFolder, make_folder_in, open_folder, open_ordinary_file, write_new_file,
};

/// The folder in `.tenter` with the waiting proposals, each in a file named by its number.
const FOLDER: &str = "proposals";

/// What the name of such a file ends in.
const ENDING: &str = ".json";

/// The file in `.tenter` with the last number that was given, whose proposal can be gone.
const LAST_NUMBER: &str = "last-proposal";

/// What a file here is called until it is whole.
const UNFINISHED: &str = "unfinished-proposal";

/// The most proposals of one tent that wait at once.
const MOST_OF_TENT: usize = 20;

/// The most proposals of the whole camp that wait at once.
const MOST_OF_CAMP: usize = 100;

/// The most bytes that the file of a proposal can hold, which is more than any proposal takes.
const LONGEST_FILE: u64 = 64 << 10;

/// The version of the form of such a file.
const VERSION: u64 = 1;

/// The content of the file of a proposal.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Written {
    version: u64,
    /// The name of the tent that asked, which only bounds how much one tent can ask for.
    tent: Text,
    folder: FullPath,
    key: String,
    value: String,
    reason: String,
}

/// The waiting proposals of one camp.
pub struct Proposals {
    records: RecordsFolder,
}

impl Proposals {
    /// Returns the proposals in the `.tenter` folder with the path, which need not exist.
    pub fn in_records(path: PathBuf) -> Self {
        Self {
            records: RecordsFolder { path },
        }
    }

    /// Keeps the proposal of the tent with the name, and returns the number that it gets.
    /// The number is above those of the waiting proposals and above the last number that `.tenter` still tells.
    /// The error says why it is not kept. Only one caller at a time may add a proposal.
    pub fn add(&self, tent: &[u8], proposal: &Proposal) -> Result<u64, String> {
        let unwritten = |error: io::Error| format!("the proposal cannot be kept: {error}");
        let records = self.records.make().map_err(unwritten)?;
        let folder = make_folder_in(&records, FOLDER).map_err(unwritten)?;
        let numbers = numbers_in(&folder).map_err(unwritten)?;
        if numbers.len() >= MOST_OF_CAMP {
            return Err(format!(
                "{MOST_OF_CAMP} proposals wait in this camp already: someone outside must answer them first"
            ));
        }
        let of_tent = numbers.iter().filter(|&&number| {
            read(&folder, number).is_ok_and(|written| written.tent.as_bytes() == tent)
        });
        if of_tent.count() >= MOST_OF_TENT {
            return Err(format!(
                "{MOST_OF_TENT} proposals of this tent wait already: someone outside must answer them first"
            ));
        }
        let last = last_number(&records).map_err(|error| {
            let file = self.records.path.join(LAST_NUMBER);
            let file = file.display();
            format!("the proposal cannot be kept until someone outside mends {file}: {error}")
        })?;
        let last = numbers.last().copied().unwrap_or(0).max(last);
        let number = last
            .checked_add(1)
            .ok_or("no number is left for the proposal")?;
        let written = Written {
            version: VERSION,
            tent: Text::new(tent.to_vec()).ok_or("the name of the tent holds a zero byte")?,
            folder: proposal.folder.clone(),
            key: proposal.line.key().to_owned(),
            value: proposal.line.value().to_owned(),
            reason: proposal.reason().to_owned(),
        };
        let content = serde_json::to_vec(&written).map_err(|error| unwritten(error.into()))?;
        let unwritten_at = |path: PathBuf, error: io::Error| {
            let path = path.display();
            format!("the proposal cannot be kept: {path}: {error}")
        };
        // The number counts as used before anyone can see it, so that nothing gives it out again.
        let digits = number.to_string();
        write_new_file(&records, LAST_NUMBER, UNFINISHED, digits.as_bytes())
            .map_err(|error| unwritten_at(self.records.path.join(LAST_NUMBER), error))?;
        write_new_file(&folder, &file_name(number), UNFINISHED, &content)
            .map_err(|error| unwritten_at(self.file(number), error))?;
        Ok(number)
    }

    /// Returns the numbers of the waiting proposals, in rising order.
    pub fn numbers(&self) -> io::Result<Vec<u64>> {
        match self.open() {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(Vec::new()),
            opened => numbers_in(&opened?),
        }
    }

    /// Returns the proposal with the number, when its file keeps every rule that holds in all camps.
    /// The error says what is wrong with the file, and can hold what stands in it.
    pub fn read(&self, number: u64) -> Result<Proposal, String> {
        let folder = self.open().map_err(|error| error.to_string())?;
        let written = read(&folder, number)?;
        let line = Line::new(&written.key, &written.value)?;
        Proposal::new(line, &written.reason, written.folder)
    }

    /// Removes the proposal with the number.
    pub fn remove(&self, number: u64) -> io::Result<()> {
        Ok(unlinkat(self.open()?, file_name(number), AtFlags::empty())?)
    }

    /// Returns the path of the folder that the files of the proposals lie in.
    pub fn folder(&self) -> PathBuf {
        self.records.path.join(FOLDER)
    }

    /// Returns the path of the file of the proposal with the number.
    pub fn file(&self, number: u64) -> PathBuf {
        self.folder().join(file_name(number))
    }

    /// Opens the folder with the proposals, which must exist.
    fn open(&self) -> io::Result<File> {
        open_folder(self.records.open()?, Path::new(FOLDER))
    }
}

/// Returns the name of the file of the proposal with the number.
fn file_name(number: u64) -> String {
    format!("{number}{ENDING}")
}

/// Returns the numbers of the proposals in the open folder, in rising order. Files with other names are passed over.
fn numbers_in(folder: &File) -> io::Result<Vec<u64>> {
    let mut numbers = Vec::new();
    for entry in Dir::read_from(folder)? {
        let entry = entry?;
        let name = entry.file_name().to_bytes();
        let digits = name
            .strip_suffix(ENDING.as_bytes())
            .and_then(|digits| str::from_utf8(digits).ok());
        let number = digits.and_then(|digits| digits.parse().ok());
        numbers.extend(number.filter(|&number| file_name(number).as_bytes() == name));
    }
    numbers.sort_unstable();
    Ok(numbers)
}

/// Returns the last number that was given, and 0 when its file is missing or holds no number.
fn last_number(records: &File) -> io::Result<u64> {
    let mut content = Vec::new();
    match open_ordinary_file(records, LAST_NUMBER, OFlags::RDONLY) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(0),
        opened => opened?.take(LONGEST_FILE).read_to_end(&mut content)?,
    };
    let digits = str::from_utf8(&content).ok();
    Ok(digits.and_then(|digits| digits.parse().ok()).unwrap_or(0))
}

/// Returns what the file of the proposal with the number holds, or what is wrong with it.
fn read(folder: &File, number: u64) -> Result<Written, String> {
    let file = open_ordinary_file(folder, &file_name(number), OFlags::RDONLY)
        .map_err(|error| error.to_string())?;
    let mut content = Vec::new();
    file.take(LONGEST_FILE + 1)
        .read_to_end(&mut content)
        .map_err(|error| error.to_string())?;
    if content.len() as u64 > LONGEST_FILE {
        return Err(format!("it holds more than {LONGEST_FILE} bytes"));
    }
    let Object(written): Object<Written> =
        serde_json::from_slice(&content).map_err(|error| error.to_string())?;
    if written.version != VERSION {
        return Err("another version of tenter wrote it".to_owned());
    }
    Ok(written)
}

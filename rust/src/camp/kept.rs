//! Keeps on disk what the user has settled for a camp, so that a yes lasts over a reboot.
//!
//! It lies in the `.tenter` folder of the project, and its checksum in one in the home folder.
//! An agent can come to write in the first, as in a new project that it makes, and what it writes there does not count.

use std::ffi::OsStr;
use std::fs::File;
use std::io::{self, ErrorKind, Read};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use rustix::fs::{AtFlags, OFlags, unlinkat};

use super::{Failure, records_folder};
use crate::finished::{Agreement, read_settled, settled_form};
use crate::records_folder::{
    RecordsFolder, make_folder_in, open_folder, open_ordinary_file, write_new_file,
};
use crate::sha256;

/// The file in the project's `.tenter` with what is settled.
const LOGINS_FILE: &str = "agreed-logins";

/// The folder in the `.tenter` of the home folder with a checksum for each camp.
const CHECKSUMS_FOLDER: &str = "agreed-checksums";

/// What is added to the name of a file until it is whole.
const UNFINISHED: &str = ".new";

/// The most bytes that are read of a file, which is more than any policy needs.
const LONGEST_FILE: u64 = 16 << 20;

/// What is settled for one camp, as it is kept while there is no camp.
pub(crate) struct KeptAgreement {
    project: RecordsFolder,
    home: RecordsFolder,
    /// The name of the camp's file with the checksum.
    checksum_name: String,
}

impl KeptAgreement {
    /// Returns that of the camp of the `_tenter` folder, which must be looked up. Nothing need be kept.
    pub fn of(tenter_folder: &Path, home: &Path) -> Self {
        Self {
            project: RecordsFolder {
                path: records_folder(tenter_folder),
            },
            home: RecordsFolder {
                path: home.join(".tenter"),
            },
            checksum_name: sha256::hexadecimal(tenter_folder.as_os_str().as_bytes()),
        }
    }

    /// Returns what was kept last, which is empty when nothing is kept.
    pub fn read(&self) -> Result<Agreement, Failure> {
        let checksum_file = self.checksum_file();
        let checksum = read_file(self.open_checksums(), &self.checksum_name)
            .map_err(Failure::at(&checksum_file))?;
        let file = self.logins_file();
        let content = read_file(self.project.open(), LOGINS_FILE).map_err(Failure::at(&file))?;
        let (Some(checksum), Some(content)) = (checksum, content) else {
            return Ok(Agreement::default());
        };
        if sha256::hexadecimal(&content).as_bytes() != checksum {
            return Err(Failure::about(&file, " is not as tenter up wrote it last"));
        }
        read_settled(&content).map_err(|_| {
            let words = " was written by another version of tenter";
            Failure::about(&file, words)
        })
    }

    /// Reports whether a yes can still count. An agent that can write only in the project cannot make this true.
    pub fn may_count(&self) -> Result<bool, Failure> {
        read_file(self.open_checksums(), &self.checksum_name)
            .map(|checksum| checksum.is_some())
            .map_err(Failure::at(&self.checksum_file()))
    }

    /// Keeps the agreement in place of all that was kept before. The project's `.tenter` must be locked.
    pub fn replace(&self, agreement: &Agreement) -> Result<(), Failure> {
        // Nothing old may still count when a write below fails.
        self.forget()?;
        if agreement.is_empty() {
            return Ok(());
        }
        let file = self.logins_file();
        let content = serde_json::to_vec(&settled_form(agreement))
            .map_err(io::Error::from)
            .map_err(Failure::at(&file))?;
        self.project
            .make()
            .and_then(|folder| write_file(&folder, LOGINS_FILE, &content))
            .map_err(Failure::at(&file))?;
        let checksum = sha256::hexadecimal(&content);
        self.home
            .make()
            .and_then(|home| make_folder_in(&home, CHECKSUMS_FOLDER))
            .and_then(|folder| write_file(&folder, &self.checksum_name, checksum.as_bytes()))
            .map_err(Failure::at(&self.checksum_file()))
    }

    /// Removes what is kept, after which everything that needs a yes in the camp counts as new.
    /// The project's `.tenter` must be locked when it exists.
    pub fn forget(&self) -> Result<(), Failure> {
        // Without either file nothing counts, so the second is removed also when the first cannot be.
        let logins =
            remove_file(self.project.open(), LOGINS_FILE).map_err(Failure::at(&self.logins_file()));
        remove_file(self.open_checksums(), &self.checksum_name)
            .map_err(Failure::at(&self.checksum_file()))?;
        logins
    }

    /// Opens the folder with the checksums, which must exist.
    fn open_checksums(&self) -> io::Result<File> {
        open_folder(self.home.open()?, Path::new(CHECKSUMS_FOLDER))
    }

    /// Returns the path of the file with what is settled.
    fn logins_file(&self) -> PathBuf {
        self.project.path.join(LOGINS_FILE)
    }

    /// Returns the path of the file with the checksum.
    fn checksum_file(&self) -> PathBuf {
        let folder = self.home.path.join(CHECKSUMS_FOLDER);
        folder.join(OsStr::new(&self.checksum_name))
    }
}

/// Returns what the file in the folder holds, and nothing when the file or the folder is missing.
fn read_file(folder: io::Result<File>, name: &str) -> io::Result<Option<Vec<u8>>> {
    let opened = folder.and_then(|folder| open_ordinary_file(&folder, name, OFlags::RDONLY));
    let file = match opened {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(None),
        opened => opened?,
    };
    let mut content = Vec::new();
    file.take(LONGEST_FILE).read_to_end(&mut content)?;
    Ok(Some(content))
}

/// Writes the file in the open folder, in the place of what has that name.
fn write_file(folder: &File, name: &str, content: &[u8]) -> io::Result<()> {
    write_new_file(folder, name, &format!("{name}{UNFINISHED}"), content)
}

/// Removes the file in the folder. The file and the folder may be missing.
fn remove_file(folder: io::Result<File>, name: &str) -> io::Result<()> {
    let removed = folder.and_then(|folder| Ok(unlinkat(&folder, name, AtFlags::empty())?));
    match removed {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
        removed => removed,
    }
}

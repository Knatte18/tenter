//! Gives the git that goes to a branch a copy of the branches in which that branch names the commit that was judged,
//! so that another git which moves the branch meanwhile changes nothing of what is checked out.
//! It knows both forms that git has for branches: a file for each, and tables.

use std::ffi::OsStr;
use std::fs::{self, DirBuilder, File, Permissions};
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::thread;
use std::time::{Duration, Instant};

use rustix::fs::{CWD, OFlags};

use super::attributes::read_ordinary_file;
use super::maker::Folder;
use super::rooms::Judged;
use crate::faults::failure;
use crate::tent::open::without_links_as;

/// The folders in a git folder that hold the branches, as files and as tables.
const FILES: &str = "refs/heads";
const TABLES: &str = "reftable";

/// The file that names the tables, and what git calls its lock.
const LIST: &str = "tables.list";
const LOCK: &str = "tables.list.lock";

/// The name of the folder with the copy.
const COPY: &str = "branches";

/// How long another git may hold the lock of the tables. Each holds it only for a moment.
const LONGEST_WAIT: Duration = Duration::from_secs(1);
const BETWEEN_TRIES: Duration = Duration::from_millis(10);

/// A copy of the branches of a repository, for one git to work with.
pub(super) struct OwnBranches {
    /// The folder with the copy. No agent can guess its path.
    folder: PathBuf,
    /// The folder that the copy stands in for.
    real: PathBuf,
    /// The names of the real tables, as their list holds them.
    before: Vec<u8>,
    /// Keeps every other git from changing the tables while it is there.
    lock: Option<File>,
}

impl OwnBranches {
    /// Copies the branches in the git folder to a new folder in that of the room.
    /// Branches in tables are locked then, and the caller must ask whether the branch still names the judged commit.
    /// Otherwise the branch names that commit in the copy, whatever it names by now.
    pub fn take(common: &Path, room: &Folder, judged: &Judged) -> Result<Self, Vec<u8>> {
        let tables = common.join(TABLES);
        let has_tables = fs::symlink_metadata(tables.join(LIST)).is_ok();
        let real = if has_tables {
            tables
        } else {
            common.join(FILES)
        };
        let mut own = Self {
            folder: room.path().join(COPY),
            real,
            before: Vec::new(),
            lock: None,
        };
        DirBuilder::new()
            .mode(0o700)
            .create(&own.folder)
            .map_err(|error| failure("make", &own.folder, error))?;
        let copied = if has_tables {
            own.lock = Some(take_lock(&own.real.join(LOCK))?);
            own.copy_tables()
        } else {
            own.copy_files(judged)
        };
        copied.map_err(|error| failure("copy", &own.real, error))?;
        Ok(own)
    }

    /// Returns the folder with the copy.
    pub fn folder(&self) -> &Path {
        &self.folder
    }

    /// Returns the folder that the copy stands in for.
    pub fn real(&self) -> &Path {
        &self.real
    }

    /// Reports whether the real branches are locked, so that a change of the copy can be put back.
    pub fn is_locked(&self) -> bool {
        self.lock.is_some()
    }

    /// Lets other gits change the real branches again. The copy can then no longer be put back.
    pub fn unlock(&mut self) {
        if self.lock.take().is_some() {
            // A lock that cannot be removed stays, as one of git's own does, and the next command names it.
            let _ = fs::remove_file(self.real.join(LOCK));
        }
    }

    /// Makes what git has changed in the copy count in the repository, when that is locked, and unlocks it.
    pub fn put_back(mut self) -> Result<(), Vec<u8>> {
        let is_placed = self
            .place_tables()
            .map_err(|error| failure("write", &self.real, error))?;
        if is_placed {
            // The lock has become the list.
            self.lock = None;
        }
        Ok(())
    }

    /// Writes the judged commit as that of its branch, and copies every other branch that has a file.
    fn copy_files(&self, judged: &Judged) -> io::Result<()> {
        let short = judged.name.strip_prefix(b"refs/heads/");
        let short = short.expect("only a branch is judged by its name");
        let file = self.folder.join(OsStr::from_bytes(short));
        fs::create_dir_all(file.parent().unwrap_or(&self.folder))?;
        fs::write(&file, format!("{}\n", judged.id))?;
        copy_others(&self.real, &self.folder, &file)
    }

    /// Copies the tables and their list. They must be locked.
    fn copy_tables(&mut self) -> io::Result<()> {
        let list = self.real.join(LIST);
        self.before = read_ordinary_file(list.as_os_str().as_bytes())?.ok_or_else(not_ordinary)?;
        for table in tables_in(&self.before)? {
            copy(&self.real.join(table), &self.folder.join(table))?;
        }
        copy(&list, &self.folder.join(LIST))?;
        Ok(())
    }

    /// Puts the tables of the copy in the place of the real ones, and reports whether there was anything to put there.
    fn place_tables(&mut self) -> io::Result<bool> {
        let Some(lock) = &mut self.lock else {
            return Ok(false);
        };
        let own_list = self.folder.join(LIST);
        let list = fs::read(&own_list)?;
        if list == self.before {
            return Ok(false);
        }
        let (old, new) = (tables_in(&self.before)?, tables_in(&list)?);
        for table in new.iter().filter(|table| !old.contains(table)) {
            copy(&self.folder.join(table), &self.real.join(table))?.sync_all()?;
        }
        lock.write_all(&list)?;
        let rights = fs::metadata(&own_list)?.permissions().mode() & 0o777;
        lock.set_permissions(Permissions::from_mode(rights))?;
        lock.sync_all()?;
        fs::rename(self.real.join(LOCK), self.real.join(LIST))?;
        for table in old.iter().filter(|table| !new.contains(table)) {
            // Git itself leaves a table that it cannot remove, and the list no longer names it.
            let _ = fs::remove_file(self.real.join(table));
        }
        Ok(true)
    }
}

impl Drop for OwnBranches {
    fn drop(&mut self) {
        self.unlock();
    }
}

/// Makes the lock of the tables, and waits a moment while another git has it.
fn take_lock(path: &Path) -> Result<File, Vec<u8>> {
    let give_up_at = Instant::now() + LONGEST_WAIT;
    loop {
        match File::options().write(true).create_new(true).open(path) {
            Ok(lock) => return Ok(lock),
            Err(error) if error.kind() != ErrorKind::AlreadyExists => {
                return Err(failure("make", path, error));
            }
            Err(_) if Instant::now() < give_up_at => thread::sleep(BETWEEN_TRIES),
            Err(_) => {
                return Err([
                    b"another git command changes the branches of the repository, as ".as_slice(),
                    path.as_os_str().as_bytes(),
                    b" says: try again, and when the file stays, someone must look at it outside the tent",
                ]
                .concat());
            }
        }
    }
}

/// Copies the ordinary files below the folder `from` to `to`, but for what `judged` in the copy takes the place of.
/// One that goes away meanwhile is left out, since git then has it in `packed-refs` or no longer.
fn copy_others(from: &Path, to: &Path, judged: &Path) -> io::Result<()> {
    let entries = match fs::read_dir(from) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(()),
        entries => entries?,
    };
    for entry in entries {
        let entry = entry?;
        let (real, own) = (entry.path(), to.join(entry.file_name()));
        if own == judged {
            continue;
        }
        let kind = match entry.file_type() {
            Err(error) if error.kind() == ErrorKind::NotFound => continue,
            kind => kind?,
        };
        if kind.is_dir() {
            copy_others(&real, &own, judged)?;
        } else if kind.is_file() && !judged.starts_with(&own) {
            fs::create_dir_all(to)?;
            match copy(&real, &own) {
                Err(error) if error.kind() == ErrorKind::NotFound => {}
                copied => drop(copied?),
            }
        }
    }
    Ok(())
}

/// Copies an ordinary file with its rights to a new one, and returns that. It follows no link and waits for no pipe.
fn copy(from: &Path, to: &Path) -> io::Result<File> {
    let flags = OFlags::RDONLY | OFlags::NONBLOCK | OFlags::NOCTTY | OFlags::CLOEXEC;
    let mut from = File::from(without_links_as(CWD, from.as_os_str().as_bytes(), flags)?);
    let about = from.metadata()?;
    if !about.is_file() {
        return Err(not_ordinary());
    }
    let mut made = File::options()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(to)?;
    io::copy(&mut from, &mut made)?;
    made.set_permissions(Permissions::from_mode(about.permissions().mode() & 0o777))?;
    Ok(made)
}

/// Returns the names of the tables that a list holds, one on each line.
fn tables_in(list: &[u8]) -> io::Result<Vec<&OsStr>> {
    let lines = list.split(|&byte| byte == b'\n');
    let names: Vec<&[u8]> = lines.filter(|line| !line.is_empty()).collect();
    if names.iter().any(|name| name.contains(&b'/')) {
        return Err(io::Error::other("its list names a table in another folder"));
    }
    Ok(names.into_iter().map(OsStr::from_bytes).collect())
}

/// Returns the error for something else than a file where git keeps one.
fn not_ordinary() -> io::Error {
    io::Error::other("it must hold ordinary files")
}

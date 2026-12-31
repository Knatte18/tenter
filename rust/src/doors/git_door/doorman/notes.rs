//! Notes each git command that may write for as long as it runs, reads such a note,
//! and ends what a command left running.

use std::ffi::OsStr;
use std::fs::{self, DirBuilder, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use rustix::time::{ClockId, clock_gettime};
use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};

use super::maker::{Folder, random_name};
use super::rooms::{Done, Noting, Report};
use super::{NOTES_FOLDER, UNFINISHED, locks};
use crate::camp::process::kill_started;
use crate::camp::{read_first_process, wait_until_free};
use crate::escape;
use crate::faults::failure;
use crate::list::{Bytes, Object};
use crate::repositories::Checkout;

/// The form of a note.
const VERSION: i64 = 2;

/// The form that `v1.0.0` wrote, with the first process of the room in place of its folder.
const OLD_VERSION: i64 = 1;

/// How long a process that was killed has to be gone.
pub(super) const LONGEST_ENDING: Duration = Duration::from_secs(5);

/// The highest number of a signal. Git can end with 255 by itself.
const HIGHEST_SIGNAL: u8 = 64;

/// The numbers of the signals at which git removes its lock files: `HUP`, `INT`, `QUIT`, `PIPE` and `TERM`.
const REMOVED_AT: [u8; 5] = [1, 2, 3, 13, 15];

/// A note as it is written.
#[derive(Serialize)]
struct WrittenForm {
    version: i64,
    git_folder: Bytes,
    common_folder: Bytes,
    began: i64,
    latest: i64,
    room_folder: Bytes,
    new_names: Vec<Bytes>,
}

/// Why a command in a room has no end to tell of, in words that are not safe to print.
pub(super) enum Broken {
    /// `bwrap` could not make the room, so git was never started. A new room can still be made.
    NoRoom(Vec<u8>),
    /// Git was never started, for any other reason.
    BeforeGit(Vec<u8>),
    /// Git may have been started.
    AfterStart(Vec<u8>),
}

impl From<Vec<u8>> for Broken {
    /// Takes words that say why git was never started.
    fn from(words: Vec<u8>) -> Self {
        Self::BeforeGit(words)
    }
}

impl From<Broken> for Vec<u8> {
    fn from(broken: Broken) -> Self {
        match broken {
            Broken::NoRoom(words) | Broken::BeforeGit(words) | Broken::AfterStart(words) => words,
        }
    }
}

/// The note of a command that this process runs. When it is dropped, it is removed with the folder of the room.
pub(super) struct Noted {
    path: PathBuf,
    note: Note,
    /// `None` once the command is cleared up after.
    folder: Option<Folder>,
    report: Report,
    /// Whether git may have left its locks.
    is_cut_off: bool,
}

/// What every form of a note has.
#[derive(Deserialize)]
struct KeptForm {
    #[serde(default)]
    version: i64,
}

/// What is written in a note of a form that is known.
#[derive(Deserialize)]
struct NoteForm {
    git_folder: Bytes,
    common_folder: Bytes,
    began: i64,
    latest: i64,
    #[serde(default)]
    first_process: i64,
    #[serde(default)]
    first_process_start: u64,
    #[serde(default)]
    room_folder: Option<Bytes>,
    #[serde(default)]
    new_names: Vec<Bytes>,
}

/// What is known about one git command that may write.
pub(super) struct Note {
    pub git_folder: PathBuf,
    pub common_folder: PathBuf,
    /// Bounds with `latest` when the command can have made a file, in nanoseconds since 1970.
    pub began: i64,
    pub latest: i64,
    /// The full names of the branches and tags that the command makes.
    pub new_names: Vec<Vec<u8>>,
    room: Room,
}

/// Where the first process of the command's room is written.
enum Room {
    /// In a file in the folder of the room.
    Folder(PathBuf),
    /// In the note itself, as `v1.0.0` wrote it, with its number outside and its start time.
    Process { number: i64, started: u64 },
}

/// Returns the paths of the files among the notes, sorted, and none when the folder is missing.
pub(super) fn paths(folder: &Path) -> Result<Vec<PathBuf>, Vec<u8>> {
    let listed = match fs::read_dir(folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(Vec::new()),
        listed => listed.and_then(|entries| {
            entries
                .map(|entry| entry.map(|entry| entry.path()))
                .collect::<io::Result<Vec<PathBuf>>>()
        }),
    };
    let mut paths = listed.map_err(|error| failure("open", folder, error))?;
    paths.sort();
    Ok(paths)
}

/// Returns the note at the path.
pub(super) fn read(path: &Path) -> Result<Note, Vec<u8>> {
    let content = fs::read(path).map_err(|error| failure("open", path, error))?;
    let KeptForm { version } = parse(&content)?;
    if version != VERSION && version != OLD_VERSION {
        let words: &[u8] = b"another version of tenter noted a git command: \
            look for lock files that it left in your repositories";
        return Err(words.to_vec());
    }
    let form: NoteForm = parse(&content)?;
    let as_path = |bytes: &Bytes| PathBuf::from(OsStr::from_bytes(bytes.as_bytes()));
    let room = if version == OLD_VERSION {
        Room::Process {
            number: form.first_process,
            started: form.first_process_start,
        }
    } else {
        Room::Folder(form.room_folder.as_ref().map(as_path).unwrap_or_default())
    };
    Ok(Note {
        git_folder: as_path(&form.git_folder),
        common_folder: as_path(&form.common_folder),
        began: form.began,
        latest: form.latest,
        new_names: form
            .new_names
            .iter()
            .map(|name| name.as_bytes().to_vec())
            .collect(),
        room,
    })
}

impl Noted {
    /// Notes in the camp's folder a command that is about to start in the checkout, with the folder of its room
    /// and the full names of the branches and tags that it makes.
    pub fn begin(
        camp_folder: &Path,
        checkout: &Checkout,
        new_names: Vec<Vec<u8>>,
        folder: Folder,
        noting: &Noting,
    ) -> Result<Self, Vec<u8>> {
        let notes = camp_folder.join(NOTES_FOLDER);
        match DirBuilder::new().mode(0o700).create(&notes) {
            Err(error) if error.kind() != ErrorKind::AlreadyExists => {
                return Err(failure("make", &notes, error));
            }
            _ => {}
        }
        // Files get their times from this clock, which can be behind the others.
        let now = clock_gettime(ClockId::RealtimeCoarse);
        let began = now
            .tv_sec
            .saturating_mul(1_000_000_000)
            .saturating_add(now.tv_nsec);
        let longest = i64::try_from(noting.longest.as_nanos()).unwrap_or(i64::MAX);
        let name = random_name().map_err(|error| failure("name a file in", &notes, error))?;
        let noted = Self {
            path: notes.join(name),
            note: Note {
                git_folder: checkout.git_folder.clone(),
                common_folder: checkout.common_folder.clone(),
                began,
                latest: began.saturating_add(longest),
                new_names,
                room: Room::Folder(folder.path().to_path_buf()),
            },
            folder: Some(folder),
            report: Arc::clone(&noting.report),
            is_cut_off: false,
        };
        write(&noted.note, &noted.path).map_err(|error| failure("write", &noted.path, error))?;
        Ok(noted)
    }

    /// Runs the command in the folder of its room, and then ends the note.
    pub fn follow(
        mut self,
        command: impl FnOnce(&Folder) -> Result<Done, Broken>,
    ) -> Result<Done, Broken> {
        // After a fault in the command, git counts as cut off.
        self.is_cut_off = true;
        let done = command(
            self.folder
                .as_ref()
                .expect("the folder goes only with the note"),
        );
        self.is_cut_off = match &done {
            Ok(done) => left_its_locks(done.code),
            Err(Broken::NoRoom(_) | Broken::BeforeGit(_)) => false,
            Err(Broken::AfterStart(_)) => true,
        };
        done
    }

    /// Removes the note and the folder of the room. When git was cut off, it first ends what is left of the room,
    /// and removes the locks that git left. While that cannot be ended, the locks, the note and the folder stay.
    fn end(&mut self) -> Result<(), Vec<u8>> {
        let Some(folder) = self.folder.take() else {
            return Ok(());
        };
        let mut errors = Vec::new();
        if self.is_cut_off {
            // The note stays with the locks, so that they are tried again later.
            if let Err(error) = self.note.end_first_process(None) {
                folder.keep();
                return Err(error);
            }
            let now = SystemTime::now().duration_since(UNIX_EPOCH);
            let now = now.map(|now| i64::try_from(now.as_nanos()).unwrap_or(i64::MAX));
            self.note.latest = now.unwrap_or_default();
            locks::remove(&self.note, &mut errors);
        }
        // The note is gone already when the camp's folder is.
        match fs::remove_file(&self.path) {
            Err(error) if error.kind() != ErrorKind::NotFound => {
                errors.push(failure("remove", &self.path, error));
            }
            _ => {}
        }
        if let Err(error) = folder.remove() {
            errors.push(error);
        }
        if errors.is_empty() {
            Ok(())
        } else {
            Err(errors.join(&b'\n'))
        }
    }
}

impl Drop for Noted {
    fn drop(&mut self) {
        if let Err(error) = self.end() {
            let start: &[u8] = b"the git doorman could not clear up after a command: ";
            (self.report)(&[start, &error].concat());
        }
    }
}

/// Puts the note in its file, so that a reader finds a whole note or none.
fn write(note: &Note, path: &Path) -> io::Result<()> {
    let as_bytes = |path: &Path| Bytes::from(path.as_os_str().as_bytes().to_vec());
    let Room::Folder(folder) = &note.room else {
        unreachable!("only a note that was read holds a process");
    };
    let form = WrittenForm {
        version: VERSION,
        git_folder: as_bytes(&note.git_folder),
        common_folder: as_bytes(&note.common_folder),
        began: note.began,
        latest: note.latest,
        room_folder: as_bytes(folder),
        new_names: note.new_names.iter().cloned().map(Bytes::from).collect(),
    };
    let unfinished = [path.as_os_str().as_bytes(), UNFINISHED].concat();
    let unfinished = Path::new(OsStr::from_bytes(&unfinished));
    let mut file = File::options()
        .create_new(true)
        .write(true)
        .mode(0o600)
        .open(unfinished)?;
    file.write_all(&serde_json::to_vec(&form)?)?;
    drop(file);
    fs::rename(unfinished, path)
}

/// Reports whether git's exit code says that it was ended by a signal at which it keeps its lock files.
fn left_its_locks(code: u8) -> bool {
    code.checked_sub(128).is_some_and(|signal| {
        signal > 0 && signal <= HIGHEST_SIGNAL && !REMOVED_AT.contains(&signal)
    })
}

/// Returns the object that the content of a note holds.
fn parse<Form: DeserializeOwned>(content: &[u8]) -> Result<Form, Vec<u8>> {
    let Object(form) = serde_json::from_slice(content).map_err(|error| {
        // The message can hold a field as the note has it.
        let reason = escape::text(error.to_string().as_bytes());
        format!("the note of a git command cannot be read: {reason}").into_bytes()
    })?;
    Ok(form)
}

impl Note {
    /// Kills the first process of the command's room when it still lives, and returns when it is gone.
    /// The program that makes the room must have been killed, or have ended.
    /// It waits no longer than until `by`, when there is such a time.
    pub fn end_first_process(&self, by: Option<Instant>) -> Result<(), Vec<u8>> {
        let text = |error: io::Error| error.to_string().into_bytes();
        let longest = || {
            by.map_or(LONGEST_ENDING, |by| {
                LONGEST_ENDING.min(by.saturating_duration_since(Instant::now()))
            })
        };
        match &self.room {
            &Room::Process { number, started } => {
                kill_started(number, started, longest()).map_err(text)
            }
            Room::Folder(folder) => {
                // Until the program that makes the room is gone, it can still start git.
                let lock = folder.join("lock");
                let waited = longest();
                let is_free = wait_until_free(&lock, waited)
                    .map_err(|error| failure("lock", &lock, error))?;
                if !is_free {
                    let words = format!(
                        "the program that made a git room was killed, and has not ended after {waited:?}"
                    );
                    return Err(words.into_bytes());
                }
                let first = read_first_process(folder)
                    .map_err(|error| failure("read the first process in", folder, error))?;
                first.map_or(Ok(()), |first| {
                    kill_started(first.first_process, first.first_process_start, longest())
                        .map_err(text)
                })
            }
        }
    }
}

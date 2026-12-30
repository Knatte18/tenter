//! Removes the lock files that a git which was cut off left behind.

use std::ffi::{CStr, OsStr};
use std::fs::File;
use std::io::{self, Read};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use rustix::fs::{
    AtFlags, CWD, Dir, FileType, OFlags, StatxFlags, StatxTimestamp, fstat, statx, unlinkat,
};
use rustix::io::Errno;

use super::notes::Note;
use crate::faults::failure;
use crate::tent::open::without_links_as;

// The patterns of the locks that the commands of the door take, by the folder that they lie in.
// A `*` stands for any part of a name, and a pattern holds at most one.
const GIT_FOLDER_LOCKS: &[&str] = &[
    "index.lock",
    "HEAD.lock",
    "next-index-*.lock",
    "AUTO_MERGE.lock",
    "CHERRY_PICK_HEAD.lock",
    "REVERT_HEAD.lock",
    "ORIG_HEAD.lock",
    "MERGE_MSG.lock",
];
const COMMON_FOLDER_LOCKS: &[&str] = &["packed-refs.lock"];
const REFTABLE_LOCKS: &[&str] = &["tables.list.lock", "*.ref.lock"];

/// The folder that holds the branches and tags in one of the two forms that git has for them.
const REFTABLE_FOLDER: &str = "reftable";

/// What the full names of branches and tags begin with.
const NAME_PREFIXES: [&[u8]; 2] = [b"refs/heads/", b"refs/tags/"];

/// The most bytes that a `HEAD` can hold and still be read.
const MOST_HEAD: u64 = 1 << 20;

/// How a file or folder is opened to be read, without ever waiting for a pipe.
const TO_READ: OFlags = OFlags::RDONLY
    .union(OFlags::NONBLOCK)
    .union(OFlags::NOCTTY)
    .union(OFlags::CLOEXEC);

/// Removes the locks that the command can have made, and that git would have removed.
/// What cannot be removed is added to the errors.
pub(super) fn remove(note: &Note, errors: &mut Vec<Vec<u8>>) {
    let (git_folder, common_folder) = (&note.git_folder, &note.common_folder);
    remove_from(note, git_folder, &among(GIT_FOLDER_LOCKS), errors);
    remove_from(note, common_folder, &among(COMMON_FOLDER_LOCKS), errors);
    let second = (common_folder != git_folder).then_some(common_folder);
    for folder in [Some(git_folder), second].into_iter().flatten() {
        let folder = folder.join(REFTABLE_FOLDER);
        remove_from(note, &folder, &among(REFTABLE_LOCKS), errors);
    }
    let checked_out = checked_out_branch(git_folder);
    for name in note.new_names.iter().chain(&checked_out) {
        if !is_branch_or_tag(name) {
            continue;
        }
        let lock = common_folder.join(OsStr::from_bytes(&[name, b".lock".as_slice()].concat()));
        if let (Some(folder), Some(name)) = (lock.parent(), lock.file_name()) {
            let is_it = |found: &[u8]| found == name.as_bytes();
            remove_from(note, folder, &is_it, errors);
        }
    }
}

/// Reports whether the text is the full name of a branch or a tag, and cannot lead out of their folders.
fn is_branch_or_tag(name: &[u8]) -> bool {
    let leads_out = name.windows(2).any(|pair| pair == b"..");
    let mut prefixes = NAME_PREFIXES.iter();
    prefixes.any(|prefix| name.starts_with(prefix)) && !leads_out && !name.contains(&0)
}

/// Returns what picks the names that one of the patterns matches.
fn among(patterns: &'static [&'static str]) -> impl Fn(&[u8]) -> bool {
    |name| {
        patterns
            .iter()
            .any(|pattern| match pattern.split_once('*') {
                Some((start, end)) => {
                    name.len() >= start.len() + end.len()
                        && name.starts_with(start.as_bytes())
                        && name.ends_with(end.as_bytes())
                }
                None => name == pattern.as_bytes(),
            })
    }
}

/// Returns what `HEAD` in the git folder names, which is the full name of a branch in a sound repository.
/// There is none for a `HEAD` that holds a commit.
fn checked_out_branch(git_folder: &Path) -> Option<Vec<u8>> {
    let head = git_folder.join("HEAD");
    let file = File::from(without_links_as(CWD, head.as_os_str().as_bytes(), TO_READ).ok()?);
    if !file.metadata().ok()?.is_file() {
        return None;
    }
    let mut content = Vec::new();
    file.take(MOST_HEAD + 1).read_to_end(&mut content).ok()?;
    if content.len() as u64 > MOST_HEAD {
        return None;
    }
    let end = content.iter().rposition(|&byte| byte != b'\n')? + 1;
    content[..end].strip_prefix(b"ref: ").map(<[u8]>::to_vec)
}

/// Removes the files in the folder that `is_lock` picks by name and that the command can have made.
/// It follows no link on the way to the folder, and does nothing when there is no such folder.
fn remove_from(
    note: &Note,
    folder: &Path,
    is_lock: &dyn Fn(&[u8]) -> bool,
    errors: &mut Vec<Vec<u8>>,
) {
    let opened = match without_links_as(CWD, folder.as_os_str().as_bytes(), TO_READ) {
        Err(Errno::NOENT | Errno::NOTDIR | Errno::LOOP) => return,
        Err(error) => {
            errors.push(failure("open", folder, io::Error::from(error)));
            return;
        }
        Ok(opened) => opened,
    };
    let names = || -> rustix::io::Result<Vec<_>> {
        if FileType::from_raw_mode(fstat(&opened)?.st_mode) != FileType::Directory {
            return Ok(Vec::new());
        }
        Dir::read_from(&opened)?
            .map(|entry| entry.map(|entry| entry.file_name().to_owned()))
            .collect()
    };
    match names() {
        Err(error) => errors.push(failure("read", folder, io::Error::from(error))),
        Ok(names) => {
            for name in names.iter().filter(|name| is_lock(name.to_bytes())) {
                if let Err((doing, error)) = remove_lock(note, &opened, name) {
                    let path = folder.join(OsStr::from_bytes(name.to_bytes()));
                    errors.push(failure(doing, &path, io::Error::from(error)));
                }
            }
        }
    }
}

/// Removes the ordinary file with the name in the folder, when it was made while the command ran.
/// The error says what could not be done, and why.
fn remove_lock(note: &Note, folder: &OwnedFd, name: &CStr) -> Result<(), (&'static str, Errno)> {
    let asked = StatxFlags::TYPE | StatxFlags::MTIME | StatxFlags::BTIME;
    let about = match statx(folder, name, AtFlags::SYMLINK_NOFOLLOW, asked) {
        Err(Errno::NOENT) => return Ok(()),
        looked => looked.map_err(|error| ("look at", error))?,
    };
    // Some file systems do not keep when a file was made. Git writes a lock right after it has made it.
    let made = if about.stx_mask & StatxFlags::BTIME.bits() == 0 {
        about.stx_mtime
    } else {
        about.stx_btime
    };
    let at = nanoseconds(&made);
    let is_file = FileType::from_raw_mode(about.stx_mode.into()) == FileType::RegularFile;
    if !is_file || at < note.began || at > note.latest {
        return Ok(());
    }
    match unlinkat(folder, name, AtFlags::empty()) {
        Err(Errno::NOENT) => Ok(()),
        removed => removed.map_err(|error| ("remove", error)),
    }
}

/// Returns the time in nanoseconds since 1970.
fn nanoseconds(time: &StatxTimestamp) -> i64 {
    time.tv_sec
        .saturating_mul(1_000_000_000)
        .saturating_add(time.tv_nsec.into())
}

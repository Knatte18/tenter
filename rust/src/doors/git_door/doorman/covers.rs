//! Finds the other repositories in a checkout, and decides what of each is covered in the room for the command.

use std::fs;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::sync::Arc;
use std::thread;

use rustix::fs::{CWD, FileType, fstat};

use super::git_names::names_in;
use super::links::StoredLink;
use super::rooms::{Room, nearest, plain, put_in};
use super::settings::Purpose;
use crate::doors::door::waiting::Ends;
use crate::faults::{failure, hold_panic, resume_panic};
use crate::finished::{Kind, Place};
use crate::list::is_covered;
use crate::look_up::{as_path, join, parent};
use crate::tent::open::without_links;

/// What git says before the name of a submodule.
const SUBMODULE: &[u8] = b"160000 ";

impl Room {
    /// Learns which files git knows, and finds what to cover of each submodule and of every other repository.
    /// It refuses a working folder that lies in one of them. The room for questions must be open.
    /// The words of a refusal are not safe to print.
    pub fn take_covers(&mut self, ends: &Ends) -> Result<(), Vec<u8>> {
        let top = self.top().to_vec();
        let mut question = self.git(Purpose::Question, ["ls-files", "-z", "--stage"]);
        question.folder = Some(as_path(&top).to_path_buf());
        let list = Arc::clone(&self.list);
        // Both take longer the more files there are, and neither needs what the other finds.
        let (answer, searched) = thread::scope(|scope| {
            let search = thread::Builder::new()
                .spawn_scoped(scope, || hold_panic(|| names_in(&list, &top)))?;
            let answer = self.ask(question, &[], ends);
            Ok((answer, search.join()))
        })
        .map_err(|error: io::Error| failure("search", as_path(&top), error))?;
        // A panic of the search goes on before a failed question is returned, so that it is told too.
        let mut git_files = searched
            .expect("the search catches its own panics")
            .unwrap_or_else(|panicked| resume_panic(panicked));
        let done = answer?;
        self.known.clear();
        self.submodules.clear();
        self.links.clear();
        self.covers.clear();
        for entry in split_zero(&done.output) {
            let file = entry
                .iter()
                .position(|&byte| byte == b'\t')
                .map_or(&b""[..], |at| &entry[at + 1..]);
            self.known.push(file.to_vec());
            self.links.extend(StoredLink::of_entry(entry, 1));
            if !entry.starts_with(SUBMODULE) {
                continue;
            }
            let path = join(&top, file);
            if is_real_folder(&path)
                && nearest(&self.places, &path).is_some_and(|place| place.kind.is_readable())
            {
                self.add_cover(plain(&path, Kind::EmptyFolder));
            }
            self.submodules.push(path);
        }
        // A folder sorts before what lies in it, so the outermost repository is covered first.
        git_files.sort_by(|a, b| {
            let folder = |path: &std::path::PathBuf| parent(path.as_os_str().as_bytes()).to_vec();
            folder(a).cmp(&folder(b))
        });
        for git_file in git_files {
            let git_file = git_file.as_os_str().as_bytes();
            let folder = parent(git_file);
            if folder != top {
                self.cover_repository(folder, git_file);
            }
        }
        let folder = self.folder.as_bytes();
        match self.cover_around(folder) {
            Some(cover) => Err(self.not_in_checkout(cover.path.as_bytes())),
            None => Ok(()),
        }
    }

    /// Returns the refusal of the working folder, which is the covered folder or lies in it.
    fn not_in_checkout(&self, covered: &[u8]) -> Vec<u8> {
        let (folder, top) = (self.folder.as_bytes(), self.top());
        let is_submodule = self.submodules.iter().any(|path| path == covered);
        if is_submodule && fs::symlink_metadata(as_path(&join(covered, b".git"))).is_err() {
            return [
                covered,
                b" is the place of a submodule that is not fetched: someone outside must fetch it \
                    with git submodule update --init, and commands for the project itself are run from ",
                top,
            ]
            .concat();
        }
        let start = if folder == covered {
            [folder, b" is"].concat()
        } else {
            [folder, b" lies in ", covered, b", which is"].concat()
        };
        [&start, b" another repository than ".as_slice(), top].concat()
    }

    /// Covers the folder, which holds the `.git`, or that `.git` alone when files of the project lie in the folder too.
    fn cover_repository(&mut self, folder: &[u8], git_file: &[u8]) {
        if !self.knows_file_in(folder) {
            self.add_cover(plain(folder, Kind::EmptyFolder));
            return;
        }
        let Ok(about) = fs::symlink_metadata(as_path(git_file)) else {
            return;
        };
        if about.is_dir() {
            self.add_cover(plain(git_file, Kind::EmptyFolder));
        } else if about.is_file() {
            self.add_cover(put_in(git_file.to_vec(), b""));
        }
    }

    /// Adds the cover, unless one around it is there already.
    fn add_cover(&mut self, cover: Place) {
        if self.cover_around(cover.path.as_bytes()).is_none() {
            self.covers.push(cover);
        }
    }

    /// Returns the cover that the path lies at or below.
    pub(super) fn cover_around(&self, path: &[u8]) -> Option<&Place> {
        let mut covers = self.covers.iter();
        covers.find(|cover| is_covered(path, cover.path.as_bytes()))
    }

    /// Reports whether git knows a file below the folder, which must lie in the checkout.
    pub(super) fn knows_file_in(&self, folder: &[u8]) -> bool {
        let below = [self.seen_from_top(folder), b"/"].concat();
        // Git gives the files sorted by their bytes.
        let at = self.known.partition_point(|file| *file < below);
        self.known
            .get(at)
            .is_some_and(|file| file.starts_with(&below))
    }

    /// Returns the path, which must lie in the checkout, as seen from the top folder.
    pub(super) fn seen_from_top<'a>(&self, path: &'a [u8]) -> &'a [u8] {
        let top = self.top();
        if path == top {
            return b".";
        }
        let above = top.strip_suffix(b"/").unwrap_or(top);
        path.strip_prefix(above)
            .and_then(|below| below.strip_prefix(b"/"))
            .unwrap_or(path)
    }

    /// Returns the top folder of the checkout.
    pub(super) fn top(&self) -> &[u8] {
        let folder = self.checkout.folder.as_deref();
        folder
            .expect("a command works in a checkout that has files")
            .as_os_str()
            .as_bytes()
    }
}

/// Reports whether the path is a folder that no link leads to.
fn is_real_folder(path: &[u8]) -> bool {
    without_links(CWD, path)
        .and_then(fstat)
        .is_ok_and(|about| FileType::from_raw_mode(about.st_mode) == FileType::Directory)
}

/// Returns the texts in what git printed, each of which ends with a zero byte.
pub(super) fn split_zero(printed: &[u8]) -> Vec<&[u8]> {
    if printed.is_empty() {
        return Vec::new();
    }
    let printed = printed.strip_suffix(b"\0").unwrap_or(printed);
    printed.split(|&byte| byte == 0).collect()
}

//! Decides which files a command takes from the folder, and leaves out those that the doorman cannot add.

use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::io::ErrorKind;
use std::iter::once;
use std::os::unix::ffi::OsStrExt;

use super::covers::split_zero;
use super::left_out::{IN_REPOSITORY, LeftOut, closed_by, leads_out, needs_filter};
use super::pathspecs::{Pathspec, read_pathspec, written_of};
use super::rooms::{Room, Unanswered, nearest};
use super::settings::Purpose;
use crate::doors::door::waiting::Ends;
use crate::doors::git_door::shim::request::Request;
use crate::finished::{Kind, Place};
use crate::list::is_covered;
use crate::look_up::{as_path, clean, join, name_of};

/// The most bytes of the paths that one question to git holds. Linux bounds the arguments of a program.
const LONGEST_GROUP: usize = 1 << 19;

/// What an argument takes beyond its text: Linux counts its end and the number that leads to it too.
const PER_ARGUMENT: usize = 16;

/// The text around the name of a folder in git's warning that it cannot search it.
const UNSEARCHED_START: &[u8] = b"warning: could not open directory '";
const UNSEARCHED_END: &[u8] = b"': Permission denied";

/// The text after the name of a file in git's message that it may not look at it.
const DENIED_END: &[u8] = b": Permission denied";

/// What a command takes from the folder.
#[derive(Default)]
pub(super) struct Selection {
    /// For git: the paths of the agent that have something to take, and those that exclude.
    pub paths: Vec<Vec<u8>>,
    pub left: LeftOut,
    /// Whether the agent named paths, and none of them has anything left to take.
    pub is_emptied: bool,
}

/// A file that git would take and the doorman leaves out.
struct Skipped {
    /// The name that the agent is told.
    shown: Vec<u8>,
    reason: Vec<u8>,
    /// Is false for a file that the agent is told nothing about.
    is_named: bool,
    /// Whether the file lies in a folder that is left out whole.
    is_covered: bool,
}

/// The files that are left out, each as seen from the top folder.
type SkippedFiles = BTreeMap<Vec<u8>, Skipped>;

/// A file as seen from the top folder, and the name of the filter that it needs.
type Filtered = (Vec<u8>, Vec<u8>);

/// What git would take, and the folders that it could not search.
#[derive(Default)]
struct Taken {
    /// Sorted, and as seen from the top folder. Another repository has a slash at the end.
    files: Vec<Vec<u8>>,
    /// The full paths of the folders.
    unsearched: Vec<Vec<u8>>,
}

impl Room {
    /// Returns what the request takes from the folder. A request without paths is about the whole checkout.
    pub(super) fn choose(
        &mut self,
        request: &Request,
        ends: &Ends,
    ) -> Result<Selection, Unanswered> {
        let (excluding, mut asked): (Vec<Pathspec>, Vec<Pathspec>) = request
            .paths
            .iter()
            .map(|path| read_pathspec(path.as_bytes()))
            .partition(|spec| spec.excludes);
        let mut left = LeftOut::default();
        let has_named = !asked.is_empty();
        if has_named {
            asked.retain(|spec| !self.drop_shut(spec, &mut left));
        } else {
            asked = vec![read_pathspec(b":/")];
        }
        let taken = self.ask_taken(request, &asked, &excluding, ends)?;
        let mut skipped = self.skipped_of(request, &taken.files, ends)?;
        if has_named && !skipped.is_empty() {
            asked =
                self.drop_emptied(request, asked, &excluding, &taken.files, &mut skipped, ends)?;
        }
        for one in skipped.values().filter(|one| one.is_named) {
            left.add(&one.reason, &one.shown);
        }
        for folder in &taken.unsearched {
            if let Some(around) = self.closed_around(folder)
                && around.decider.is_some()
            {
                let shown = [self.seen_from_top(folder), b"/"].concat();
                left.add(&closed_by(around), &shown);
            }
        }
        let is_emptied = asked.is_empty();
        let mut paths: Vec<Vec<u8>> = written_of(&asked)
            .into_iter()
            .chain(written_of(&excluding))
            .map(<[u8]>::to_vec)
            .collect();
        let mut excluded = self.excluded(&skipped, &asked);
        if request.takes_new_files() && !request.has("--force") {
            excluded = self.without_ignored(excluded, ends)?;
        }
        let start: &[u8] = b":(exclude,top,literal)";
        paths.extend(excluded.iter().map(|file| [start, file].concat()));
        Ok(Selection {
            paths,
            left,
            is_emptied,
        })
    }

    /// Reports whether the path leads only to what is closed or covered, and then adds it to what is left out.
    fn drop_shut(&self, spec: &Pathspec, left: &mut LeftOut) -> bool {
        let (path, is_whole) = self.fixed_part(spec);
        if spec.is_odd || !is_covered(&path, self.top()) {
            return false;
        }
        let shown = if is_whole {
            self.seen_from_top(&path)
        } else {
            &spec.written
        };
        if self.cover_around(&path).is_some() {
            left.add(IN_REPOSITORY, shown);
            return true;
        }
        match self.closed_around(&path) {
            Some(around) if !self.has_open_below(&path) => {
                left.add(&closed_by(around), shown);
                true
            }
            _ => false,
        }
    }

    /// Returns the files that git would take for the paths asked, another repository that git would add among them.
    /// A known file whose time or size is not as git noted it counts, also when its content is the same,
    /// and so does one that git may not look at.
    fn ask_taken(
        &mut self,
        request: &Request,
        asked: &[Pathspec],
        excluding: &[Pathspec],
        ends: &Ends,
    ) -> Result<Taken, Unanswered> {
        // For a path in the top folder, git ls-files --modified looks at every file that git knows,
        // and this only at those of the path.
        let changed = [
            "diff-files",
            "-z",
            "--name-only",
            "--no-relative",
            "--no-renames",
            // Git would start another git to look for changes inside a submodule.
            "--ignore-submodules=dirty",
            "--",
        ];
        let mut new = vec!["ls-files", "-z", "--full-name", "--others"];
        if !request.has("--force") {
            new.push("--exclude-standard");
        }
        new.push("--");
        let mut taken = Taken::default();
        for group in in_groups(&written_of(asked)) {
            let done = self.ask_about(&changed, group, excluding, ends)?;
            let files = split_zero(&done.output).into_iter().map(<[u8]>::to_vec);
            taken.files.extend(files);
            // Git leaves a file that it may not look at out of its answer, and names it in a message.
            taken.files.extend(self.denied_files(&done.errors));
            if !request.takes_new_files() {
                continue;
            }
            let done = self.ask_about(&new, group, excluding, ends)?;
            let files = split_zero(&done.output).into_iter().map(<[u8]>::to_vec);
            taken.files.extend(files);
            let lines = done.errors.split_inclusive(|&byte| byte == b'\n');
            let folders = lines.filter_map(|line| self.unsearched_folder(line));
            taken.unsearched.extend(folders);
        }
        if request.compares_with_head() {
            let staged = self.ask_staged(asked, excluding, ends)?;
            taken.files.extend(staged);
        }
        taken.files.sort();
        taken.files.dedup();
        Ok(taken)
    }

    /// Returns the files that are staged for the paths asked, as seen from the top folder.
    /// Before the first commit, those are all that the index holds.
    fn ask_staged(
        &mut self,
        asked: &[Pathspec],
        excluding: &[Pathspec],
        ends: &Ends,
    ) -> Result<Vec<Vec<u8>>, Unanswered> {
        let question: &[&str] = if self.head(ends)?.is_empty() {
            &["ls-files", "-z", "--full-name", "--cached", "--"]
        } else {
            &[
                "diff-index",
                "--cached",
                "--name-only",
                "--no-relative",
                "--no-renames",
                "-z",
                "HEAD",
                "--",
            ]
        };
        let mut files = Vec::new();
        for group in in_groups(&written_of(asked)) {
            let done = self.ask_about(question, group, excluding, ends)?;
            files.extend(split_zero(&done.output).into_iter().map(<[u8]>::to_vec));
        }
        Ok(files)
    }

    /// Asks git the question about the paths of one group, with those that exclude.
    pub(super) fn ask_about(
        &mut self,
        question: &[&str],
        group: &[&[u8]],
        excluding: &[Pathspec],
        ends: &Ends,
    ) -> Result<super::rooms::Done, Unanswered> {
        let arguments = question
            .iter()
            .map(|word| word.as_bytes())
            .chain(group.iter().copied())
            .chain(written_of(excluding));
        let run = self.git(Purpose::Question, arguments);
        self.question(run, &[], ends)
    }

    /// Returns those of the files that the doorman leaves out of what the request takes.
    /// A link that leads out is not among them when it holds the same as what the request compares it with.
    fn skipped_of(
        &mut self,
        request: &Request,
        files: &[Vec<u8>],
        ends: &Ends,
    ) -> Result<SkippedFiles, Unanswered> {
        let mut skipped = SkippedFiles::new();
        let mut links_out = BTreeSet::new();
        let mut rest = Vec::new();
        for file in files {
            let path = self.in_checkout(file);
            let one = if let Some(cover) = self.cover_around(&path) {
                Skipped {
                    shown: self.seen_from_top(cover.path.as_bytes()).to_vec(),
                    reason: IN_REPOSITORY.to_vec(),
                    is_named: true,
                    is_covered: true,
                }
            } else if let Some(around) = self.closed_around(&path) {
                Skipped {
                    shown: file.clone(),
                    reason: closed_by(around),
                    is_named: around.decider.is_some(),
                    is_covered: !self.has_open_below(around.path.as_bytes()),
                }
            } else if file.ends_with(b"/") {
                Skipped {
                    shown: self.seen_from_top(&path).to_vec(),
                    reason: IN_REPOSITORY.to_vec(),
                    is_named: true,
                    is_covered: false,
                }
            } else if let Some(leads_to) = self.way_out_on_disk(file) {
                links_out.insert(file.clone());
                Skipped {
                    shown: file.clone(),
                    reason: leads_out(&leads_to),
                    is_named: true,
                    is_covered: false,
                }
            } else {
                rest.push(file.as_slice());
                continue;
            };
            skipped.insert(file.clone(), one);
        }
        if !links_out.is_empty() {
            let stored = if request.compares_with_head() {
                self.links_in_head(ends)?
            } else {
                self.links.clone()
            };
            for file in self.unchanged_links(&links_out, &stored, ends)? {
                skipped.remove(&file);
            }
        }
        if rest.is_empty() {
            return Ok(skipped);
        }
        let present = self.present_of(&rest);
        for (file, filter) in self.ask_filters(None, present, ends)? {
            let one = Skipped {
                shown: file.clone(),
                reason: needs_filter(&filter),
                is_named: true,
                is_covered: false,
            };
            skipped.insert(file, one);
        }
        Ok(skipped)
    }

    /// Returns those of the files that need a filter which some settings describe, each with the name of the filter.
    /// Each of the files is as seen from the top folder and ends with a zero byte.
    /// The attributes are those of the folder, or those that the option `from` of git names.
    pub(super) fn ask_filters(
        &mut self,
        from: Option<&str>,
        files: Vec<u8>,
        ends: &Ends,
    ) -> Result<Vec<Filtered>, Unanswered> {
        let words = ["check-attr"]
            .into_iter()
            .chain(from)
            .chain(["-z", "--stdin", "filter"]);
        let mut question = self.git(Purpose::Question, words);
        question.folder = Some(as_path(self.top()).to_path_buf());
        question.input = files;
        let done = self.question(question, &[], ends)?;
        // Each file has three texts: its name, the name of the attribute and the value.
        let texts = split_zero(&done.output);
        // Git takes a file as it is when no settings describe its filter.
        let is_described = |filter: &[u8]| {
            let outside = self.filters_outside.as_ref();
            self.own.filters.contains(filter) || outside.is_none_or(|names| names.contains(filter))
        };
        let filtered = texts.as_chunks::<3>().0.iter().filter(|[_, _, value]| {
            *value != b"unspecified" && *value != b"unset" && is_described(value)
        });
        Ok(filtered
            .map(|[file, _, filter]| (file.to_vec(), filter.to_vec()))
            .collect())
    }

    /// Returns those of the files that have not been removed from the checkout, each followed by a zero byte.
    fn present_of(&self, files: &[&[u8]]) -> Vec<u8> {
        let mut present = Vec::new();
        for file in files {
            let removed = match fs::symlink_metadata(as_path(&self.in_checkout(file))) {
                // Where a folder has the name of a file, the file is removed too.
                Ok(about) => about.is_dir(),
                Err(error) => {
                    matches!(error.kind(), ErrorKind::NotFound | ErrorKind::NotADirectory)
                }
            };
            if !removed {
                present.extend_from_slice(file);
                present.push(0);
            }
        }
        present
    }

    /// Returns those of the paths asked that still have something to take when what is skipped is left out.
    /// One that git finds nothing for stays, so that git says so itself.
    /// Every file of one that is dropped is named. The files must be all that git would take, sorted.
    fn drop_emptied(
        &mut self,
        request: &Request,
        asked: Vec<Pathspec>,
        excluding: &[Pathspec],
        files: &[Vec<u8>],
        skipped: &mut SkippedFiles,
        ends: &Ends,
    ) -> Result<Vec<Pathspec>, Unanswered> {
        let mut kept = Vec::new();
        for spec in asked {
            let matched = self.matched_by(request, &spec, excluding, files, ends)?;
            if matched.is_empty() || matched.iter().any(|file| !skipped.contains_key(file)) {
                kept.push(spec);
                continue;
            }
            for file in &matched {
                if let Some(one) = skipped.get_mut(file) {
                    one.is_named = true;
                }
            }
        }
        Ok(kept)
    }

    /// Returns those of the files that git would take for the path alone. The files must be sorted.
    fn matched_by(
        &mut self,
        request: &Request,
        spec: &Pathspec,
        excluding: &[Pathspec],
        files: &[Vec<u8>],
        ends: &Ends,
    ) -> Result<Vec<Vec<u8>>, Unanswered> {
        let (path, is_whole) = self.fixed_part(spec);
        if !is_whole || spec.is_odd || !is_covered(&path, self.top()) {
            let alone = std::slice::from_ref(spec);
            return Ok(self.ask_taken(request, alone, excluding, ends)?.files);
        }
        if path == self.top() {
            return Ok(files.to_vec());
        }
        let name = self.seen_from_top(&path);
        let mut matched = Vec::new();
        if files
            .binary_search_by(|file| file.as_slice().cmp(name))
            .is_ok()
        {
            matched.push(name.to_vec());
        }
        let below = [name, b"/"].concat();
        let first = files.partition_point(|file| *file < below);
        let inside = files[first..]
            .iter()
            .take_while(|file| file.starts_with(&below));
        matched.extend(inside.cloned());
        Ok(matched)
    }

    /// Returns those of the files and folders, each as seen from the top folder, that git does not ignore.
    /// One that git knows, or that holds a file that git knows, is not ignored.
    fn without_ignored(
        &mut self,
        mut files: Vec<Vec<u8>>,
        ends: &Ends,
    ) -> Result<Vec<Vec<u8>>, Unanswered> {
        const NONE_IGNORED: u8 = 1;
        // It keeps git from reading a colon at the start of a name as a sign.
        const HERE: &[u8] = b"./";
        let mut input = Vec::new();
        for file in &files {
            let path = self.in_checkout(file);
            // Git gives no answer at all when one of the paths lies in a submodule.
            if !self.submodules.iter().any(|one| is_covered(&path, one)) {
                input.extend([HERE, file, b"\0"].concat());
            }
        }
        if input.is_empty() {
            return Ok(files);
        }
        // Neither question finds all. Against the index, git reads a name with wildcard signs as a pattern,
        // which a known file can match. Without it, git misses an ignore file that only the index holds,
        // as in a sparse checkout.
        let mut ignored: HashSet<Vec<u8>> = HashSet::new();
        for against in [None, Some("--no-index")] {
            let words = ["check-ignore", "-z", "--stdin"].into_iter().chain(against);
            let mut question = self.git(Purpose::Question, words);
            question.folder = Some(as_path(self.top()).to_path_buf());
            question.input.clone_from(&input);
            let done = self.question(question, &[NONE_IGNORED], ends)?;
            let names = split_zero(&done.output).into_iter();
            let names = names.filter_map(|path| path.strip_prefix(HERE));
            ignored.extend(names.map(<[u8]>::to_vec));
        }
        files.retain(|file| {
            !ignored.contains(file)
                || self.known.binary_search(file).is_ok()
                || self.knows_file_in(&self.in_checkout(file))
        });
        Ok(files)
    }

    /// Returns what git must not take when it gets the paths asked, since it is closed, covered or skipped.
    /// Each is as seen from the top folder.
    fn excluded(&self, skipped: &SkippedFiles, asked: &[Pathspec]) -> Vec<Vec<u8>> {
        let top = self.top();
        let mut paths = Vec::new();
        let mut exclude = |path: &[u8]| {
            let is_reached = |spec: &Pathspec| {
                let (from, _) = self.fixed_part(spec);
                // Git follows a link that leads into the checkout, so a path from outside can reach anything there.
                spec.is_odd
                    || !is_covered(&from, top)
                    || is_covered(path, &from)
                    || is_covered(&from, path)
            };
            // Beside any other path, git does not find a new file in an open folder that lies in a closed one.
            if asked.iter().any(is_reached) {
                paths.push(self.seen_from_top(path).to_vec());
            }
        };
        for one in &self.places {
            let path = one.path.as_bytes();
            if path != top
                && is_covered(path, top)
                && is_closed(one)
                && self.cover_around(path).is_none()
                && !self.has_open_below(path)
            {
                exclude(path);
            }
        }
        for cover in &self.covers {
            if name_of(cover.path.as_bytes()) != b".git" {
                exclude(cover.path.as_bytes());
            }
        }
        for (file, one) in skipped {
            if !one.is_covered {
                exclude(&self.in_checkout(file));
            }
        }
        paths
    }

    /// Returns the full path of the path up to its first wildcard, and whether that is all of it.
    fn fixed_part(&self, spec: &Pathspec) -> (Vec<u8>, bool) {
        let folder = if spec.is_from_top {
            self.top()
        } else {
            self.folder.as_bytes()
        };
        let (path, is_whole) = spec.fixed_part(as_path(folder));
        (path.as_os_str().as_bytes().to_vec(), is_whole)
    }

    /// Returns the full path of what git names as seen from the top folder.
    pub(super) fn in_checkout(&self, file: &[u8]) -> Vec<u8> {
        clean(&join(self.top(), file))
            .into_os_string()
            .into_encoded_bytes()
    }

    /// Returns the closed place that decides for the path, when the path is closed.
    pub(super) fn closed_around(&self, path: &[u8]) -> Option<&Place> {
        nearest(&self.places, path).filter(|place| is_closed(place))
    }

    /// Reports whether something open lies below the folder.
    fn has_open_below(&self, folder: &[u8]) -> bool {
        self.places.iter().any(|place| {
            !is_closed(place) && place.path.as_bytes() != folder && place.path.lies_in(folder)
        })
    }

    /// Returns the full path of the folder that git warns about in the line, when that is its warning.
    fn unsearched_folder(&self, line: &[u8]) -> Option<Vec<u8>> {
        let line = line.strip_suffix(b"\n").unwrap_or(line);
        let folder = line
            .strip_prefix(UNSEARCHED_START)?
            .strip_suffix(UNSEARCHED_END)?;
        Some(self.in_checkout(folder))
    }

    /// Returns the known files that git says in its messages it may not look at.
    fn denied_files(&self, messages: &[u8]) -> Vec<Vec<u8>> {
        let mut files = Vec::new();
        let (mut start, mut end) = (0, 0);
        for line in messages.split_inclusive(|&byte| byte == b'\n') {
            end += line.len();
            let message = &messages[start..end];
            let message = message.strip_suffix(b"\n").unwrap_or(message);
            let Some(text) = message.strip_suffix(DENIED_END) else {
                continue;
            };
            // A name can hold line breaks, so it can begin at any line since the message before.
            // Other messages of git end in the same words, and hold no known name.
            let breaks = text.iter().enumerate().filter(|&(_, &byte)| byte == b'\n');
            let mut names = once(0)
                .chain(breaks.map(|(at, _)| at + 1))
                .map(|from| &text[from..]);
            let known = names.find(|name| {
                let found = self
                    .known
                    .binary_search_by(|known| known.as_slice().cmp(name));
                found.is_ok()
            });
            files.extend(known.map(<[u8]>::to_vec));
            start = end;
        }
        files
    }

    /// Returns what git wrote without its warnings about the folders that are closed.
    pub(super) fn without_closed_folders(&self, written: &[u8]) -> Vec<u8> {
        let lines = written.split_inclusive(|&byte| byte == b'\n');
        let kept = lines.filter(|line| {
            let folder = self.unsearched_folder(line);
            folder.is_none_or(|folder| self.closed_around(&folder).is_none())
        });
        kept.flatten().copied().collect()
    }
}

/// Reports whether nothing in the place can be read.
fn is_closed(place: &Place) -> bool {
    matches!(place.kind, Kind::ClosedFile | Kind::ClosedFolder)
}

/// Returns the paths in groups that each fit in one question.
pub(super) fn in_groups<'a, 'b>(paths: &'a [&'b [u8]]) -> Vec<&'a [&'b [u8]]> {
    let mut groups = Vec::new();
    let (mut start, mut size) = (0, 0);
    for (at, path) in paths.iter().enumerate() {
        size += path.len() + PER_ARGUMENT;
        if size > LONGEST_GROUP && at > start {
            groups.push(&paths[start..at]);
            (start, size) = (at, path.len() + PER_ARGUMENT);
        }
    }
    if start < paths.len() {
        groups.push(&paths[start..]);
    }
    groups
}

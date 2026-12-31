//! Settles which protected folders that are missing are held, so that no program in the tent can make them:
//! those at the top of a checkout that the policy itself opens for writing.
//! It also knows the empty folders that hold such a place already.

use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::{fs, path::Path};

use rustix::fs::{Access, StatVfsMountFlags, access, statvfs};

use super::levels::{Decisions, Level};
use super::lines::{ClosingLine, ExcludedLink, Gathered, Hit, Rule, Source, TargetFate};
use super::look_up::{as_path, is_own, join, name_of, names, parent};
use super::making::Refused;
use crate::held_folders;
use crate::list::is_covered;
use crate::policy::{Key, PathLine};
use crate::repositories;

/// The most checkouts that get a new folder, those around the start folder left out.
const MOST_CHECKOUTS: usize = 20;

/// The most places that new folders in checkouts which are not around the start folder may give a list.
/// With more, a start takes much longer.
const MOST_PLACES: usize = 1000;

/// Reports whether tenter made the folder at the looked-up path to hold a protected name:
/// it has the mark and is empty, and lies at the top of a checkout. Such a folder counts as missing.
pub fn is_tenters_own(path: &[u8]) -> bool {
    let is_named = held_folders::NAMES
        .iter()
        .any(|name| name.as_bytes() == name_of(path));
    is_named && held_folders::is_empty_with_mark(as_path(path)) && is_checkout(parent(path))
}

/// Reports whether the looked-up folder is the top of a checkout.
fn is_checkout(folder: &[u8]) -> bool {
    let folder = as_path(folder);
    repositories::around(folder).is_some_and(|checkout| checkout.folder.as_deref() == Some(folder))
}

impl<'a> Gathered<'a> {
    /// Adds a rule that locks or closes each protected folder to hold, and has it made before the tent.
    /// `decided` holds what the list opens. It reports whether there is any.
    pub fn hold_missing_folders(&mut self, decided: &Decisions) -> Result<bool, Refused> {
        let closing = self.lines_closing(&held_folders::NAMES)?;
        let start = self.input.start_folder.as_bytes();
        let earlier = self.folders_to_make.len();
        // The places before anything is held, and later with the folders that hold a place already.
        let mut place_count = self.places(decided).len();
        // The missing folders of each checkout that the limits count.
        let mut others: Vec<Vec<Vec<u8>>> = Vec::new();
        for top in self.writable_tops(decided) {
            let (made, missing): (Vec<_>, Vec<_>) = self
                .unopened_folders(&top)
                .into_iter()
                .partition(|path| is_tenters_own(path));
            let missing = if can_be_changed(&top) {
                missing
            } else {
                Vec::new()
            };
            let is_around_start = is_covered(start, &top);
            if !is_around_start {
                place_count += made.len();
            }
            self.hold(made, &closing);
            if is_around_start {
                self.hold(missing, &closing);
            } else if !missing.is_empty() {
                others.push(missing);
            }
        }

        let all = others.len();
        let mut left_out = None;
        for (at, missing) in others.into_iter().enumerate() {
            place_count += missing.len();
            if at == MOST_CHECKOUTS || place_count > MOST_PLACES {
                left_out = missing
                    .first()
                    .map(|path| (all - at, parent(path).to_vec()));
                break;
            }
            self.hold(missing, &closing);
        }
        if let Some((count, first)) = left_out {
            let start = format!(
                "the protected folders that are missing in the checkouts past the limit of {MOST_CHECKOUTS} checkouts \
                 or {MOST_PLACES} places, such as .vscode, are not held, so an agent can make them: \
                 it leaves out {count}, the first of them "
            );
            self.search.notes.push([start.as_bytes(), &first].concat());
        }
        Ok(self.folders_to_make.len() > earlier)
    }

    /// Returns the top of each checkout that the policy itself opens for writing in `decided`:
    /// those with the fewest names in their path first, and then by path.
    fn writable_tops(&self, decided: &Decisions) -> Vec<Vec<u8>> {
        let folders = self.search.checkouts.iter();
        let mut tops: Vec<Vec<u8>> = folders
            .filter_map(|checkout| checkout.folder.as_deref())
            .map(|folder| folder.as_os_str().as_bytes())
            .filter(|top| decided.policy_write_around(top).is_some())
            .map(<[u8]>::to_vec)
            .collect();
        tops.sort_by_cached_key(|top| (names(top).count(), top.clone()));
        tops
    }

    /// Returns the path of each protected folder that is missing at the top, or that tenter has made there,
    /// but for those that the policy opens by their name or that a line has a rule for.
    fn unopened_folders(&self, top: &[u8]) -> Vec<Vec<u8>> {
        held_folders::NAMES
            .iter()
            .filter(|name| !self.is_opened(name.as_bytes()))
            .map(|name| join(top, name.as_bytes()))
            .filter(|path| !self.rules.contains_key(path))
            .filter(|path| is_missing(as_path(path)) || is_tenters_own(path))
            .collect()
    }

    /// Holds the folders: closed where a line under `exclude` would close them, and else locked.
    /// Such a line then has a use.
    fn hold(&mut self, folders: Vec<Vec<u8>>, closing: &[ClosingLine<'a>]) {
        for path in folders {
            let lock = Rule::of_tenter(Level::Locked, false);
            self.make_folder(&path, &lock.from);
            let mut rules = self.close_by_lines(&path, closing);
            rules.extend(self.close_through_links_to(&path));
            if rules.is_empty() {
                rules.push(lock);
            }
            for rule in rules {
                self.add_rule(path.clone(), rule);
            }
        }
    }

    /// Returns a closing rule for each of the lines that would close the missing folder at the path.
    /// Such a line then has a use, and the links that lead it there are recorded.
    fn close_by_lines(&mut self, path: &[u8], closing: &[ClosingLine<'a>]) -> Vec<Rule> {
        let mut rules = Vec::new();
        for line in closing.iter().filter(|line| line.closes(path)) {
            self.take_back_skip(line.line, &line.from);
            let mut rule = Rule::new(Level::Closed, line.from.clone());
            if !line.links.is_empty() {
                rule.is_through_link = true;
                self.excluded_links.push(ExcludedLink {
                    line: line.line,
                    links: line.links.clone(),
                    target: path.to_vec(),
                    fate: TargetFate::Closed,
                });
            }
            rules.push(rule);
        }
        rules
    }

    /// Returns a closing rule for each line under `exclude` that reaches the missing folder at the path
    /// through links. Such a line then has a use, and its links are recorded.
    fn close_through_links_to(&mut self, path: &[u8]) -> Vec<Rule> {
        let by_path: Vec<(&PathLine, Source, Hit)> = self
            .held
            .iter()
            .filter(|held| held.line.key == Key::Exclude)
            .flat_map(|held| {
                let hits = held.missing.iter();
                hits.filter(|hit| hit.path == path && !hit.links.is_empty())
                    .map(|hit| (held.line, held.from.clone(), hit.clone()))
            })
            .collect();
        let mut rules = Vec::new();
        for (line, from, hit) in by_path {
            self.take_back_skip(line, &from);
            rules.push(self.rule_for(line, &from, &hit));
        }
        for (from, excluded) in &self.search.missing_targets {
            if excluded.target == path {
                let mut rule = Rule::new(Level::Closed, from.clone());
                rule.is_through_link = true;
                rules.push(rule);
                self.excluded_links.push(excluded.clone());
            }
        }
        rules
    }
}

/// Reports whether nothing lies at the path.
fn is_missing(path: &Path) -> bool {
    fs::symlink_metadata(path).is_err_and(|error| error.kind() == ErrorKind::NotFound)
}

/// Reports whether a program of this user's can make something in the folder.
/// The owner counts as one who can, since they can give themselves the right.
fn can_be_changed(folder: &[u8]) -> bool {
    let path = as_path(folder);
    let is_read_only =
        statvfs(path).is_ok_and(|about| about.f_flag.contains(StatVfsMountFlags::RDONLY));
    !is_read_only && (is_own(folder) || access(path, Access::WRITE_OK).is_ok())
}

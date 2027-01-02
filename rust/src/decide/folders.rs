//! Settles which missing folders and files are made, and which lines are skipped and for what reason.

use std::{mem, ptr};

use super::levels::{Decisions, Level, full_path, strongest};
use super::lines::{CoveringLine, Gathered, MissingFolder, Source, text};
use super::making::{Refused, refuse_at};
use super::put_in::made_by;
use crate::finished::{FileToMake, Folder, Kind, List, Skipped};
use crate::list::is_covered;
use crate::policy::{Key, PathLine};

impl<'a> Gathered<'a> {
    /// Records that a line, or a name in one, opens and closes nothing.
    pub fn skip(
        &mut self,
        from: &Source,
        key: &str,
        line_text: &[u8],
        reason: &(impl AsRef<[u8]> + ?Sized),
    ) {
        self.skipped.push(Skipped {
            position: from.written_position(),
            in_policy: from.in_policy,
            key: text(key.as_bytes()),
            text: text(line_text),
            reason: text(reason.as_ref()),
        });
    }

    /// Takes back that the line opens and closes nothing.
    pub fn take_back_skip(&mut self, line: &PathLine, from: &Source) {
        let position = from.written_position();
        let position = position.as_ref().map(|at| (&at.file, at.line));
        self.skipped.retain(|skipped| {
            skipped.key.as_bytes() != line.key.word().as_bytes()
                || skipped.text.as_bytes() != line.text.as_bytes()
                || skipped.position.as_ref().map(|at| (&at.file, at.line)) != position
        });
    }

    /// Adds the rules for the missing paths that come into being when the folders and files to make are made.
    /// It skips the lines that are left without a use.
    pub fn settle_held_lines(&mut self) {
        // The lines stay held, since a missing path of one can lead to a login file.
        let all_held = mem::take(&mut self.held);
        for held in &all_held {
            let mut is_used = held.is_used;
            for hit in &held.missing {
                if !self.is_to_be_made(&hit.path) && !self.files_to_make.contains_key(&hit.path) {
                    continue;
                }
                let rule = self.rule_for(held.line, &held.from, hit);
                if held.line.key != Key::Exclude {
                    self.add_links(&hit.links, &held.from);
                    self.add_covered_path(held.line, &held.from, hit.path.clone());
                }
                self.add_rule(hit.path.clone(), rule);
                is_used = true;
            }
            if !is_used {
                let reason = "nothing that the line can cover exists";
                self.skip(
                    &held.from,
                    held.line.key.word(),
                    held.line.text.as_bytes(),
                    reason,
                );
            }
        }
        self.held = all_held;
    }

    /// Adds the looked-up path to what the line covers.
    fn add_covered_path(&mut self, line: &'a PathLine, from: &Source, path: Vec<u8>) {
        // Each line has one record, since the paths of a line are judged together.
        let mut covering = self.covering.iter_mut();
        match covering.find(|covering| ptr::eq(covering.line, line)) {
            Some(covering) => covering.paths.push(path),
            None => self.covering.push(CoveringLine {
                line,
                from: from.clone(),
                paths: vec![path],
            }),
        }
    }

    /// Records that the folder at the path must be made before the tent is.
    pub fn make_folder(&mut self, path: &[u8], from: &Source) {
        let is_known = |folder: &Folder| folder.path.as_bytes() == path;
        if !self.folders_to_make.iter().any(is_known) {
            self.folders_to_make.push(Folder {
                path: full_path(path),
                decider: from.written_position(),
            });
        }
    }

    /// Returns the files that must be made before the tent is, sorted by path.
    /// It refuses one where a folder is made, or in whose place a folder would lie. Every folder to make must be known.
    pub fn settled_files_to_make(&self) -> Result<Vec<FileToMake>, Refused> {
        let files = self.files_to_make.iter().map(|(path, from)| {
            let mut folders = self.folders_to_make.iter();
            if let Some(made) = folders.find(|made| is_covered(made.path.as_bytes(), path)) {
                let opener = made_by(made.decider.as_ref());
                let reason: [&[u8]; 5] = [
                    &opener,
                    b" makes a folder at ",
                    made.path.as_bytes(),
                    b", so no file can be made at ",
                    path,
                ];
                return Err(refuse_at(from, reason.concat()));
            }
            Ok(FileToMake {
                path: full_path(path),
                decider: from.written_position(),
            })
        });
        files.collect()
    }

    /// Reports whether the path comes into being as a folder when the folders to make are made.
    pub fn is_to_be_made(&self, path: &[u8]) -> bool {
        self.folders_to_make
            .iter()
            .any(|folder| is_covered(folder.path.as_bytes(), path))
    }

    /// Closes the missing folders under `exclude` that must be made, and skips the others, which stay recorded.
    /// One must be made when `decided` opens the folder around it for writing.
    /// Nothing is said of the others that a `*` led to when the line covers something else.
    pub fn settle_missing_folders(&mut self, decided: &Decisions) {
        let is_to_make = |folder: &MissingFolder| {
            let around = decided.nearest(&folder.path);
            around.is_some_and(|around| around.kind == Kind::Write)
        };
        let folders = mem::take(&mut self.missing_folders);
        let made = folders.iter().filter(|folder| is_to_make(folder));
        let covering = self.covering.iter().map(|covering| covering.line);
        let used: Vec<&PathLine> = made.map(|folder| folder.line).chain(covering).collect();
        for folder in folders {
            if !is_to_make(&folder) {
                if folder.rule.is_starred && used.iter().any(|line| ptr::eq(*line, folder.line)) {
                    self.missing_folders.push(folder);
                    continue;
                }
                let reason = [folder.path.as_slice(), b" does not exist"].concat();
                let line_text = folder.line.text.as_bytes();
                self.skip(
                    &folder.rule.from,
                    folder.line.key.word(),
                    line_text,
                    &reason,
                );
                self.missing_folders.push(folder);
                continue;
            }
            self.make_folder(&folder.path, &folder.rule.from);
            self.add_rule(folder.path, folder.rule);
        }
    }

    /// Records the lines under `sockets` that a lock leaves with no socket to open.
    /// The places of the list must be set. A rule that a `*` matched is not recorded.
    pub fn skip_sockets_of_locked_folders(&mut self, list: &List) {
        let mut silent = Vec::new();
        for (path, rules) in &self.rules {
            let is_locked = strongest(rules).is_some_and(|rule| rule.level == Level::Locked);
            if !is_locked || list.opens_sockets(path) {
                continue;
            }
            let lines = rules
                .iter()
                .filter(|rule| rule.level == Level::Sockets && !rule.is_starred);
            silent.extend(lines.map(|rule| (rule.from.clone(), path.clone())));
        }
        for (from, path) in silent {
            let reason = "tenter locks this folder, so the line opens no socket in it";
            self.skip(&from, "sockets", &path, reason);
        }
    }
}

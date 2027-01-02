//! Weighs the rules against each other: the most precise wins, and of equally precise ones the strictest.

use std::collections::BTreeMap;
use std::fs;
use std::io::ErrorKind;

use super::lines::{Gathered, Rule, Source};
use super::look_up::{as_path, explain, parent};
use super::making::Refused;
use crate::finished::{Kind, Place};
use crate::list::{FullPath, is_covered};

/// What a rule does with its path. Of two rules for one path, the one with the highest level wins.
#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum Level {
    /// Opens a path for reading only when nothing around it does so already.
    ReadUnlessOpen,
    /// Opens a path for writing that is not searched for protected names. `Write` wins over it, and searches.
    Cache,
    Write,
    Read,
    /// Wins over `Read`, which says nothing about sockets.
    Sockets,
    Locked,
    Closed,
    /// A ready-made file, which takes the place of whatever another line says.
    PutIn,
}

impl Level {
    /// Reports whether a rule of the level opens its path for writing.
    pub fn opens_for_writing(self) -> bool {
        matches!(self, Self::Cache | Self::Write)
    }
}

/// What the rules for one path come to.
pub struct Decision {
    pub path: Vec<u8>,
    pub kind: Kind,
    pub from: Source,
    /// Whether what lies around the path already gives the same.
    pub is_redundant: bool,
}

/// The decision for each path that has one.
pub struct Decisions(BTreeMap<Vec<u8>, Decision>);

impl Decisions {
    /// Returns every path that has a decision, with that decision, sorted by path.
    pub fn iter(&self) -> impl Iterator<Item = (&[u8], &Decision)> {
        self.0
            .iter()
            .map(|(path, decision)| (path.as_slice(), decision))
    }

    /// Returns the decision for the path itself, when it has one.
    pub fn of(&self, path: &[u8]) -> Option<&Decision> {
        self.0.get(path)
    }

    /// Returns the decision for the path, or else for the nearest folder around it.
    pub fn nearest(&self, mut path: &[u8]) -> Option<&Decision> {
        loop {
            if let Some(decision) = self.0.get(path) {
                return Some(decision);
            }
            if path == b"/" {
                return None;
            }
            path = parent(path);
        }
    }

    /// Returns the line of the policy that opens the path for writing, when one does.
    pub fn policy_write_around<'a>(&'a self, mut path: &'a [u8]) -> Option<&'a Source> {
        loop {
            let around = self
                .nearest(path)
                .filter(|around| around.kind == Kind::Write)?;
            if around.from.in_policy {
                return Some(&around.from);
            }
            if around.path == b"/" {
                return None;
            }
            path = parent(&around.path);
        }
    }
}

/// Returns the rule with the highest level, and of several the first one.
pub fn strongest(rules: &[Rule]) -> Option<&Rule> {
    rules.iter().rev().max_by_key(|rule| rule.level)
}

impl Gathered<'_> {
    /// Returns the line whose rule wins for the path, or else for the nearest folder around it that a line decides for.
    pub fn line_around(&self, mut path: &[u8]) -> Option<&Source> {
        loop {
            let wins = self.rules.get(path).and_then(|rules| strongest(rules));
            if let Some(rule) = wins.filter(|rule| rule.from.position.is_some()) {
                return Some(&rule.from);
            }
            if path == b"/" {
                return None;
            }
            path = parent(path);
        }
    }

    /// Weighs the rules for every path.
    pub fn decide(&self) -> Result<Decisions, Refused> {
        self.weigh(&self.rules)
    }

    /// Weighs the rules for every path as they hold for the tents of the camp together,
    /// when each of them can change only the worktree that it is started in.
    /// Another tent can be started in any folder that the camp covers,
    /// so what the lines open there for reading alone counts as open for writing.
    /// There is nothing when the same folders are open for writing in every tent.
    pub fn decide_for_all_tents(&self) -> Result<Option<Decisions>, Refused> {
        let mut written = self.input.sources.policy.lines.write.iter();
        let Some(line) = written.find(|line| line.starts_in_worktree()) else {
            return Ok(None);
        };
        let from = Source {
            position: Some(line.position.clone()),
            in_policy: true,
        };
        let covered = self.input.project_folder.as_bytes();
        let mut all = self.rules.clone();
        let inside = all.iter_mut().filter(|(path, _)| is_covered(path, covered));
        for rule in inside.flat_map(|(_, rules)| rules) {
            if matches!(rule.level, Level::ReadUnlessOpen | Level::Read) {
                *rule = Rule::new(Level::Write, from.clone());
            }
        }
        let around = all.entry(covered.to_vec()).or_default();
        around.push(Rule::new(Level::Write, from));
        self.weigh(&all).map(Some)
    }

    /// Weighs the rules given for every path.
    fn weigh(&self, rules: &BTreeMap<Vec<u8>, Vec<Rule>>) -> Result<Decisions, Refused> {
        let mut decided = Decisions(BTreeMap::new());
        // A folder sorts before what lies in it, so what lies around a path is decided before the path.
        for (path, rules) in rules {
            let Some(wins) = strongest(rules) else {
                continue;
            };
            let around = decided.nearest(path).map(|around| around.kind);
            let is_readable = around.is_some_and(Kind::is_readable);
            let is_writable = around == Some(Kind::Write);
            let (kind, is_redundant) = match wins.level {
                Level::ReadUnlessOpen if is_readable => continue,
                Level::ReadUnlessOpen => (Kind::Read, false),
                Level::Cache | Level::Write => (Kind::Write, is_writable),
                Level::Read => (Kind::Read, is_readable && !is_writable),
                Level::Sockets => (Kind::Sockets, around == Some(Kind::Sockets)),
                Level::Locked => (Kind::Locked, is_readable && !is_writable),
                Level::Closed if self.files_to_make.contains_key(path) => {
                    (Kind::ClosedFile, !is_readable)
                }
                Level::Closed => (closed_kind(path)?, !is_readable),
                Level::PutIn => (Kind::PutIn, false),
            };
            let decision = Decision {
                path: path.clone(),
                kind,
                from: wins.from.clone(),
                is_redundant,
            };
            decided.0.insert(path.clone(), decision);
        }
        Ok(decided)
    }

    /// Returns the places that make a difference in `decided`, with the links that lead to them, sorted by path.
    pub fn places(&self, decided: &Decisions) -> Vec<Place> {
        let mut places: BTreeMap<&[u8], Place> = BTreeMap::new();
        for decision in decided.0.values().filter(|decision| !decision.is_redundant) {
            let mut place = place(&decision.path, decision.kind, &decision.from, None);
            if decision.kind == Kind::PutIn {
                place.content = self.put_in.get(&decision.path).cloned().map(Into::into);
            }
            places.insert(&decision.path, place);
        }
        for (path, (from, target)) in &self.links {
            let around = decided.nearest(path);
            if !around.is_some_and(|around| around.kind.is_readable()) {
                places.insert(path, place(path, Kind::Link, from, Some(target)));
            }
        }
        places.into_values().collect()
    }
}

/// Returns the place as a finished list holds it.
fn place(path: &[u8], kind: Kind, from: &Source, target: Option<&[u8]>) -> Place {
    Place {
        path: full_path(path),
        kind,
        decider: from.written_position(),
        target: target.map(super::lines::text),
        content: None,
    }
}

/// Returns a looked-up path in the form that a finished list holds it in.
pub fn full_path(path: &[u8]) -> FullPath {
    FullPath::new(path.to_vec()).expect("a looked-up path is full and holds no zero byte")
}

/// Returns the kind of a closed path. A missing one is to be made as a folder.
fn closed_kind(path: &[u8]) -> Result<Kind, Refused> {
    match fs::symlink_metadata(as_path(path)) {
        Ok(about) if about.is_dir() => Ok(Kind::ClosedFolder),
        Ok(_) => Ok(Kind::ClosedFile),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(Kind::ClosedFolder),
        Err(error) => {
            let start = b"tenter cannot look at what it is to close: ";
            let reason = [start, explain(&error, path).as_slice()].concat();
            Err(Refused::without_line(&reason))
        }
    }
}

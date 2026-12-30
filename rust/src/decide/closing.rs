//! Tells what the lines of a policy close or hold to reading, as far as a finished list does not say it:
//! what `exclude` and tenter's own rules close where nothing around it is open, and which paths a line under write
//! cannot open for writing.

use std::collections::{BTreeMap, BTreeSet};

use super::levels::{Level, strongest};
use super::lines::{Gathered, matches};
use super::look_up::{name_of, parent};
use crate::policy::Key;

/// What a policy with its packs closes, and what it holds to reading.
/// A finished list names only what is closed in an open folder.
#[derive(Default)]
pub struct Closing {
    /// Each looked-up path that has a rule, and whether the rule closes it.
    /// A missing path under `exclude` is closed also before something makes it.
    ruled: BTreeMap<Vec<u8>, bool>,
    /// The bare names under `exclude`, which can hold a `*`.
    names: Vec<Vec<u8>>,
    /// The looked-up paths whose own rule wins over an equally precise one under write and gives no writing.
    read_only: BTreeSet<Vec<u8>>,
}

impl Closing {
    /// Reports whether the looked-up path itself, not only a folder around it, has a rule that lets it be read
    /// and wins over a line under write. A missing path counts when its line would hold once something made it.
    pub fn holds_to_reading(&self, path: &[u8]) -> bool {
        self.read_only.contains(path)
    }

    /// Reports whether the looked-up path is closed, or lies in a closed folder with nothing opened on the way.
    pub fn closes(&self, mut path: &[u8]) -> bool {
        loop {
            let name = name_of(path);
            if self.names.iter().any(|pattern| matches(pattern, name)) {
                return true;
            }
            if let Some(&is_closed) = self.ruled.get(path) {
                return is_closed;
            }
            if path == b"/" {
                return false;
            }
            path = parent(path);
        }
    }
}

impl Gathered<'_> {
    /// Returns what the rules close and hold to reading. Every rule must be gathered.
    pub fn closing(&self) -> Closing {
        let ruled = self.rules.iter().filter_map(|(path, rules)| {
            let wins = strongest(rules)?;
            Some((path.clone(), wins.level == Level::Closed))
        });
        let names = self.search.names.iter();
        let closed = names.filter(|bare| bare.level == Level::Closed);
        let read_only = self.rules.iter().filter(|(_, rules)| {
            let level = strongest(rules).map(|wins| wins.level);
            matches!(level, Some(Level::Read | Level::Sockets | Level::Locked))
        });
        // A missing path under read or sockets has no rule until a line under write makes it.
        let held = self.held.iter();
        let held = held.filter(|held| matches!(held.line.key, Key::Read | Key::Sockets));
        let missing = held.flat_map(|held| &held.missing).map(|hit| &hit.path);
        // Nor has a missing path under exclude, which is closed once it is there.
        let held = self.held.iter();
        let held = held.filter(|held| held.line.key == Key::Exclude);
        let held = held.flat_map(|held| &held.missing).map(|hit| &hit.path);
        let folders = self.missing_folders.iter().map(|folder| &folder.path);
        let closed_later = held.chain(folders).map(|path| (path.clone(), true));
        Closing {
            ruled: ruled.chain(closed_later).collect(),
            names: closed.map(|bare| bare.pattern.clone()).collect(),
            read_only: read_only
                .map(|(path, _)| path)
                .chain(missing)
                .cloned()
                .collect(),
        }
    }
}

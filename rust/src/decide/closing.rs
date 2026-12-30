//! Tells what the lines under `exclude` and tenter's own rules close, also where nothing around it is open.

use std::collections::BTreeMap;

use super::levels::{Level, strongest};
use super::lines::{Gathered, matches};
use super::look_up::{name_of, parent};

/// What a policy with its packs closes. A finished list names only what it closes in an open folder.
#[derive(Default)]
pub struct Closing {
    /// Each looked-up path that has a rule, and whether the rule closes it.
    ruled: BTreeMap<Vec<u8>, bool>,
    /// The bare names under `exclude`, which can hold a `*`.
    names: Vec<Vec<u8>>,
}

impl Closing {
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
    /// Returns what the rules close. Every rule must be gathered.
    pub fn closing(&self) -> Closing {
        let ruled = self.rules.iter().filter_map(|(path, rules)| {
            let wins = strongest(rules)?;
            Some((path.clone(), wins.level == Level::Closed))
        });
        let names = self.search.names.iter();
        let closed = names.filter(|bare| bare.level == Level::Closed);
        Closing {
            ruled: ruled.collect(),
            names: closed.map(|bare| bare.pattern.clone()).collect(),
        }
    }
}

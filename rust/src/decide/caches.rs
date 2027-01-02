//! Tells which folders are caches, which are not searched for the names that are locked or closed wherever they lie,
//! and what lies in them and is searched all the same.

use std::collections::BTreeSet;

use super::levels::{Decisions, Level, full_path, strongest};
use super::lines::{Gathered, RECORDS_NAME, Rule};
use super::look_up::{is_folder, join, parent};
use crate::finished::{Kind, List};

impl Gathered<'_> {
    /// Reports whether a line under `cache` or `lock-files` decides what the path is.
    pub fn is_cache(&self, path: &[u8]) -> bool {
        let wins = self.rules.get(path).and_then(|rules| strongest(rules));
        wins.is_some_and(|rule| rule.level == Level::Cache)
    }

    /// Closes the camp's own `.tenter` when it lies in a cache, where no search finds it.
    pub fn close_records_in_cache(&mut self) {
        let records = join(parent(self.input.tenter_folder.as_bytes()), RECORDS_NAME);
        if is_folder(&records) && self.lies_in(&records, &self.unsearched_caches()) {
            self.add_rule(records, Rule::of_tenter(Level::Closed, false));
        }
    }

    /// Fills in the caches of the list that are not searched, and what other lines open for writing in them.
    /// `widest` holds what the lines open when `--write` narrows nothing, and the rules must not be narrowed yet.
    pub fn list_caches(&self, list: &mut List, widest: &Decisions) {
        let caches = self.unsearched_caches();
        // What is a place of its own is searched as such.
        let is_no_place = |path: &[u8]| {
            let decision = widest.of(path);
            decision.is_none_or(|decision| decision.is_redundant)
        };
        let is_writable = |path: &[u8]| {
            let around = widest.nearest(path);
            around.is_some_and(|around| around.kind == Kind::Write)
        };
        list.opened_in_caches = self
            .rules
            .keys()
            .filter(|path| !caches.contains(*path) && self.opens(path).is_some())
            .filter(|path| is_no_place(path) && is_writable(path) && self.lies_in(path, &caches))
            .map(|path| full_path(path))
            .collect();
        list.caches = caches.iter().map(|path| full_path(path)).collect();
    }

    /// Returns the caches that the policy opens neither themselves nor by a folder around them.
    fn unsearched_caches(&self) -> BTreeSet<Vec<u8>> {
        self.rules
            .keys()
            .filter(|path| self.is_cache(path) && !self.is_opened_by_policy(path))
            .cloned()
            .collect()
    }

    /// Reports whether the nearest folder around the path that has a rule is one of the caches.
    fn lies_in(&self, path: &[u8], caches: &BTreeSet<Vec<u8>>) -> bool {
        let mut around = path;
        while around != b"/" {
            around = parent(around);
            if self.rules.contains_key(around) {
                return caches.contains(around);
            }
        }
        false
    }
}

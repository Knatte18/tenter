//! Holds what a command leaves out, and tells the agent about it.

use std::collections::{BTreeMap, BTreeSet};

use super::judge::decider_text;
use crate::escape;
use crate::finished::Place;

/// How many files the answer names for each reason.
const MOST_NAMED: usize = 50;

/// Why a file of another repository is left out.
pub(super) const IN_REPOSITORY: &[u8] = b"in another repository";

/// The files that a command leaves out, by the reason.
#[derive(Default)]
pub(super) struct LeftOut(BTreeMap<Vec<u8>, BTreeSet<Vec<u8>>>);

impl LeftOut {
    /// Records that the file is left out for the reason.
    pub fn add(&mut self, reason: &[u8], file: &[u8]) {
        let files = self.0.entry(reason.to_vec()).or_default();
        files.insert(file.to_vec());
    }

    /// Returns one line for each reason, which names the files and is safe to print.
    pub fn text(&self) -> Vec<u8> {
        let mut text = String::new();
        for (reason, files) in &self.0 {
            let named: Vec<String> = files
                .iter()
                .take(MOST_NAMED)
                .map(|file| escape::text(file))
                .collect();
            let rest = match files.len().checked_sub(MOST_NAMED) {
                Some(more) if more > 0 => format!(" and {more} more"),
                _ => String::new(),
            };
            text.push_str(&format!(
                "tenter: left out, {}: {}{rest}\n",
                escape::text(reason),
                named.join(", ")
            ));
        }
        text.into_bytes()
    }
}

/// Returns the reason that says which line closes what lies in the closed place.
pub(super) fn closed_by(closed: &Place) -> Vec<u8> {
    let start: &[u8] = b"closed in this tent by ";
    [start, &decider_text(closed)].concat()
}

/// Returns the reason that says where a link leads that leads out.
pub(super) fn leads_out(leads_to: &[u8]) -> Vec<u8> {
    let start: &[u8] = b"a link that leads out of this tent to ";
    [start, leads_to].concat()
}

/// Returns the reason that says that a file needs the filter with the name.
pub(super) fn needs_filter(name: &[u8]) -> Vec<u8> {
    let parts: [&[u8]; 3] = [
        b"in need of the filter ",
        name,
        b", a program that the git doorman does not start, so that someone outside must run the command",
    ];
    parts.concat()
}

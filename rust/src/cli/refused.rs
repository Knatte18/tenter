//! Does `tenter log --refused`, which prints each address that was refused once.

use std::collections::HashMap;

use super::columns::{Row, print_rows};
use super::output::tell;
use super::requests::{address_text, warn_of};
use super::{NO_VALUE, unwritten};
use crate::camp::Camp;
use crate::log::{self, Line, is_refused};
use crate::refusal::Refusal;

/// The refusals in a log.
#[derive(Default)]
struct Refusals {
    /// Each address once, in the order they were first refused, with each of its outcomes once.
    addresses: Vec<(String, Vec<String>)>,
    /// Where each address stands among those.
    places: HashMap<String, usize>,
    /// How many refusals the log has no address for.
    unnamed: u64,
}

impl Refusals {
    /// Takes in a line of the log.
    fn add(&mut self, line: Line) {
        for (outcome, count) in line.counts.iter().flatten() {
            if is_refused(outcome) {
                self.unnamed = self.unnamed.saturating_add(*count);
            }
        }
        if !is_refused(&line.outcome) {
            return;
        }
        let next = self.addresses.len();
        let place = *self.places.entry(line.address.clone()).or_insert(next);
        if place == next {
            self.addresses.push((line.address, Vec::new()));
        }
        let outcomes = &mut self.addresses[place].1;
        if !outcomes.contains(&line.outcome) {
            outcomes.push(line.outcome);
        }
    }

    /// Returns a row for each address, and a last one for the refusals without any.
    fn rows(&self) -> Vec<Row<2>> {
        let addresses = self.addresses.iter();
        let mut rows: Vec<Row<2>> = addresses
            .map(|(address, outcomes)| [address_text(address).into(), outcomes.join("; ").into()])
            .collect();
        if self.unnamed > 0 {
            let count = self.unnamed;
            let more = format!("{count} more refusals have no address in the log");
            rows.push([NO_VALUE.into(), more.into_bytes()]);
        }
        rows
    }
}

/// Prints each refused address in the log of the camp, and says so when there is none.
pub fn show(found: &Camp) -> Result<(), Refusal> {
    let mut refusals = Refusals::default();
    let mut is_whole = true;
    let read = log::read(&found.records_folder(), |line| {
        match line {
            Ok(line) => refusals.add(line),
            Err(fault) => {
                is_whole = false;
                warn_of(&fault);
            }
        }
        Ok(())
    });
    let rows = refusals.rows();
    if rows.is_empty() && is_whole {
        tell(b"nothing is logged as refused");
    }
    read.and_then(|()| print_rows(["ADDRESS", "RESULT"], &rows))
        .map_err(|error| unwritten(&error))
}

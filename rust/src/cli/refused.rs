//! Does `tenter log --refused`, which prints each address that was refused once, with the line that would open it, if any.

use std::collections::HashMap;

use super::columns::{Row, print_rows};
use super::output::tell;
use super::requests::{address_text, warn_of};
use super::{NO_VALUE, unwritten};
use crate::camp::Camp;
use crate::log::{self, Line, is_opened_by_line, is_refused};
use crate::policy::line_with;
use crate::refusal::Refusal;

/// The log cuts an address at this many signs, so one that long can be only a part of what was asked for.
const CUT_ADDRESS_LENGTH: usize = 200;

/// The refusals of one address.
struct Refused {
    address: String,
    /// Each outcome once.
    outcomes: Vec<String>,
    /// Whether a line of the policy would open the address as it was last refused.
    is_openable: bool,
}

/// The refusals in a log.
#[derive(Default)]
struct Refusals {
    /// Each address once, in the order they were first refused.
    addresses: Vec<Refused>,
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
        let is_openable = is_opened_by_line(&line.outcome);
        if place == next {
            self.addresses.push(Refused {
                address: line.address,
                outcomes: Vec::new(),
                is_openable,
            });
        }
        let refused = &mut self.addresses[place];
        // A count of repeats is written when its minute is over, so it can follow a later refusal.
        if line.count == 0 {
            refused.is_openable = is_openable;
        }
        if !refused.outcomes.contains(&line.outcome) {
            refused.outcomes.push(line.outcome);
        }
    }

    /// Returns a row for each address, and a last one for the refusals without any.
    fn rows(&self) -> Vec<Row<3>> {
        let addresses = self.addresses.iter();
        let mut rows: Vec<Row<3>> = addresses
            .map(|refused| {
                [
                    address_text(&refused.address).into(),
                    refused.outcomes.join("; ").into(),
                    opening_line(refused).into(),
                ]
            })
            .collect();
        if self.unnamed > 0 {
            let count = self.unnamed;
            let more = format!("{count} more refusals have no address in the log");
            rows.push([NO_VALUE.into(), more.into_bytes(), NO_VALUE.into()]);
        }
        rows
    }
}

/// Returns the line of the policy that would open the refused address, or the sign for none.
fn opening_line(refused: &Refused) -> String {
    let address = &refused.address;
    if address.is_empty() || address.len() >= CUT_ADDRESS_LENGTH || !refused.is_openable {
        return NO_VALUE.to_owned();
    }
    line_with("network", address)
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
    read.and_then(|()| print_rows(["ADDRESS", "RESULT", "OPENED BY"], &rows))
        .map_err(|error| unwritten(&error))
}

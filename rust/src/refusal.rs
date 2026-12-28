//! Holds the reason why a tent is not made, or why a command of git is not done in one.

use std::fmt;

/// Why a tent is not made or a command of git is not done, in words that are safe to print.
#[derive(Debug)]
pub struct Refusal {
    reason: String,
}

impl Refusal {
    /// Returns a refusal with a reason, in which text from a list or a tent must already be safe to print.
    pub fn new(reason: impl Into<String>) -> Self {
        let reason = reason.into();
        Self { reason }
    }

    /// Returns a refusal that says what failed and why.
    /// Text from a list or a tent must already be safe to print in both.
    pub fn because(what: &str, reason: impl fmt::Display) -> Self {
        Self::new(format!("{what}: {reason}"))
    }

    /// Returns the refusal of a part of the list that is right, but that this program has no code for.
    /// The part is named as in "the field `git`".
    pub fn unbuilt(part: &str) -> Self {
        Self::new(format!(
            "the list has {part}, which tenter-tent cannot make yet"
        ))
    }
}

impl fmt::Display for Refusal {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str(&self.reason)
    }
}

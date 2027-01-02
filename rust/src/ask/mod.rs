//! What an agent in a tent can ask for: one line more in the policy, which someone outside the tents approves.
//!
//! A proposal holds the line, why the agent needs it, and the folder that its tent was started in.
//! The camp daemon takes the proposals of each tent through a socket of the tent's own, checks them,
//! and keeps them in `.tenter`.
//! Whoever approves one trusts none of that, and has the same rules checked again before the policy is changed.

mod bounds;
mod change;
mod meaning;
mod records;
pub(crate) mod request;
pub(crate) mod serve;

use crate::escape::readable;
use crate::list::FullPath;
use crate::policy::{Address, line_with, read_policy};
pub use bounds::Bounds;
pub use change::{Change, NotChanged};
pub use records::Proposals;

/// The most characters of a line, and of a reason.
/// A longer one could push what is asked for off the screen of whoever approves it.
const LONGEST: usize = 200;

/// A line for the policy that adds one value to one list, with a value in a form that can be asked for.
/// Whether a camp takes it is judged apart from this.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Line {
    value: String,
    opens: Opens,
}

/// What a line opens.
#[derive(Clone, Debug, PartialEq, Eq)]
enum Opens {
    Address {
        host: String,
        port: u16,
    },
    Program,
    /// A full path, or one that starts in the home folder.
    Reading,
    /// A path as for reading.
    Writing,
}

/// A line that an agent asks for.
pub struct Proposal {
    pub line: Line,
    /// Why the agent needs the line. It is one line of characters that can be seen.
    reason: String,
    /// The folder that the agent's tent was started in.
    pub folder: FullPath,
}

impl Line {
    /// Returns the line that adds the value to the list under the key, or the reason why no agent can ask for it.
    /// The reason can hold the key and the value as they are.
    pub fn new(key: &str, value: &str) -> Result<Self, String> {
        if !matches!(key, "network" | "commands" | "read" | "write") {
            return Err(format!(
                "only an address under network, a program under commands, or a path under read or write \
                 can be asked for, and not a line under {key}"
            ));
        }
        if value.is_empty() {
            return Err(format!(
                "the value is empty: say what the line under {key} is to open"
            ));
        }
        if key == "network" && value == "all" {
            return Err(
                "no agent can ask for every address: ask for one, such as nrk.no".to_owned(),
            );
        }
        check_text("the line", &line_with(key, value))?;
        if matches!(key, "read" | "write") {
            check_path(value)?;
        }
        // A path to write is read as one to read, since the camp answers for every protected name in the same words,
        // and the rules of a policy would refuse some of them here first.
        let form_key = if key == "write" { "read" } else { key };
        let policy = format!("path: /\n{}\n", line_with(form_key, value));
        let lines = read_policy(b"", policy.as_bytes())
            .map_err(|error| String::from_utf8_lossy(&error.reason).into_owned())?
            .lines;
        let opens = match (key, lines.network.into_iter().next()) {
            ("network", Some(Address { host, port, .. })) => Opens::Address {
                host,
                port: port.get(),
            },
            ("commands", _) => Opens::Program,
            ("read", _) => Opens::Reading,
            ("write", _) => Opens::Writing,
            _ => return Err(format!("{value} is not one address")),
        };
        Ok(Self {
            value: value.to_owned(),
            opens,
        })
    }

    /// Returns the key that the line stands under.
    pub fn key(&self) -> &'static str {
        match self.opens {
            Opens::Address { .. } => "network",
            Opens::Program => "commands",
            Opens::Reading => "read",
            Opens::Writing => "write",
        }
    }

    /// Returns the value as the agent gave it.
    pub fn value(&self) -> &str {
        &self.value
    }

    /// Returns the line as a policy without the key would hold it.
    pub fn text(&self) -> String {
        line_with(self.key(), &self.value)
    }
}

impl Proposal {
    /// Returns the proposal of the line, or why the reason cannot be shown to whoever approves it.
    pub fn new(line: Line, reason: &str, folder: FullPath) -> Result<Self, String> {
        check_text("the reason", reason)?;
        if reason.trim().is_empty() {
            return Err("the reason is empty: say why the line is needed".to_owned());
        }
        Ok(Self {
            line,
            reason: reason.to_owned(),
            folder,
        })
    }

    /// Returns why the agent needs the line.
    pub fn reason(&self) -> &str {
        &self.reason
    }
}

/// Refuses a text that is too long, or that a terminal does not show as it is. `what` names it in the reason.
fn check_text(what: &str, text: &str) -> Result<(), String> {
    if text.chars().count() > LONGEST {
        return Err(format!("{what} has more than {LONGEST} characters"));
    }
    // A backslash is shown doubled, and is no sign that hides something.
    if readable(text.as_bytes()) != text.replace('\\', r"\\") || text.contains(takes_no_room) {
        return Err(format!(
            "{what} holds a line break, a control character or another sign that cannot be seen"
        ));
    }
    Ok(())
}

/// Reports whether the sign takes no visible room, though it can be a part of a text that is shown as it is.
fn takes_no_room(sign: char) -> bool {
    matches!(
        sign,
        '\u{34f}'
            | '\u{115f}'
            | '\u{1160}'
            | '\u{17b4}'
            | '\u{17b5}'
            | '\u{180b}'..='\u{180f}'
            | '\u{2800}'
            | '\u{3164}'
            | '\u{fe00}'..='\u{fe0f}'
            | '\u{ffa0}'
            | '\u{16fe4}'
            | '\u{e0100}'..='\u{e01ef}'
    )
}

/// Refuses a path that is not one full path as it stands.
fn check_path(value: &str) -> Result<(), String> {
    if value.contains('*') || value.contains("${") {
        return Err(format!(
            "{value} holds a * or a variable, and only one full path can be asked for"
        ));
    }
    if !value.starts_with(['/', '~']) {
        return Err(format!(
            "{value} is not a full path: begin it with / or with ~/ for the home folder"
        ));
    }
    Ok(())
}

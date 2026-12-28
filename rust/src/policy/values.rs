//! Reads the lines that name no path: network addresses and environment variables.

use std::num::NonZeroU16;

use super::paths::{FOLDER_AS_NAME, VARIABLE_START};
use super::yaml::{Content, Node};
use super::{LineError, Lines, Position, Reader, has_only};

/// The port of a line under `network` that names none, which is that of encrypted web pages.
const DEFAULT_PORT: NonZeroU16 = NonZeroU16::new(443).unwrap();

/// The variables that tenter gives every tent itself.
const OWN_VARIABLES: [&str; 11] = [
    "HOME",
    "USER",
    "PATH",
    "TERM",
    "LANG",
    "HTTPS_PROXY",
    "HTTP_PROXY",
    "NO_PROXY",
    "https_proxy",
    "http_proxy",
    "no_proxy",
];

/// A network address, which covers the names below it too.
#[derive(Debug, PartialEq, Eq)]
pub struct Address {
    pub position: Position,
    /// Is in small letters.
    pub host: String,
    pub port: NonZeroU16,
}

/// An environment variable let into the tent.
#[derive(Debug, PartialEq, Eq)]
pub struct Variable {
    pub position: Position,
    pub name: String,
    /// The value as written, so that a leading `~` and the folder as a name are not filled in.
    /// Without it, the variable gets the value it has outside.
    pub value: Option<String>,
}

impl Reader {
    /// Adds the addresses under `network` to the lines, or the position of the word that opens all of them.
    pub(super) fn add_network(&self, lines: &mut Lines, value: &Node) -> Result<(), LineError> {
        if value.text() == "all" {
            if self.is_pack {
                let reason = "only the policy can open every address, not a pack";
                return Err(self.refuse(value, reason));
            }
            lines.every_address = Some(self.at(value));
            return Ok(());
        }
        let Content::List(nodes) = &value.content else {
            let reason = "network takes a list of addresses, or the word all";
            return Err(self.refuse(value, reason));
        };
        for node in nodes {
            if let Content::Map(pairs) = &node.content {
                lines.entries.push(self.entry(node, pairs)?);
            } else {
                lines.network.push(self.address("network", node)?);
            }
        }
        Ok(())
    }

    /// Returns the address that the node holds under `key`, on the default port when it names none.
    pub(super) fn address(&self, key: &str, node: &Node) -> Result<Address, LineError> {
        let text = self.checked(key, node)?;
        let (host, port) = match text.split_once(':') {
            Some((host, port)) => (host, Some(port)),
            None => (text, None),
        };
        let host = host.to_lowercase();
        let labels: Vec<&str> = host.split('.').collect();
        if labels.len() < 2 || !labels.iter().all(|label| is_label(label)) {
            let reason = format!(
                "{text} is not an address with a dot in it, such as nrk.no or example.com:8443"
            );
            return Err(self.refuse(node, reason));
        }
        if labels.last().is_some_and(|last| is_number(last)) {
            let reason =
                format!("{text} ends in a number, and network takes only names, such as nrk.no");
            return Err(self.refuse(node, reason));
        }
        let port = match port {
            None => Some(DEFAULT_PORT),
            Some(port) if is_number(port) => port.parse().ok(),
            Some(_) => None,
        };
        let port = port.ok_or_else(|| {
            let reason = format!("{text} has a port that is not a number from 1 to 65535");
            self.refuse(node, reason)
        })?;
        Ok(Address {
            position: self.at(node),
            host,
            port,
        })
    }

    /// Returns the variables listed under `env`.
    pub(super) fn variables(&self, value: &Node) -> Result<Vec<Variable>, LineError> {
        let variables = self.entries("env", value)?.iter().map(|entry| {
            let (name, value) = match entry.text().split_once('=') {
                Some((name, value)) => (name, Some(value)),
                None => (entry.text(), None),
            };
            self.check_variable_name(entry, name)?;
            let text = value.unwrap_or_default();
            if text.contains(VARIABLE_START) {
                return Err(self.refuse(entry, "${env:} works only in paths"));
            }
            if text.replace(FOLDER_AS_NAME, "").contains("${") {
                let reason = format!("the value holds a ${{ that is not {FOLDER_AS_NAME}");
                return Err(self.refuse(entry, reason));
            }
            Ok(Variable {
                position: self.at(entry),
                name: name.to_owned(),
                value: value.map(str::to_owned),
            })
        });
        variables.collect()
    }

    /// Refuses a name in the node that no variable can have, or that tenter sets itself.
    pub(super) fn check_variable_name(&self, node: &Node, name: &str) -> Result<(), LineError> {
        if !is_variable_name(name) {
            let reason = format!("{name} cannot be the name of a variable");
            return Err(self.refuse(node, reason));
        }
        if OWN_VARIABLES.contains(&name) {
            return Err(self.refuse(node, format!("tenter sets {name} itself")));
        }
        Ok(())
    }
}

/// Reports whether a variable can have the name.
pub(super) fn is_variable_name(name: &str) -> bool {
    !name.is_empty()
        && !name.starts_with(|first: char| first.is_ascii_digit())
        && has_only(name, "_")
}

/// Reports whether the text, which must be in small letters, can stand between two dots in the name of a host.
fn is_label(text: &str) -> bool {
    !text.is_empty() && has_only(text, "_-") && !text.starts_with('-') && !text.ends_with('-')
}

/// Reports whether the text holds nothing but digits.
fn is_number(text: &str) -> bool {
    text.bytes().all(|byte| byte.is_ascii_digit())
}

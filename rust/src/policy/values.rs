//! Reads the lines that name no path: network addresses, environment variables and the limit on memory.

use std::num::{NonZeroU16, NonZeroU32};

use super::paths::{FOLDER_AS_NAME, VARIABLE_START};
use super::yaml::{Content, Node};
use super::{LineError, Lines, Position, Reader, has_only};

/// The key that addresses without rules stand under.
const NETWORK: &str = "network";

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

/// The most memory that each tent may use.
#[derive(Debug, PartialEq, Eq)]
pub struct Memory {
    pub position: Position,
    /// Is above zero.
    pub mebibytes: u64,
}

impl Reader {
    /// Returns the limit that the node holds under `memory`.
    pub(super) fn memory(&self, value: &Node) -> Result<Memory, LineError> {
        let text = self.checked("memory", value)?;
        let mebibytes = mebibytes_in(text).ok_or_else(|| {
            let reason = format!(
                "memory takes a whole number above 0 with the unit M or G, as in memory: 8G, and not {text}"
            );
            self.refuse(value, reason)
        })?;
        Ok(Memory {
            position: self.at(value),
            mebibytes,
        })
    }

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
            self.check_not_empty(NETWORK, value)?;
            let reason = "network takes a list of addresses, or the word all";
            return Err(self.refuse(value, reason));
        };
        for node in nodes {
            if node.text() == "all" {
                let reason = "all stands in a list: only the policy can open every address, \
                    and it does so without a list, as network: all";
                return Err(self.refuse(node, reason));
            }
            if let Content::Map(pairs) = &node.content {
                lines.entries.push(self.entry(node, pairs)?);
            } else {
                lines.network.push(self.address(NETWORK, node)?);
            }
        }
        Ok(())
    }

    /// Returns the address that the node holds under `key`, on the default port when it names none.
    pub(super) fn address(&self, key: &str, node: &Node) -> Result<Address, LineError> {
        let text = self.checked(key, node)?;
        let (host, port) = host_and_port(text)
            .ok_or_else(|| self.refuse(node, address_fault(text, key == NETWORK)))?;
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
            if name.is_empty() {
                let reason = "the name before the = is empty: write one, as in NAME=value";
                return Err(self.refuse(entry, reason));
            }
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

/// Returns how many mebibytes the text stands for, and nothing unless it is a whole number above 0 with `M` or `G`.
fn mebibytes_in(text: &str) -> Option<u64> {
    let (number, in_unit) = match text.strip_suffix('M') {
        Some(number) => (number, 1),
        None => (text.strip_suffix('G')?, 1024),
    };
    if !is_number(number) {
        return None;
    }
    let number: NonZeroU32 = number.parse().ok()?;
    Some(u64::from(number.get()) * in_unit)
}

/// Returns the name in small letters and the port of an address in the form that a policy takes,
/// and nothing for a text in another form.
fn host_and_port(text: &str) -> Option<(String, NonZeroU16)> {
    let (host, port) = match text.split_once(':') {
        Some((host, port)) => (host, Some(port)),
        None => (text, None),
    };
    let host = host.to_lowercase();
    let labels: Vec<&str> = host.split('.').collect();
    let is_name = labels.len() > 1
        && labels.iter().all(|label| is_label(label))
        && !labels.last().is_some_and(|last| is_number(last));
    let port = match port {
        None => DEFAULT_PORT,
        Some(port) if is_number(port) => port.parse().ok()?,
        Some(_) => return None,
    };
    is_name.then_some((host, port))
}

/// Returns why the text is refused as an address, and what to write in its place.
/// `covers_below` says whether an address opens the names below it too where the text stands.
fn address_fault(text: &str, covers_below: bool) -> String {
    let host = text.split_once(':').map_or(text, |(host, _)| host);
    let fault = if let Some((scheme, _)) = split_scheme(text) {
        format!("{text} holds {scheme}://, which is no part of an address")
    } else if let Some(sign) = text.chars().find(|&sign| ends_address(sign)) {
        format!("{text} holds a {sign}, and what follows the name is no part of an address")
    } else if host.contains('*') && covers_below {
        format!("{text} holds a *, and an address covers all names below it without one")
    } else if host.contains('*') {
        format!("{text} holds a *, and rules hold for one address alone")
    } else if host.ends_with('.') {
        format!("{text} has a dot at the end of the name")
    } else if let Some(sign) = host.chars().find(|sign| !sign.is_ascii()) {
        return format!(
            "{text} holds {sign}, which is not ASCII: write the name in its form with xn--"
        );
    } else if !host.contains('.')
        && text
            .split_once(':')
            .is_some_and(|(_, rest)| rest.contains('.'))
    {
        return format!(
            "{text} holds {host}: before the name, and only a port can stand after a :, as in example.com:8443"
        );
    } else if !host.contains('.') {
        return format!(
            "{text} is not an address with a dot in it, such as nrk.no or example.com:8443"
        );
    } else if !host.to_lowercase().split('.').all(is_label) {
        return format!(
            "{text} is not a name such as nrk.no: each part between the dots takes letters, digits, - and _, \
             with no - first or last"
        );
    } else if host.rsplit('.').next().is_some_and(is_number) {
        return format!("{text} ends in a number, and network takes only names, such as nrk.no");
    } else {
        return format!("{text} has a port that is not a number from 1 to 65535");
    };
    match mended_address(text, covers_below) {
        Some(address) => format!("{fault}: write {address}"),
        None => format!("{fault}: write a name such as nrk.no or example.com:8443"),
    }
}

/// Returns the scheme of a link and what follows its `://`, and nothing for a text that is no link.
/// A `://` after a `/` or a `?` belongs to what follows a name.
fn split_scheme(text: &str) -> Option<(&str, &str)> {
    text.split_once("://")
        .filter(|(scheme, _)| !scheme.contains(ends_address))
}

/// Reports whether the sign ends the name and the port in a link, so that a path or a query follows.
fn ends_address(sign: char) -> bool {
    matches!(sign, '/' | '?')
}

/// Returns the address that is meant by a link, by a name with a star before it or a dot after it,
/// or by several of these in one, when that is clear.
/// A star stands for the names below an address, so it is clear only where an address covers those.
fn mended_address(text: &str, covers_below: bool) -> Option<String> {
    let (link, default_port) = match split_scheme(text) {
        None => (text, None),
        Some((scheme, link)) => match scheme.to_lowercase().as_str() {
            "https" => (link, None),
            "http" => (link, Some("80")),
            _ => return None,
        },
    };
    let place = link.split(ends_address).next()?;
    let (host, port) = match place.split_once(':') {
        Some((host, port)) => (host, Some(port)),
        None => (place, default_port),
    };
    let host = match host.strip_prefix("*.") {
        Some(rest) if covers_below => rest,
        _ => host,
    };
    let host = host.strip_suffix('.').unwrap_or(host);
    let mended = port.map_or_else(|| host.to_owned(), |port| format!("{host}:{port}"));
    host_and_port(&mended).map(|_| mended)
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

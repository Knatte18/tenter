//! Reads the addresses with rules: which requests each lets through, and which login goes with them.

use super::keys::{ENTRY_KEYS, LOGIN_KEYS};
use super::paths::{Key, PathLine};
use super::values::Address;
use super::yaml::{Content, Node, Pair};
use super::{LineError, Reader, has_only};

/// The header that gets the key when the login names none.
const DEFAULT_KEY_HEADER: &str = "Authorization";

/// The methods that no line lets through.
/// The first opens a connection that nobody can judge, and the second sends the real key back.
const REFUSED_METHODS: [&str; 2] = ["CONNECT", "TRACE"];

/// The headers that say where a message goes, and where it ends.
const MESSAGE_HEADERS: [&str; 10] = [
    "Connection",
    "Content-Length",
    "Expect",
    "Host",
    "Keep-Alive",
    "Proxy-Connection",
    "Te",
    "Trailer",
    "Transfer-Encoding",
    "Upgrade",
];

/// An address with rules, which hold for that address and port alone, and not for the names below it.
#[derive(Debug, PartialEq, Eq)]
pub struct Entry {
    pub address: Address,
    /// The variable that gets the address that programs in the tent send their requests to.
    /// It is there exactly when `trust` is not.
    pub variable: Option<String>,
    /// The variable that gets the path of the certificates that programs in the tent trust.
    /// An entry with it has a login.
    pub trust: Option<String>,
    /// The only requests that are let through. There is at least one.
    pub allow: Vec<Request>,
    pub login: Option<Login>,
}

/// A kind of request that is let through.
#[derive(Debug, PartialEq, Eq)]
pub struct Request {
    pub method: String,
    /// Begins with a slash. A part of it that is `*` stands for any one part that is not empty.
    pub path: String,
}

/// Says which file holds a login, and where the login goes in a request.
#[derive(Debug, PartialEq, Eq)]
pub struct Login {
    pub file: PathLine,
    /// Leads to the key in the file, one name for each level.
    pub key: Vec<String>,
    /// The header that gets the key, written as in `X-Api-Key`.
    pub header: String,
    pub adds: Vec<AddedHeader>,
    /// Leads to the end of the key in the file, one name for each level.
    pub expires: Option<Vec<String>>,
    /// The command that renews the file, one text for each word. It begins with the name of a program or its full path.
    /// A login with it has `expires`.
    pub renew: Option<Vec<String>>,
}

/// A header that gets a text from the login file.
#[derive(Debug, PartialEq, Eq)]
pub struct AddedHeader {
    /// Is written as in `X-Api-Key`.
    pub name: String,
    /// Leads to the text in the file, one name for each level.
    pub field: Vec<String>,
}

impl Reader {
    /// Returns the address with rules that `pairs` hold, which are those of the node.
    pub(super) fn entry(&self, node: &Node, pairs: &[Pair]) -> Result<Entry, LineError> {
        let (mut address, mut variable, mut trust, mut login) = (None, None, None, None);
        let mut allow = Vec::new();
        for (key, value) in pairs {
            match key.text() {
                "address" => address = Some(self.address("address", value)?),
                "via" => variable = Some(self.entry_variable("via", value)?),
                "trust" => trust = Some(self.entry_variable("trust", value)?),
                "allow" => allow = self.requests(value)?,
                "login" => login = Some(self.login(value)?),
                _ => return Err(self.unknown_key(key, " in an address with rules", &ENTRY_KEYS)),
            }
        }
        let address = address.ok_or_else(|| {
            let reason =
                "an address with rules needs an address line, such as address: api.example.com";
            self.refuse(node, reason)
        })?;
        self.check_together(node, pairs, &address.host)?;
        Ok(Entry {
            address,
            variable,
            trust,
            allow,
            login,
        })
    }

    /// Refuses an entry for `host` that lacks a line, or has two that cannot stand together.
    /// `pairs` are those of the node.
    fn check_together(&self, node: &Node, pairs: &[Pair], host: &str) -> Result<(), LineError> {
        let given = |word: &str| {
            pairs
                .iter()
                .map(|(key, _)| key)
                .find(|key| key.text() == word)
        };
        let (at, reason) = match (given("via"), given("trust"), given("allow"), given("login")) {
            (Some(_), Some(trust), _, _) => (
                trust,
                "trust and via cannot stand together: choose the one that the program can use",
            ),
            (None, Some(trust), _, None) => (trust, "trust needs login beside it"),
            (_, _, None, Some(login)) | (None, None, _, Some(login)) => (
                login,
                "login needs allow beside it, and one of via and trust",
            ),
            (None, None, Some(allow), None) => {
                (allow, "allow needs via beside it, or trust and login")
            }
            (Some(via), None, None, None) => (
                via,
                "via needs allow beside it, with the requests to let through",
            ),
            (None, None, None, None) => {
                let reason =
                    format!("an address without rules is written alone, as in network: [{host}]");
                return Err(self.refuse(node, reason));
            }
            (Some(_), None, Some(_), _) | (None, Some(_), Some(_), Some(_)) => return Ok(()),
        };
        Err(self.refuse(at, reason))
    }

    /// Returns the variable that the node names under `key`.
    fn entry_variable(&self, key: &str, node: &Node) -> Result<String, LineError> {
        let name = self.checked(key, node)?;
        self.check_variable_name(node, name)?;
        Ok(name.to_owned())
    }

    /// Returns the requests listed under `allow`.
    fn requests(&self, value: &Node) -> Result<Vec<Request>, LineError> {
        let entries = self.entries("allow", value)?;
        if entries.is_empty() {
            let reason = "allow lists no request, so nothing would be let through";
            return Err(self.refuse(value, reason));
        }
        entries.iter().map(|entry| self.request(entry)).collect()
    }

    /// Returns the request that the node describes, which must be a text.
    fn request(&self, node: &Node) -> Result<Request, LineError> {
        let text = node.text();
        let (method, path) = text.split_once(' ').unwrap_or((text, ""));
        let reason = if REFUSED_METHODS.contains(&method.to_uppercase().as_str()) {
            format!("{method} is never let through")
        } else if !is_method(method) {
            format!("{text} must begin with a method in capital letters, as in POST /v1/run")
        } else if !is_request_path(path) {
            format!(
                "{text} must have a path after one space, as in GET /v1/items/*/content: \
                 a * stands for one whole part, and no %, ?, # or backslash can stand there"
            )
        } else if path.contains("//") || has_ambiguous_part(path) {
            format!(
                "{text} has a //, or a part that is . or .., or that has ., .. or nothing before a ;, \
                 and a request with such a path is never let through"
            )
        } else {
            return Ok(Request {
                method: method.to_owned(),
                path: path.to_owned(),
            });
        };
        Err(self.refuse(node, reason))
    }

    /// Returns the login that a map under `login` describes.
    fn login(&self, value: &Node) -> Result<Login, LineError> {
        let Content::Map(pairs) = &value.content else {
            self.check_not_empty("login", value)?;
            self.check_space_after_colon(value)?;
            let reason = "login takes a map, such as {file: ~/.example/login.json, key: token}";
            return Err(self.refuse(value, reason));
        };
        let (mut file, mut key, mut expires, mut renew) = (None, None, None, None);
        let mut header = DEFAULT_KEY_HEADER.to_owned();
        let mut adds = Vec::new();
        let mut adds_node = value;
        for (word, node) in pairs {
            match word.text() {
                "file" => file = Some(self.path_line(Key::File, node)?),
                "key" => key = Some(self.field("key", node)?),
                "header" => header = self.header_name("header", node)?,
                "adds" => {
                    adds = self.added_headers(node)?;
                    adds_node = node;
                }
                "expires" => expires = Some(self.field("expires", node)?),
                "renew" => renew = Some(self.command_words("renew", node)?),
                _ => return Err(self.unknown_key(word, " under login", &LOGIN_KEYS)),
            }
        }
        let (Some(file), Some(key)) = (file, key) else {
            return Err(self.refuse(value, "login needs both file and key"));
        };
        if renew.is_some() && expires.is_none() {
            let reason =
                "renew needs expires beside it, since it runs shortly before the key expires";
            return Err(self.refuse(value, reason));
        }
        if adds.iter().any(|added| added.name == header) {
            let reason = format!("adds cannot name {header}, which gets the key");
            return Err(self.refuse(adds_node, reason));
        }
        Ok(Login {
            file,
            key,
            header,
            adds,
            expires,
            renew,
        })
    }

    /// Returns the words of the command that the node holds.
    /// `key` is what the command stands under.
    pub(super) fn command_words(&self, key: &str, node: &Node) -> Result<Vec<String>, LineError> {
        let text = self.checked(key, node)?;
        let words: Vec<String> = text.split_whitespace().map(str::to_owned).collect();
        let Some(program) = words.first() else {
            let reason = format!("{key} needs a command, such as example start");
            return Err(self.refuse(node, reason));
        };
        if program.contains('/') && !program.starts_with('/') {
            let reason = format!(
                "{key} begins with the name of a program or its full path, and not with {program}"
            );
            return Err(self.refuse(node, reason));
        }
        if text.contains("${") {
            let reason = format!(
                "{key} runs as it is written, without a shell, so a ${{ is never filled in"
            );
            return Err(self.refuse(node, reason));
        }
        Ok(words)
    }

    /// Returns the headers that a map under `adds` names.
    fn added_headers(&self, value: &Node) -> Result<Vec<AddedHeader>, LineError> {
        let Content::Map(pairs) = &value.content else {
            self.check_not_empty("adds", value)?;
            self.check_space_after_colon(value)?;
            let reason = "adds takes a map, such as {X-Account: tokens.account}";
            return Err(self.refuse(value, reason));
        };
        let mut added: Vec<AddedHeader> = Vec::new();
        for (key, node) in pairs {
            self.check_space_in_name(key, node)?;
            let name = self.header_name("adds", key)?;
            if added.iter().any(|earlier| earlier.name == name) {
                return Err(self.refuse(key, format!("the header {name} is given twice")));
            }
            let field = self.field("adds", node)?;
            added.push(AddedHeader { name, field });
        }
        Ok(added)
    }

    /// Returns the header that the node names under `key`, with a capital letter first in each word.
    fn header_name(&self, key: &str, node: &Node) -> Result<String, LineError> {
        let text = self.checked(key, node)?;
        let is_edge = |sign: char| sign.is_ascii_alphanumeric();
        if !has_only(text, "_-") || !text.starts_with(is_edge) || !text.ends_with(is_edge) {
            return Err(self.refuse(node, format!("{text} cannot be the name of a header")));
        }
        let words: Vec<String> = text.split('-').map(capitalized).collect();
        let name = words.join("-");
        if MESSAGE_HEADERS.contains(&name.as_str()) {
            let reason = format!(
                "{name} says where a message goes or where it ends, so no login can stand there"
            );
            return Err(self.refuse(node, reason));
        }
        Ok(name)
    }

    /// Returns the names that lead to a text in a login file, which the node holds with a dot between them.
    fn field(&self, key: &str, node: &Node) -> Result<Vec<String>, LineError> {
        let text = self.checked(key, node)?;
        let names: Vec<String> = text.split('.').map(str::to_owned).collect();
        if names.iter().any(String::is_empty) {
            let reason = format!(
                "{key} takes names with one dot between them, as in tokens.account, and not {text}"
            );
            return Err(self.refuse(node, reason));
        }
        Ok(names)
    }
}

/// Reports whether the text is words of capital letters with a `-` between them.
fn is_method(text: &str) -> bool {
    text.split('-')
        .all(|word| !word.is_empty() && word.bytes().all(|byte| byte.is_ascii_uppercase()))
}

/// Reports whether the text is a path of signs that a path is sent with as they are, with a `*` only as a whole part.
fn is_request_path(text: &str) -> bool {
    text.strip_prefix('/').is_some_and(|rest| {
        rest.split('/')
            .all(|part| part == "*" || has_only(part, "._~!$&'()+,;=:@-"))
    })
}

/// Reports whether a part of the path is `.` or `..`, or has one of these or nothing before its first `;`.
/// Some servers drop a `;` and what follows it in a part, and then take such a path for another.
fn has_ambiguous_part(path: &str) -> bool {
    path.split('/').any(|part| match part.split_once(';') {
        Some((name, _)) => matches!(name, "" | "." | ".."),
        None => matches!(part, "." | ".."),
    })
}

/// Returns the word, which must be ASCII, with a capital letter first and small ones after it.
fn capitalized(word: &str) -> String {
    let mut word = word.to_ascii_lowercase();
    if let Some(first) = word.get_mut(..1) {
        first.make_ascii_uppercase();
    }
    word
}

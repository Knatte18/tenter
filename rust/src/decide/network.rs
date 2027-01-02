//! Gathers the open addresses and the addresses with rules.

use super::levels::full_path;
use super::lines::{Gathered, text};
use super::making::{Refused, position_text};
use super::programs::PROXY_PORT;
use crate::finished::{AddedHeader, Address, Entry, List, Login, Position, Request};
use crate::list::{Text, Variable};
use crate::policy::{self, Lines};

/// An address with rules, as the lines give it.
pub struct GatheredEntry {
    pub host: String,
    pub port: u16,
    pub position: policy::Position,
    pub rules: EntryRules,
    /// The port in the tent that leads to this entry alone. An entry with `trust` has none.
    pub local_port: Option<u16>,
    /// The variables that the command which renews the login gets.
    pub renew_environment: Vec<(String, Vec<u8>)>,
}

/// What two entries for one address must not differ in.
#[derive(PartialEq, Eq)]
pub struct EntryRules {
    pub variable: Option<String>,
    pub trust: Option<String>,
    /// The path and the method of each request that is let through, sorted and each once.
    pub allow: Vec<(String, String)>,
    pub login: Option<GatheredLogin>,
}

/// A login with its file looked up.
#[derive(PartialEq, Eq)]
pub struct GatheredLogin {
    pub file: Vec<u8>,
    pub key: Vec<String>,
    pub header: String,
    /// Sorted by name.
    pub adds: Vec<(String, Vec<String>)>,
    pub expires: Option<Vec<String>>,
    pub renew: Option<Vec<String>>,
}

impl GatheredEntry {
    /// Returns the address that programs in the tent send their requests to.
    pub fn local_address(&self) -> Vec<u8> {
        let port = self.local_port.unwrap_or_default();
        format!("http://127.0.0.1:{port}").into_bytes()
    }

    /// Returns the entry as a finished list holds it.
    fn finished(&self) -> Entry {
        let word = |word: &String| text(word.as_bytes());
        let words = |words: &[String]| words.iter().map(word).collect::<Vec<Text>>();
        let login = self.rules.login.as_ref().map(|login| Login {
            file: full_path(&login.file),
            key: words(&login.key),
            header: word(&login.header),
            adds: login
                .adds
                .iter()
                .map(|(name, field)| AddedHeader {
                    name: word(name),
                    field: words(field),
                })
                .collect(),
            expires: login.expires.as_deref().map(words),
            renew: login.renew.as_deref().map(words),
            renew_environment: self
                .renew_environment
                .iter()
                .map(|(name, value)| Variable {
                    name: word(name),
                    value: text(value),
                })
                .collect(),
        });
        Entry {
            host: word(&self.host),
            port: self.port,
            decider: Some(finished_position(&self.position)),
            variable: self.rules.variable.as_ref().map(word),
            local_port: self.local_port,
            trust: self.rules.trust.as_ref().map(word),
            allow: self
                .rules
                .allow
                .iter()
                .map(|(path, method)| Request {
                    method: word(method),
                    path: word(path),
                })
                .collect(),
            login,
        }
    }
}

impl<'a> Gathered<'a> {
    /// Adds the addresses that the policy and the packs list, each once.
    /// It refuses those that say different things about one address or one variable.
    pub fn add_network(&mut self) -> Result<(), Refused> {
        let sources = self.input.sources;
        let policy = &sources.policy.lines;
        self.add_entries(policy, true)?;
        let mut open: Vec<&policy::Address> = policy.network.iter().collect();
        for pack in &sources.packs {
            self.add_entries(&pack.lines, false)?;
            open.extend(&pack.lines.network);
        }
        for line in open {
            if let Some(entry) = self.entry_for(&line.host, line.port.get()) {
                let start = format!("{} has rules (", line.host);
                let end: &[u8] = b"), and a line without rules cannot stand beside them";
                let opener = position_text(Some(&entry.position));
                let reason = [start.as_bytes(), &opener, end].concat();
                return Err(line.position.refuse(reason).into());
            }
            let is_listed = self
                .network
                .iter()
                .any(|open| open.host == line.host && open.port == line.port);
            if !is_listed {
                self.network.push(line);
            }
        }
        Ok(())
    }

    /// Adds the addresses with rules that one policy or pack lists.
    fn add_entries(&mut self, lines: &'a Lines, in_policy: bool) -> Result<(), Refused> {
        for line in &lines.entries {
            let added = self.entry_of(line, lines, in_policy)?;
            let position = &line.address.position;
            if let Some(earlier) = self.entry_for(&added.host, added.port) {
                if earlier.rules != added.rules {
                    let start = format!("{} has other rules already: ", added.host);
                    let opener = position_text(Some(&earlier.position));
                    let reason = [start.into_bytes(), opener].concat();
                    return Err(position.refuse(reason).into());
                }
                continue;
            }
            self.add_entry(added)?;
        }
        Ok(())
    }

    /// Returns the entry that a line gives, but for its port in the tent.
    fn entry_of(
        &mut self,
        line: &'a policy::Entry,
        lines: &'a Lines,
        in_policy: bool,
    ) -> Result<GatheredEntry, Refused> {
        // The order of the lines means nothing, so it makes no two entries differ.
        let mut allow: Vec<(String, String)> = line
            .allow
            .iter()
            .map(|request| (request.path.clone(), request.method.clone()))
            .collect();
        allow.sort();
        allow.dedup();
        let login = line
            .login
            .as_ref()
            .map(|login| self.login_of(line, login, in_policy))
            .transpose()?;
        let renews = login.as_ref().is_some_and(|login| login.renew.is_some());
        let renew_environment = if renews {
            self.renew_environment(lines)
        } else {
            Vec::new()
        };
        Ok(GatheredEntry {
            host: line.address.host.clone(),
            port: line.address.port.get(),
            position: line.address.position.clone(),
            rules: EntryRules {
                variable: line.variable.clone(),
                trust: line.trust.clone(),
                allow,
                login,
            },
            local_port: None,
            renew_environment,
        })
    }

    /// Returns the login of an entry, with its file looked up.
    fn login_of(
        &mut self,
        line: &policy::Entry,
        login: &'a policy::Login,
        in_policy: bool,
    ) -> Result<GatheredLogin, Refused> {
        let file = self.add_login(line, login, in_policy)?;
        let mut adds: Vec<(String, Vec<String>)> = login
            .adds
            .iter()
            .map(|header| (header.name.clone(), header.field.clone()))
            .collect();
        adds.sort();
        Ok(GatheredLogin {
            file,
            key: login.key.clone(),
            header: login.header.clone(),
            adds,
            expires: login.expires.clone(),
            renew: login.renew.clone(),
        })
    }

    /// Returns the variables that the file of an entry lets in, with their values.
    fn renew_environment(&self, lines: &Lines) -> Vec<(String, Vec<u8>)> {
        let variables = lines.env.iter();
        variables
            .filter_map(|variable| Some((variable.name.clone(), self.value_of(variable)?)))
            .collect()
    }

    /// Adds an entry for an address that has none, and gives it its port in the tent.
    fn add_entry(&mut self, mut added: GatheredEntry) -> Result<(), Refused> {
        let mut earlier_via = 0;
        for earlier in &self.entries {
            if let Some(name) = clashing_variable(&earlier.rules, &added.rules) {
                let start = format!("the variable {name} is set for {} already: ", earlier.host);
                let opener = position_text(Some(&earlier.position));
                let reason = [start.into_bytes(), opener].concat();
                return Err(added.position.refuse(reason).into());
            }
            if earlier.rules.trust.is_none() {
                earlier_via += 1;
            }
        }
        if added.rules.trust.is_none() {
            added.local_port = Some(PROXY_PORT + 1 + earlier_via);
        }
        self.entries.push(added);
        Ok(())
    }

    /// Returns the entry for the port of the host.
    fn entry_for(&self, host: &str, port: u16) -> Option<&GatheredEntry> {
        self.entries
            .iter()
            .find(|entry| entry.host == host && entry.port == port)
    }

    /// Fills in the addresses of the list, and the false key when an address has a login.
    pub fn add_addresses(&self, list: &mut List) {
        list.every_address = self.input.sources.policy.lines.every_address.is_some();
        list.network = self
            .network
            .iter()
            .map(|line| Address {
                host: text(line.host.as_bytes()),
                port: line.port.get(),
                decider: Some(finished_position(&line.position)),
            })
            .collect();
        list.entries = self.entries.iter().map(GatheredEntry::finished).collect();
        let has_login = self.entries.iter().any(|entry| entry.rules.login.is_some());
        let key = self.input.false_key;
        list.false_key = (has_login && !key.is_empty()).then(|| text(key));
    }
}

/// Returns the variable that two entries for different addresses would give different values.
/// Under `trust`, the value is the same for every address.
fn clashing_variable<'a>(earlier: &'a EntryRules, added: &EntryRules) -> Option<&'a str> {
    let variable = earlier.variable.as_deref();
    if variable.is_some()
        && (variable == added.variable.as_deref() || variable == added.trust.as_deref())
    {
        return variable;
    }
    let trust = earlier.trust.as_deref();
    trust.filter(|_| trust == added.variable.as_deref())
}

/// Returns the position as a finished list holds it.
pub fn finished_position(position: &policy::Position) -> Position {
    Position {
        file: text(&position.file),
        line: position.line as u64,
    }
}

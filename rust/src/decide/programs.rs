//! Finds the listed programs, settles the `PATH` and the variables of the tent,
//! and checks where the programs lie that tenter itself starts.

use std::env;
use std::ffi::OsStr;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::{Path, PathBuf};

use super::levels::{Decisions, Level, full_path};
use super::lines::{Gathered, Hit, Rule, Source, text};
use super::look_up::{Found, as_path, find_program, look_up, name_of, parent};
use super::making::{Refused, position_text, refuse_at};
use super::refused::refused_reason;
use crate::finished::{Kind, List, Program};
use crate::list::{Text, Variable, is_covered};
use crate::policy::{self, FOLDER_AS_NAME, Name};

/// The port of the tent's own address that leads to the proxy.
pub const PROXY_PORT: u16 = 28128;

/// The key that programs are listed under.
const COMMANDS_KEY: &str = "commands";

/// The links that every tent has, whatever the policy opens.
const SYSTEM_LINKS: [&[u8]; 4] = [b"/bin", b"/sbin", b"/lib", b"/lib64"];

/// Where the certificates that a variable under `trust` leads to lie in the tent.
const CERTIFICATES_FILE: &[u8] = b"/run/tenter/certificates.pem";

/// A listed program that is on the machine.
pub struct FoundProgram {
    from: Source,
    /// Where the name was found, before any link is followed.
    path: PathBuf,
    /// The looked-up path.
    file: Vec<u8>,
}

impl Gathered<'_> {
    /// Refuses a program of tenter's own that lies where `decided` lets an agent write,
    /// or that is found through a link there.
    pub fn check_own_programs(&self, decided: &Decisions) -> Result<(), Refused> {
        for program in self.input.own_programs {
            let found = look_up(program.as_path()).map_err(|error| {
                let error = format!(" cannot be looked up: {error}");
                Refused::without_line(&[program.as_bytes(), error.as_bytes()].concat())
            })?;
            let ways = [&found.path]
                .into_iter()
                .chain(found.links.iter().map(|link| &link.path));
            for way in ways {
                let Some(around) = decided.nearest(way).filter(|a| a.kind == Kind::Write) else {
                    continue;
                };
                let reason: [&[u8]; 5] = [
                    b"the line opens ",
                    &around.path,
                    b" for writing, and an agent could then replace ",
                    program.as_bytes(),
                    b", which tenter itself starts",
                ];
                return Err(refuse_at(&around.from, reason.concat()));
            }
        }
        Ok(())
    }

    /// Adds the listed programs. The rules of every line that names a path must be known.
    /// A script never takes the place of a listed program of the same name.
    pub fn add_commands(&mut self) -> Result<(), Refused> {
        self.sort_outside_path();
        let input = self.input;
        for name in &input.sources.policy.lines.commands {
            self.add_command(name, true)?;
        }
        for pack in &input.sources.packs {
            for name in &pack.lines.commands {
                self.add_command(name, false)?;
            }
        }
        Ok(())
    }

    /// Puts the folders of `PATH` that a line under `exclude` covers after the others.
    /// Those with scripts come last.
    fn sort_outside_path(&mut self) {
        let (mut others, mut excluded, mut with_scripts) = (Vec::new(), Vec::new(), Vec::new());
        for folder in std::mem::take(&mut self.outside_path) {
            match look_up(&folder) {
                Ok(found) if self.scripts.contains(&found.path) => with_scripts.push(folder),
                Ok(found) if self.is_excluded(&found) => excluded.push(folder),
                _ => others.push(folder),
            }
        }
        self.outside_path = [others, excluded, with_scripts].concat();
    }

    /// Reports whether a line under `exclude` closes the looked-up folder or a folder around it.
    /// The line may cover it by its path, its name or a link that leads to it.
    fn is_excluded(&self, folder: &Found) -> bool {
        let mut path = folder.path.as_slice();
        while path != b"/" {
            // A rule of tenter's own has no position.
            let is_named = self.rules.get(path).is_some_and(|rules| {
                rules
                    .iter()
                    .any(|rule| rule.level == Level::Closed && rule.from.position.is_some())
            });
            if is_named
                || self.has_closed_bare_name(name_of(path)) && self.is_opened_by_policy(path)
            {
                return true;
            }
            path = parent(path);
        }
        folder.links.iter().any(|link| {
            self.has_closed_bare_name(name_of(&link.path))
                && self.is_opened_by_policy(parent(&link.path))
                && look_up(as_path(&link.path)).is_ok_and(|target| {
                    is_covered(&folder.path, &target.path) && self.is_opened_by_policy(&target.path)
                })
        })
    }

    /// Adds the rule for a listed program, and the links that lead to it.
    fn add_command(&mut self, name: &Name, in_policy: bool) -> Result<(), Refused> {
        let from = Source {
            position: Some(name.position.clone()),
            in_policy,
        };
        if self.programs.contains_key(&name.text) {
            return Ok(());
        }
        let Some(path) = find_program(&self.outside_path, OsStr::new(&name.text)) else {
            let reason = "no folder in PATH has this program";
            self.skip(&from, COMMANDS_KEY, name.text.as_bytes(), reason);
            return Ok(());
        };
        let found = look_up(&path).map_err(|error| {
            let reason = format!("{} cannot be looked up: {error}", name.text);
            name.position.refuse(reason)
        })?;
        if let Some(refused) = self.refused_place(&found.path) {
            let reason = refused_reason(&found.path, &refused);
            return Err(name.position.refuse(reason).into());
        }
        // A program counts as opened by a pack, since a bare name reaches only what lies in the policy's folders.
        let as_pack = Source {
            position: from.position.clone(),
            in_policy: false,
        };
        let mut rule = Rule::new(Level::ReadUnlessOpen, as_pack);
        let file = found.path.clone();
        self.guard_own_names(&Hit::of(&file), &mut rule)
            .map_err(|reason| name.position.refuse(reason))?;
        self.add_rule(file.clone(), rule);
        self.add_links(&found.links, &from);
        let program = FoundProgram { from, path, file };
        self.programs.insert(name.text.clone(), program);
        Ok(())
    }

    /// Fills in the programs and the `PATH` of the tent from the places of the list.
    pub fn settle_programs(&mut self, list: &mut List) {
        let mut folders: Vec<PathBuf> = Vec::new();
        for (name, program) in std::mem::take(&mut self.programs) {
            let is_readable = list
                .decide(&program.file)
                .is_some_and(|decider| decider.kind.is_readable());
            if !is_readable {
                let reason = [program.file.as_slice(), b" is closed"].concat();
                self.skip(&program.from, COMMANDS_KEY, name.as_bytes(), &reason);
                continue;
            }
            folders.extend(program.path.parent().map(Path::to_path_buf));
            list.programs.push(Program {
                name: text(name.as_bytes()),
                path: full_path(program.path.as_os_str().as_bytes()),
            });
        }

        let (mut with_programs, mut others) = (Vec::new(), Vec::new());
        for folder in &self.outside_path {
            let Ok(found) = look_up(folder) else {
                continue;
            };
            let bytes = folder.as_os_str().as_bytes();
            if self.scripts.contains(&found.path) {
                continue;
            } else if folders.contains(folder) {
                with_programs.push(bytes);
            } else if is_in_tent(list, &found) {
                others.push(bytes);
            }
        }
        let scripts = self.scripts.iter().map(Vec::as_slice);
        for folder in with_programs.into_iter().chain(others).chain(scripts) {
            let is_listed = list.search_path.iter().any(|one| one.as_bytes() == folder);
            if !is_listed {
                list.search_path.push(full_path(folder));
            }
        }
    }

    /// Returns the variables of the tent but `PATH`.
    /// Those that the lines let in come after tenter's own, and those of the addresses with rules come last.
    pub fn environment(&self) -> Result<Vec<Variable>, Refused> {
        let proxy = format!("http://127.0.0.1:{PROXY_PORT}").into_bytes();
        let direct: &[u8] = b"localhost,127.0.0.1,::1";
        let own: [(&str, &[u8]); 9] = [
            ("HOME", self.input.home),
            ("USER", self.input.user),
            ("LANG", b"C.UTF-8"),
            ("HTTPS_PROXY", &proxy),
            ("HTTP_PROXY", &proxy),
            ("NO_PROXY", direct),
            ("https_proxy", &proxy),
            ("http_proxy", &proxy),
            ("no_proxy", direct),
        ];
        let mut variables: Vec<Variable> = own
            .into_iter()
            .map(|(name, value)| variable(name.as_bytes(), value))
            .collect();
        if let Some(terminal) = env::var_os("TERM") {
            variables.push(variable(b"TERM", &terminal.into_vec()));
        }
        self.add_line_variables(&mut variables)?;
        for entry in &self.entries {
            let added = match (&entry.rules.trust, &entry.rules.variable) {
                (Some(trust), _) => variable(trust.as_bytes(), CERTIFICATES_FILE),
                (None, name) => {
                    let name = name.as_deref().unwrap_or_default();
                    variable(name.as_bytes(), &entry.local_address())
                }
            };
            let is_listed = variables.iter().any(|one| one.as_pair() == added.as_pair());
            if !is_listed {
                variables.push(added);
            }
        }
        Ok(variables)
    }

    /// Adds the variables that the lines under `env` let in, each once.
    fn add_line_variables(&self, variables: &mut Vec<Variable>) -> Result<(), Refused> {
        let sources = self.input.sources;
        let lines = [&sources.policy.lines]
            .into_iter()
            .chain(sources.packs.iter().map(|pack| &pack.lines))
            .flat_map(|lines| &lines.env);
        let mut given: Vec<(&policy::Variable, Vec<u8>)> = Vec::new();
        for line in lines {
            let name = Some(line.name.as_str());
            let is_taken = |entry: &&super::network::GatheredEntry| {
                entry.rules.variable.as_deref() == name || entry.rules.trust.as_deref() == name
            };
            if let Some(entry) = self.entries.iter().find(is_taken) {
                let start = format!(
                    "{} gets the value that programs need for {}: ",
                    line.name, entry.host
                );
                let reason = [start.into_bytes(), position_text(Some(&entry.position))].concat();
                return Err(line.position.refuse(reason).into());
            }
            let Some(value) = self.value_of(line) else {
                continue;
            };
            match given.iter().find(|(earlier, _)| earlier.name == line.name) {
                None => {
                    variables.push(variable(line.name.as_bytes(), &value));
                    given.push((line, value));
                }
                Some((earlier, other)) if *other != value => {
                    let start = format!(
                        "{} has another value on line {} of ",
                        line.name, earlier.position.line
                    );
                    let reason = [start.as_bytes(), &earlier.position.file].concat();
                    return Err(line.position.refuse(reason).into());
                }
                Some(_) => {}
            }
        }
        Ok(())
    }

    /// Returns the value of the variable in the tent, and nothing when it is not set there.
    pub fn value_of(&self, variable: &policy::Variable) -> Option<Vec<u8>> {
        let Some(value) = &variable.value else {
            return env::var_os(&variable.name).map(OsStringExt::into_vec);
        };
        let value = super::lines::replace(
            value.as_bytes(),
            FOLDER_AS_NAME.as_bytes(),
            &self.start_name,
        );
        if value == b"~" || value.starts_with(b"~/") {
            return Some([self.input.home, &value[1..]].concat());
        }
        Some(value)
    }
}

/// Reports whether the tent of the list has the folder found, and every link that leads to it.
fn is_in_tent(list: &List, found: &Found) -> bool {
    let has_links = found
        .links
        .iter()
        .all(|link| list.has_link(&link.path) || SYSTEM_LINKS.contains(&link.path.as_slice()));
    if !found.exists || !has_links {
        return false;
    }
    let is_readable = list
        .decide(&found.path)
        .is_some_and(|decider| decider.kind.is_readable());
    is_readable || list.has_open_place_below(&found.path)
}

/// Returns a variable of the tent. Neither text can hold a zero byte.
fn variable(name: &[u8], value: &[u8]) -> Variable {
    let held = |bytes: &[u8]| {
        Text::new(bytes.to_vec()).expect("no variable and no line holds a zero byte")
    };
    Variable {
        name: held(name),
        value: held(value),
    }
}

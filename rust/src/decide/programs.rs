//! Finds the listed programs, settles the `PATH` and the variables of the tent,
//! and checks where the programs lie that tenter itself starts.

use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use super::levels::{Decisions, Level, full_path};
use super::lines::{Gathered, Hit, Rule, Source, text};
use super::look_up::{Found, as_path, explain, find_program, look_up, name_of, parent};
use super::making::{Refused, position_text, refuse_at};
use super::network::finished_position;
use super::refused::refused_reason;
use crate::finished::{Kind, List, Position, Program};
use crate::list::{CERTIFICATES_FILE, GROUPS, Text, Variable, is_covered};
use crate::policy::{self, FOLDER_AS_NAME};

/// The port of the tent's own address that leads to the proxy.
pub const PROXY_PORT: u16 = 28128;

/// The key that programs are listed under.
const COMMANDS_KEY: &str = "commands";

/// A listed program that is on the machine.
pub struct FoundProgram {
    from: Source,
    /// Where the name was found, before any link is followed.
    path: PathBuf,
    /// The looked-up path.
    file: Vec<u8>,
}

/// A value that a pack gives a variable, and that another one in the policy takes the place of.
pub struct ReplacedValue {
    /// The name of the variable.
    pub name: Text,
    /// The line of the policy with the value that holds.
    pub by: Position,
    /// The line of the pack.
    pub of_pack: Position,
}

impl Gathered<'_> {
    /// Refuses a program of tenter's own that lies where `decided` lets an agent write,
    /// or that is found through a link there.
    pub fn check_own_programs(&self, decided: &Decisions) -> Result<(), Refused> {
        let input = self.input;
        let is_limited = input.sources.policy.memory.is_some();
        let limiting = input.systemd_run.filter(|_| is_limited);
        for program in input.own_programs.iter().chain(limiting) {
            let found = look_up(program.as_path()).map_err(|error| {
                let start = b"a program that tenter itself starts cannot be looked up: ";
                let reason = explain(&error, program.as_bytes());
                Refused::without_line(&[start, reason.as_slice()].concat())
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

    /// Refuses a line by which an agent could leave the group that limits its memory, when the policy has a limit.
    pub fn check_groups(&self, decided: &Decisions) -> Result<(), Refused> {
        if self.input.sources.policy.memory.is_none() {
            return Ok(());
        }
        let groups = GROUPS.as_bytes();
        let near = |path: &&Vec<u8>| is_covered(path, groups) || is_covered(groups, path);
        for path in self.rules.keys().filter(near) {
            let Some(around) = decided.nearest(path).filter(|a| a.kind == Kind::Write) else {
                continue;
            };
            let end =
                b" for writing, and an agent could then leave the group that limits its memory";
            let reason = [b"the line opens ", around.path.as_slice(), end].concat();
            return Err(refuse_at(&around.from, reason));
        }
        Ok(())
    }

    /// Adds the listed programs. The rules of every line that names a path must be known.
    /// A script never takes the place of a listed program of the same name.
    pub fn add_commands(&mut self) -> Result<(), Refused> {
        self.sort_outside_path();
        let input = self.input;
        let of_policy = input.sources.policy.lines.commands.iter();
        let of_packs = input.sources.packs.iter();
        let of_packs = of_packs.flat_map(|pack| &pack.lines.commands);
        let names = of_policy
            .map(|name| (name, true))
            .chain(of_packs.map(|name| (name, false)));
        for (name, in_policy) in names {
            let from = Source {
                position: Some(name.position.clone()),
                in_policy,
            };
            self.add_command(&name.text, from)?;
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

    /// Adds the rule for the program with the name, which `from` lists, and the links that lead to it.
    pub fn add_command(&mut self, name: &str, from: Source) -> Result<(), Refused> {
        if self.programs.contains_key(name) {
            return Ok(());
        }
        let Some(path) = find_program(&self.outside_path, OsStr::new(name)) else {
            let reason = "no folder in PATH has this program";
            self.skip(&from, COMMANDS_KEY, name.as_bytes(), reason);
            return Ok(());
        };
        let found = look_up(&path).map_err(|error| {
            let start = format!("{name} cannot be looked up: ").into_bytes();
            let reason = explain(&error, path.as_os_str().as_bytes());
            refuse_at(&from, [start, reason].concat())
        })?;
        if let Some(refused) = self.refused_place(&found.path) {
            let reason = refused_reason(&found.path, &refused);
            return Err(refuse_at(&from, reason));
        }
        // A program counts as opened by a pack, since a bare name reaches only what lies in the policy's folders.
        let as_pack = Source {
            position: from.position.clone(),
            in_policy: false,
        };
        let mut rule = Rule::new(Level::ReadUnlessOpen, as_pack);
        let file = found.path.clone();
        self.guard_own_names(&Hit::of(&file), &mut rule)
            .map_err(|reason| refuse_at(&from, reason))?;
        self.add_rule(file.clone(), rule);
        self.add_links(&found.links, &from);
        let program = FoundProgram { from, path, file };
        self.programs.insert(name.to_owned(), program);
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
            } else if self.input.looser.is_some() && !self.is_excluded(&found)
                || is_in_tent(list, &found)
            {
                // A look in a folder that the tent lacks is how a program there is seen. The name opens nothing.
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
    /// It notes each value of a pack that one in the policy takes the place of.
    pub fn environment(&mut self) -> Result<Vec<Variable>, Refused> {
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
        if let Some(terminal) = (self.input.variable)("TERM") {
            variables.push(variable(b"TERM", &terminal));
        }
        self.add_line_variables(&mut variables)?;
        // A looser list has no address with rules.
        let is_looser = self.input.looser.is_some();
        for entry in self.entries.iter().filter(|_| !is_looser) {
            let added = match (&entry.rules.trust, &entry.rules.variable) {
                (Some(trust), _) => variable(trust.as_bytes(), CERTIFICATES_FILE.as_bytes()),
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
    /// A value in the policy wins over those in the packs, which must otherwise agree.
    fn add_line_variables(&mut self, variables: &mut Vec<Variable>) -> Result<(), Refused> {
        let sources = self.input.sources;
        let of_policy = sources.policy.lines.env.iter().map(|line| (line, true));
        let of_packs = sources.packs.iter().flat_map(|pack| &pack.lines.env);
        let lines = of_policy.chain(of_packs.map(|line| (line, false)));
        let mut given: Vec<(&policy::Variable, bool, Vec<u8>)> = Vec::new();
        for (line, in_policy) in lines {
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
            let earlier = given.iter().find(|(one, ..)| one.name == line.name);
            let Some((earlier, is_earlier_in_policy, other)) = earlier else {
                variables.push(variable(line.name.as_bytes(), &value));
                given.push((line, in_policy, value));
                continue;
            };
            if *other == value {
                continue;
            }
            if *is_earlier_in_policy && !in_policy {
                self.replaced_values.push(ReplacedValue {
                    name: text(line.name.as_bytes()),
                    by: finished_position(&earlier.position),
                    of_pack: finished_position(&line.position),
                });
                continue;
            }
            let start = format!(
                "{} has another value on line {} of ",
                line.name, earlier.position.line
            );
            let way_out: &[u8] = if in_policy {
                b""
            } else {
                b": give it one under env in the policy, which wins over both"
            };
            let reason = [start.as_bytes(), &earlier.position.file, way_out].concat();
            return Err(line.position.refuse(reason).into());
        }
        Ok(())
    }

    /// Returns the value of the variable in the tent, and nothing when it is not set there.
    pub fn value_of(&self, variable: &policy::Variable) -> Option<Vec<u8>> {
        let Some(value) = &variable.value else {
            return (self.input.variable)(&variable.name);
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
    if !found.exists || !list.has_links(found) {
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

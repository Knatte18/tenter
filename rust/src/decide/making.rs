//! Makes the finished list from what was read, step by step, or says why the lines give none.

use std::collections::BTreeMap;
use std::mem;

use super::closing::Closing;
use super::held::is_tenters_own;
use super::levels::{Decisions, Level};
use super::lines::{Gathered, Rule, Source};
use super::links_out::links_out;
use super::logins::written_logins;
use super::look_up::{as_path, explain, look_up, parent};
use super::looser::Looser;
use super::outside::outside_commands;
use super::programs::ReplacedValue;
use super::sources::Sources;
use crate::camp_path::{WrittenPosition, words_at};
use crate::doors::git_door::table;
use crate::finished::{self, Kind, List, MemoryLimit, VERSION};
use crate::list::{Bytes, FullPath, Text, is_covered};
use crate::policy::{LineError, Position};

/// The number of places from which the user is told that they make the start slower.
const MANY_PLACES: usize = 1000;

/// What a finished list is made from.
pub struct Input<'a> {
    pub sources: &'a Sources,
    /// The looked-up path of the camp's own `_tenter`.
    pub tenter_folder: &'a FullPath,
    /// The looked-up path of the folder that relative lines start in.
    pub project_folder: &'a FullPath,
    /// The looked-up path of the folder the tent is started in.
    pub start_folder: &'a FullPath,
    /// The path of tenter's folder in `/run/user/<number>`.
    pub runtime_folder: &'a FullPath,
    /// The home folder.
    pub home: &'a [u8],
    /// The name of the user.
    pub user: &'a [u8],
    /// The value of `PATH` outside.
    pub outside_path: &'a [u8],
    /// Returns the value of an environment variable outside, when it is set.
    pub variable: &'a dyn Fn(&str) -> Option<Vec<u8>>,
    /// What the tent gets in place of every real key. It is empty when no tent is made.
    pub false_key: &'a [u8],
    /// The folders given with `--write`, as full paths that may hold `.` and `..`.
    /// When there are none, nothing is narrowed.
    pub only_write: &'a [Text],
    /// The programs that tenter itself starts outside the tents.
    pub own_programs: &'a [FullPath],
    /// The program that tenter starts besides for a tent with a limit on its memory, when it was found.
    pub systemd_run: Option<&'a FullPath>,
    /// What the list opens beyond the lines, when it is to be a looser one.
    pub looser: Option<&'a Looser>,
}

/// Why the lines give no finished list.
pub struct Refused {
    /// The line that is refused, when one is to blame.
    position: Option<WrittenPosition>,
    text: Bytes,
}

impl Refused {
    /// Returns a refusal that no line is to blame for.
    pub fn without_line(text: &[u8]) -> Self {
        Self {
            position: None,
            text: text.to_vec().into(),
        }
    }

    /// Returns the refusal in words, which begin with the line that is refused when there is one.
    pub fn words(&self) -> Vec<u8> {
        words_at(self.position.as_ref(), &self.text)
    }

    /// Returns the same words, but without the line when that stands in the file,
    /// which must be named as it was read by. It is for a file that does not hold the line any longer.
    pub fn words_beside(&self, file: &[u8]) -> Vec<u8> {
        let position = self.position.as_ref();
        words_at(position.filter(|line| !line.is_in(file)), &self.text)
    }
}

impl From<LineError> for Refused {
    fn from(error: LineError) -> Self {
        Self {
            position: Some(error.position.into()),
            text: error.reason.into(),
        }
    }
}

/// A finished list, and what the lines say that the list does not hold.
pub struct Finished {
    pub list: List,
    /// What the lines close and hold to reading.
    pub closing: Closing,
    pub replaced_values: Vec<ReplacedValue>,
}

/// Returns the finished list of a tent, with what its lines say beside it.
/// It adds the path in the `_tenter` folder and the content of each ready-made file that it read to `read_files`,
/// also when the lines give no list.
pub fn make(input: &Input, read_files: &mut Vec<(Vec<u8>, Vec<u8>)>) -> Result<Finished, Refused> {
    if !input.home.starts_with(b"/") {
        let reason = [b"HOME must hold a full path, and holds ", input.home].concat();
        return Err(Refused::without_line(&reason));
    }
    let mut gathered = Gathered::new(input);
    let list = gathered.finished_list();
    read_files.append(&mut gathered.read_files);
    list.map(|list| Finished {
        list,
        closing: gathered.closing(),
        replaced_values: gathered.replaced_values,
    })
}

/// Returns a list that holds nothing but what the input gives as it is.
fn empty_list(input: &Input) -> List {
    let as_text = super::lines::text;
    List {
        version: VERSION,
        places: Vec::new(),
        skipped: Vec::new(),
        folders_to_make: Vec::new(),
        files_to_make: Vec::new(),
        repositories: Vec::new(),
        warnings: Vec::new(),
        notes: Vec::new(),
        environment: Vec::new(),
        search_path: Vec::new(),
        programs: Vec::new(),
        git_commands: Vec::new(),
        outside: outside_commands(input.sources, input.outside_path),
        start_folder: input.start_folder.clone(),
        project_folder: as_text(input.project_folder.as_bytes()),
        protected_names: Vec::new(),
        policy_folders: Vec::new(),
        caches: Vec::new(),
        opened_in_caches: Vec::new(),
        links_out: Vec::new(),
        network: Vec::new(),
        every_address: false,
        entries: Vec::new(),
        logins: written_logins(input.sources),
        false_key: None,
        home: as_text(input.home),
        outside_path: as_text(input.outside_path),
        widest: Vec::new(),
        memory: memory_limit(input.sources),
    }
}

/// Returns the limit on the memory of the tent that the policy sets, when it sets one.
fn memory_limit(sources: &Sources) -> Option<MemoryLimit> {
    let memory = sources.policy.memory.as_ref()?;
    Some(MemoryLimit {
        mebibytes: memory.mebibytes,
        decider: Some(finished::Position {
            file: super::lines::text(&memory.position.file),
            line: memory.position.line as u64,
        }),
    })
}

/// Returns the line at the position as `file:line`, or says that no line stands there.
pub fn position_text(position: Option<&Position>) -> Vec<u8> {
    match position {
        Some(position) => {
            let line = format!(":{}", position.line);
            [&position.file, line.as_bytes()].concat()
        }
        None => b"a rule of tenter's own".to_vec(),
    }
}

/// Refuses the line that the rule comes from, or gives the reason alone for a rule of tenter's own.
pub fn refuse_at(from: &Source, reason: Vec<u8>) -> Refused {
    match &from.position {
        Some(position) => position.refuse(reason).into(),
        None => Refused::without_line(&reason),
    }
}

impl Gathered<'_> {
    /// Goes through the steps that make the finished list.
    fn finished_list(&mut self) -> Result<List, Refused> {
        self.gather_rules()?;
        self.check_outside_names()?;
        let widest = self.decide()?;
        let by_all = self.decide_for_all_tents()?;
        let by_all = by_all.as_ref().unwrap_or(&widest);
        self.check_own_programs(by_all)?;
        self.check_groups(&widest)?;
        self.check_links(&widest, by_all)?;
        self.check_second_names(&widest)?;
        let mut list = empty_list(self.input);
        list.widest = self.places(&widest);
        list.widest.retain(|place| place.kind != Kind::Link);
        for place in &mut list.widest {
            // A put-in has a content in the form of a list, and here it is the empty one.
            place.content = (place.kind == Kind::PutIn).then(|| Vec::new().into());
        }
        self.add_addresses(&mut list);
        self.check_renewals(&list)?;
        self.settle_missing_folders(&widest);
        list.policy_folders = self
            .rules
            .keys()
            .filter(|path| self.opens(path) == Some(true))
            .map(|path| super::levels::full_path(path))
            .collect();
        self.list_caches(&mut list, &widest);
        // Narrowing turns a line under write into one for reading, so the names are taken before it.
        let named_for_reading = self.paths_named_for_reading();
        self.narrow(&widest)?;
        let mut narrowed = self.decide()?;
        if self.hold_missing_folders(&narrowed)? {
            narrowed = self.decide()?;
        }
        self.check_read_only_files(&narrowed, &named_for_reading)?;
        list.places = self.places(&narrowed);
        self.warn_of_many_places(list.places.len());
        self.skip_sockets_of_locked_folders(&list);
        self.list_repositories(&mut list, &narrowed, &widest);
        self.add_link_warnings(&narrowed);
        self.settle_programs(&mut list);
        if list.holds_git() && self.input.looser.is_none() {
            list.git_commands = self.git_commands();
        }
        list.environment = self.environment()?;
        self.take_logins_away(&mut list);
        let warnings = mem::take(&mut self.warnings);
        list.warnings = warnings
            .iter()
            .map(|warning| super::lines::text(warning))
            .collect();
        list.notes = mem::take(&mut self.search.notes)
            .iter()
            .map(|note| super::lines::text(note))
            .collect();
        list.protected_names = self
            .search
            .protected_names
            .iter()
            .map(|path| super::levels::full_path(path))
            .collect();
        list.links_out = links_out(&list, &self.search.links);
        list.files_to_make = self.settled_files_to_make()?;
        list.skipped = mem::take(&mut self.skipped);
        list.folders_to_make = mem::take(&mut self.folders_to_make);
        Ok(list)
    }

    /// Warns when a list with `count` places makes the start of its tent slower.
    fn warn_of_many_places(&mut self, count: usize) {
        if count >= MANY_PLACES {
            let warning = format!(
                "this tent has {count} places, and from {MANY_PLACES} on they make the start slower: \
                 --write gives fewer that are open or locked, \
                 and closing a whole folder in place of what lies in it gives fewer that are closed"
            );
            self.warn(warning.into_bytes());
        }
    }

    /// Returns the words for what the git door takes, which are those that the policy lists and no others.
    fn git_commands(&self) -> Vec<Text> {
        let listed = self.input.sources.policy.git.iter().flatten();
        let listed: Vec<&str> = listed.map(|name| name.text.as_str()).collect();
        table::in_order(&listed)
            .iter()
            .map(|word| super::lines::text(word.as_bytes()))
            .collect()
    }

    /// Leaves only the folders given with `--write` open for writing, of all that the policy opens for it
    /// in `decided`. What a pack opens for writing stays so.
    fn narrow(&mut self, decided: &Decisions) -> Result<(), Refused> {
        let only_write = self.input.only_write;
        if only_write.is_empty() {
            return Ok(());
        }
        let mut deciders: BTreeMap<Vec<u8>, Source> = BTreeMap::new();
        for folder in only_write {
            let unusable = |reason: &[u8]| {
                let parts: [&[u8]; 4] =
                    [b"--write ", folder.as_bytes(), b" cannot be used: ", reason];
                Refused::without_line(&parts.concat())
            };
            let found = look_up(as_path(folder.as_bytes()))
                .map_err(|error| unusable(&explain(&error, folder.as_bytes())))?;
            if !found.exists || is_tenters_own(&found.path) {
                return Err(unusable(b"it does not exist"));
            }
            let decider = decided
                .policy_write_around(&found.path)
                .ok_or_else(|| unusable(b"the policy does not open it for writing"))?
                .clone();
            deciders.insert(found.path, decider);
        }

        let paths: Vec<Vec<u8>> = self.rules.keys().cloned().collect();
        for path in paths {
            if deciders.keys().any(|named| is_covered(&path, named)) {
                continue;
            }
            let by_pack = self.is_opened_by_pack(decided, &path);
            let Some(rules) = self.rules.get_mut(&path) else {
                continue;
            };
            rules.retain_mut(|rule| {
                if rule.level != Level::Write || !rule.from.in_policy {
                    return true;
                }
                rule.level = Level::Read;
                !by_pack
            });
            if rules.is_empty() {
                self.rules.remove(&path);
            }
        }
        for (path, from) in deciders {
            self.add_rule(path, Rule::new(Level::Write, from));
        }
        Ok(())
    }

    /// Reports whether a pack opens for writing the path, or a folder around it that `decided` opens for writing.
    fn is_opened_by_pack<'a>(&self, decided: &'a Decisions, mut path: &'a [u8]) -> bool {
        let is_pack_write = |rule: &Rule| rule.level.opens_for_writing() && !rule.from.in_policy;
        while !self
            .rules
            .get(path)
            .is_some_and(|rules| rules.iter().any(is_pack_write))
        {
            if path == b"/" {
                return false;
            }
            let around = decided.nearest(parent(path));
            let Some(around) = around.filter(|around| around.kind == Kind::Write) else {
                return false;
            };
            path = &around.path;
        }
        true
    }
}

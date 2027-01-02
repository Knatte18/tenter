//! Turns the lines under `write`, `cache`, `lock-files`, `read`, `sockets`, `exclude` and `scripts`
//! into rules for looked-up paths.

use std::collections::BTreeMap;
use std::fs;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::FileTypeExt;
use std::path::PathBuf;

use super::held::is_tenters_own;
use super::levels::Level;
use super::logins::{LoginFile, MissingHit, StarredLine};
use super::look_up::{
    Link, as_path, explain, full_folders, is_dead_end, is_folder, is_out_of_reach, is_own, join,
    look_up, name_of, names, parent, read_folder, shut_links, with_links,
};
use super::making::{Input, Refused};
use super::network::GatheredEntry;
use super::programs::{FoundProgram, ReplacedValue};
use super::search::{BareName, Search};
use crate::finished::{self, Folder, Skipped};
use crate::list::{Text, is_covered};
use crate::policy::{
    self, Address, Environment, FOLDER_AS_NAME, Key, Lines, PathForm, PathLine, Position,
    is_protected,
};
use crate::repositories;

pub const GIT_NAME: &[u8] = b".git";
pub const TENTER_NAME: &[u8] = b"_tenter";
pub const RECORDS_NAME: &[u8] = b".tenter";

/// The reasons why a line under a list of paths is skipped.
const UNUSED_REASON: &str = "nothing that the line can cover exists";
const OUT_OF_REACH_REASON: &str = "the path lies in a folder of another user's that is closed to you, \
                                   so no program in the tent can open it either";
const SOCKET_REASON: &str =
    "it is a socket, which only a line under sockets opens, with the folder it lies in";

/// The line that a rule comes from.
#[derive(Clone)]
pub struct Source {
    /// A rule of tenter's own has none.
    pub position: Option<Position>,
    /// Whether the policy itself has the line, or tenter opens the path as if it did.
    pub in_policy: bool,
}

impl Source {
    /// Returns the position as a finished list holds it.
    pub fn written_position(&self) -> Option<finished::Position> {
        self.position.as_ref().map(|position| finished::Position {
            file: text(&position.file),
            line: position.line as u64,
        })
    }
}

/// What one line, or tenter itself, says about one path.
#[derive(Clone)]
pub struct Rule {
    pub level: Level,
    pub from: Source,
    /// Whether a `*` of the line, or its bare name, matched the path or a folder on the way to it.
    pub is_starred: bool,
    /// Whether a line under `exclude` reaches the path only through a link.
    pub is_through_link: bool,
}

impl Rule {
    /// Returns a rule of a line that no `*` matched and that leads through no link.
    pub fn new(level: Level, from: Source) -> Self {
        Self {
            level,
            from,
            is_starred: false,
            is_through_link: false,
        }
    }

    /// Returns a rule of tenter's own, which no line is to blame for.
    pub fn of_tenter(level: Level, in_policy: bool) -> Self {
        let from = Source {
            position: None,
            in_policy,
        };
        Self::new(level, from)
    }
}

/// A link that a line opens something through.
pub struct UsedLink {
    pub path: Vec<u8>,
    pub from: Source,
}

/// What a line under `exclude` does with what a link leads to.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum TargetFate {
    /// It is closed when it is open in the tent.
    Closed,
    /// It is left as it is, since it is a place of tenter's own.
    Refused,
    /// It is left as it is, since the policy itself does not open the folder it lies in.
    Outside,
    /// It is left as it is, since it cannot be looked up. The last link on the way stands for it.
    Shut,
}

/// One or more links that lead a line under `exclude` to a target.
#[derive(Clone)]
pub struct ExcludedLink<'a> {
    pub line: &'a PathLine,
    pub links: Vec<Link>,
    pub target: Vec<u8>,
    pub fate: TargetFate,
}

/// Where the names that a line under `write`, `cache` or `lock-files` writes out lead.
pub struct WrittenPath<'a> {
    pub line: &'a PathLine,
    /// Looked up. For a line with a `*` it is the folder that the names before the first `*` lead to.
    pub path: Vec<u8>,
}

/// A line under `read`, `sockets` or `exclude` with paths that are missing.
pub struct HeldLine<'a> {
    pub line: &'a PathLine,
    pub from: Source,
    /// The missing paths that the line names.
    pub missing: Vec<Hit>,
    /// Whether the line covers a path that exists or is closed by making it.
    pub is_used: bool,
}

/// A line with what it covers that is there, or that is made.
pub struct CoveringLine<'a> {
    pub line: &'a PathLine,
    pub from: Source,
    /// The looked-up paths, of which there is at least one.
    pub paths: Vec<Vec<u8>>,
}

/// A missing folder under `exclude`, which is made when it lies in a folder the agent can write in.
pub struct MissingFolder<'a> {
    pub path: Vec<u8>,
    pub line: &'a PathLine,
    pub rule: Rule,
}

/// A line under `exclude`, with one folder that it can close something in.
pub struct ClosingLine<'a> {
    pub line: &'a PathLine,
    pub from: Source,
    /// The looked-up path of the folder. A bare name has none, and closes in every folder.
    folder: Option<Vec<u8>>,
    /// The name of what the line closes there, which can hold a `*`.
    pattern: Vec<u8>,
    /// The links that lead to the folder.
    pub links: Vec<Link>,
}

impl ClosingLine<'_> {
    /// Reports whether the line would close a folder at the looked-up path. The policy itself must open what lies around it.
    pub fn closes(&self, path: &[u8]) -> bool {
        let is_there = self
            .folder
            .as_deref()
            .is_none_or(|folder| folder == parent(path));
        is_there && matches(&self.pattern, name_of(path))
    }
}

/// A path that a line covers.
#[derive(Clone)]
pub struct Hit {
    pub path: Vec<u8>,
    pub exists: bool,
    pub links: Vec<Link>,
    /// The path that the first `*` of the line matched, when it has one.
    pub starred: Option<Vec<u8>>,
    /// The path that the line led to before its last link was followed.
    named: Vec<u8>,
    /// The path as the line names it, with no link followed and each `*` filled in.
    written: Vec<u8>,
}

impl Hit {
    /// Returns a looked-up path that exists and that no line with a `*` led to.
    pub fn of(path: &[u8]) -> Self {
        Self {
            path: path.to_vec(),
            exists: true,
            links: Vec::new(),
            starred: None,
            named: path.to_vec(),
            written: path.to_vec(),
        }
    }
}

/// What a line comes to on the disk.
enum Reached {
    Path(Hit),
    /// A path that cannot be looked up beyond its links, because of the user's own rights.
    Shut {
        links: Vec<Link>,
        reason: Vec<u8>,
    },
}

/// What the lines say, gathered on the way to the finished list.
pub struct Gathered<'a> {
    pub input: &'a Input<'a>,
    pub start_name: Vec<u8>,
    /// The looked-up path of the folder that lines about the tent's own worktree start in.
    worktree: Vec<u8>,
    /// The looked-up path of tenter's folder in `/run/user/<number>`.
    pub runtime_folder: Vec<u8>,
    /// The rules for each looked-up path.
    pub rules: BTreeMap<Vec<u8>, Vec<Rule>>,
    /// The line and the target of each link that is in the tent.
    pub links: BTreeMap<Vec<u8>, (Source, Vec<u8>)>,
    pub used_links: Vec<UsedLink>,
    pub excluded_links: Vec<ExcludedLink<'a>>,
    pub written: Vec<WrittenPath<'a>>,
    pub held: Vec<HeldLine<'a>>,
    pub covering: Vec<CoveringLine<'a>>,
    pub missing_folders: Vec<MissingFolder<'a>>,
    pub folders_to_make: Vec<Folder>,
    /// The looked-up path of each missing file that is made, empty, and the first line that asks for it.
    pub files_to_make: BTreeMap<Vec<u8>, Source>,
    pub skipped: Vec<Skipped>,
    /// The folders of `PATH` outside. Once the listed programs are added, those that a line under `exclude` covers
    /// stand after the others, and those with scripts last.
    pub outside_path: Vec<PathBuf>,
    /// The looked-up paths that lines under `scripts` cover.
    pub scripts: Vec<Vec<u8>>,
    pub programs: BTreeMap<String, FoundProgram>,
    pub replaced_values: Vec<ReplacedValue>,
    /// The open addresses, each once.
    pub network: Vec<&'a Address>,
    pub entries: Vec<GatheredEntry>,
    pub logins: Vec<LoginFile<'a>>,
    pub missing_hits: Vec<MissingHit>,
    pub starred_lines: Vec<StarredLine>,
    /// What each file that is put in holds, under its looked-up path.
    pub put_in: BTreeMap<Vec<u8>, Vec<u8>>,
    /// The path in the `_tenter` folder and the content of each ready-made file that was read.
    pub read_files: Vec<(Vec<u8>, Vec<u8>)>,
    /// What the user should look at, each once.
    pub warnings: Vec<Vec<u8>>,
    /// The bare names, and what the search of the open folders finds.
    pub search: Search<'a>,
}

impl<'a> Gathered<'a> {
    /// Returns what holds nothing yet.
    pub fn new(input: &'a Input<'a>) -> Self {
        Self {
            input,
            start_name: folder_as_name(input.start_folder.as_bytes()),
            worktree: worktree_of(input),
            runtime_folder: Vec::new(),
            rules: BTreeMap::new(),
            links: BTreeMap::new(),
            used_links: Vec::new(),
            excluded_links: Vec::new(),
            written: Vec::new(),
            held: Vec::new(),
            covering: Vec::new(),
            missing_folders: Vec::new(),
            folders_to_make: Vec::new(),
            files_to_make: BTreeMap::new(),
            skipped: Vec::new(),
            outside_path: full_folders(input.outside_path),
            scripts: Vec::new(),
            programs: BTreeMap::new(),
            replaced_values: Vec::new(),
            network: Vec::new(),
            entries: Vec::new(),
            logins: Vec::new(),
            missing_hits: Vec::new(),
            starred_lines: Vec::new(),
            put_in: BTreeMap::new(),
            read_files: Vec::new(),
            warnings: Vec::new(),
            search: Search::default(),
        }
    }

    /// Adds a warning, once.
    pub fn warn(&mut self, warning: Vec<u8>) {
        if !self.warnings.contains(&warning) {
            self.warnings.push(warning);
        }
    }

    /// Adds every rule but those for the missing folders under `exclude`.
    pub fn gather_rules(&mut self) -> Result<(), Refused> {
        self.add_own_folders()?;
        self.add_network()?;
        let sources = self.input.sources;
        self.add_lines(&sources.policy.lines, true)?;
        for pack in &sources.packs {
            self.add_lines(&pack.lines, false)?;
        }
        self.settle_held_lines();
        self.add_commands()?;
        self.open_more()?;
        self.check_logins()?;
        self.check_protected_writes()?;
        // The search adds rules for repositories, so the logins are checked twice.
        self.search_open_folders()?;
        self.check_logins()?;
        self.guard_repositories()?;
        self.add_files()?;
        self.skip_unmatched_names();
        self.skip_lines_closed_by_names();
        Ok(())
    }

    /// Adds the rules for the camp's own `_tenter` and for tenter's runtime folder.
    fn add_own_folders(&mut self) -> Result<(), Refused> {
        // It counts as opened by the policy, so that a bare name under exclude can close it wherever it lies.
        let tenter_folder = self.input.tenter_folder.as_bytes().to_vec();
        self.add_rule(tenter_folder, Rule::of_tenter(Level::Locked, true));
        let folder = self.input.runtime_folder;
        let runtime = look_up(folder.as_path()).map_err(|error| {
            let start = b"tenter's own folder for the user cannot be looked up: ";
            let reason = explain(&error, folder.as_bytes());
            Refused::without_line(&[start, reason.as_slice()].concat())
        })?;
        self.runtime_folder = runtime.path.clone();
        if runtime.exists {
            self.add_rule(runtime.path, Rule::of_tenter(Level::Closed, false));
        }
        Ok(())
    }

    /// Adds the files and folders that one policy or pack opens and closes.
    fn add_lines(&mut self, lines: &'a Lines, in_policy: bool) -> Result<(), Refused> {
        let listed = [
            &lines.write,
            &lines.cache,
            &lines.lock_files,
            &lines.read,
            &lines.sockets,
            &lines.exclude,
            &lines.scripts,
        ];
        for line in listed.into_iter().flatten() {
            self.add_path_line(line, in_policy)?;
        }
        Ok(())
    }

    /// Adds a rule for a looked-up path.
    pub fn add_rule(&mut self, path: Vec<u8>, rule: Rule) {
        self.rules.entry(path).or_default().push(rule);
    }

    /// Puts the links that a line led through in the tent.
    pub fn add_links(&mut self, links: &[Link], from: &Source) {
        for link in links {
            self.used_links.push(UsedLink {
                path: link.path.clone(),
                from: from.clone(),
            });
            self.links
                .entry(link.path.clone())
                .or_insert_with(|| (from.clone(), link.target.clone()));
        }
    }

    /// Returns the path that the line names, with the home folder and the variables outside.
    fn resolve(&self, line: &PathLine) -> Result<policy::Path, Refused> {
        let environment = Environment {
            home: self.input.home,
            variable: self.input.variable,
        };
        Ok(line.resolve(&environment)?)
    }

    /// Returns the full path that a line which names one file names, with no link followed.
    pub fn file_named_by(&self, line: &PathLine) -> Result<Vec<u8>, Refused> {
        let path = self.resolve(line)?;
        let written = replace(&path.text, FOLDER_AS_NAME.as_bytes(), &self.start_name);
        Ok(match path.form {
            PathForm::Relative => join(self.input.project_folder.as_bytes(), &written),
            _ => written,
        })
    }

    /// Adds the rules of one line. A bare name is kept for the search.
    fn add_path_line(&mut self, line: &'a PathLine, in_policy: bool) -> Result<(), Refused> {
        let path = self.resolve(line)?;
        let resolved = replace(&path.text, FOLDER_AS_NAME.as_bytes(), &self.start_name);
        if line.text.contains('\0') || resolved.contains(&0) {
            return Err(refuse_lookup(line, b"it holds a zero byte"));
        }
        let from = Source {
            position: Some(line.position.clone()),
            in_policy,
        };
        if path.form == PathForm::Bare {
            self.search.names.push(BareName {
                pattern: resolved,
                only_folders: path.is_folder,
                level: level_of(line.key),
                line,
                from,
                is_matched: false,
            });
            return Ok(());
        }
        let worktree = self.worktree.clone();
        let start = match path.form {
            PathForm::Relative => self.input.project_folder.as_bytes(),
            PathForm::Worktree => &worktree,
            PathForm::Full | PathForm::Bare => b"/",
        };
        let names: Vec<&[u8]> = names(&resolved).collect();
        let top = Hit::of(start);
        let (hits, reason) = match expand(&top, &names) {
            Ok(hits) => {
                if line.key != Key::Exclude {
                    self.keep_starred_line(line, &from, start, &names)?;
                }
                let is_socket = hits.iter().any(|reached| match reached {
                    Reached::Path(hit) => is_socket_for(line, hit),
                    Reached::Shut { .. } => false,
                });
                let reason = if is_socket {
                    SOCKET_REASON
                } else {
                    UNUSED_REASON
                };
                (hits, reason)
            }
            Err(error) if is_out_of_reach(&error) && line.key == Key::Exclude => {
                (Vec::new(), OUT_OF_REACH_REASON)
            }
            Err(error) if is_dead_end(&error) && !line.key.opens_for_writing() => {
                (Vec::new(), UNUSED_REASON)
            }
            Err(error) => {
                let written = follow(start, &names);
                match shut(&error, &written) {
                    Some(reached) => (vec![reached], UNUSED_REASON),
                    None => return Err(refuse_lookup(line, &explain(&error, &written))),
                }
            }
        };
        self.add_hits(line, path.is_folder, &from, hits, reason)
    }

    /// Records a line that holds a `*`. For a line that opens for writing, the folder that the names
    /// before the first `*` lead to counts as written, whatever the `*` matches.
    fn keep_starred_line(
        &mut self,
        line: &'a PathLine,
        from: &Source,
        start: &[u8],
        names: &[&[u8]],
    ) -> Result<(), Refused> {
        let Some(first) = names.iter().position(|name| name.contains(&b'*')) else {
            return Ok(());
        };
        let fixed = follow(start, &names[..first]);
        let folder = look_up(as_path(&fixed))
            .map_err(|error| refuse_lookup(line, &explain(&error, &fixed)))?;
        self.starred_lines.push(StarredLine {
            from: from.clone(),
            folder: folder.path.clone(),
            names: names[first..].iter().map(|name| name.to_vec()).collect(),
            only_folders: opens_only_folders(line.key),
        });
        if line.key.opens_for_writing() {
            self.written.push(WrittenPath {
                line,
                path: folder.path,
            });
        }
        Ok(())
    }

    /// Adds the rules of the line for the paths it covers, and holds back those whose rule depends on folders
    /// to make. A line without a use for any path is recorded as skipped for `unused_because`.
    /// `names_folder` says whether the line ends in a slash.
    fn add_hits(
        &mut self,
        line: &'a PathLine,
        names_folder: bool,
        from: &Source,
        hits: Vec<Reached>,
        unused_because: &str,
    ) -> Result<(), Refused> {
        let mut is_used = false;
        let mut missing = Vec::new();
        let mut covered = Vec::new();
        for reached in hits {
            let hit = match reached {
                Reached::Path(hit) => hit,
                Reached::Shut { links, reason } => {
                    if line.key != Key::Exclude {
                        return Err(refuse_lookup(line, &reason));
                    }
                    self.leave_shut(line, links);
                    is_used = true;
                    continue;
                }
            };
            if let Some(refused) = self.refused_place(&hit.path) {
                // An agent can make a link, and one that leads here must not stop every later tent.
                if line.key != Key::Exclude || self.refused_place(&hit.written).is_some() {
                    let reason = super::refused::refused_reason(&hit.path, &refused);
                    return Err(line.position.refuse(reason).into());
                }
                self.excluded_links.push(ExcludedLink {
                    line,
                    links: hit.links,
                    target: hit.path,
                    fate: TargetFate::Refused,
                });
                is_used = true;
                continue;
            }
            // Whether a missing path gets a rule is known only when every folder to make is.
            let is_held = matches!(line.key, Key::Read | Key::Sockets)
                || line.key == Key::Exclude && !names_folder;
            if !hit.exists && is_held {
                missing.push(hit);
                continue;
            }
            // Whether a missing folder under exclude is made is settled later.
            let is_there = hit.exists || line.key != Key::Exclude;
            let path = hit.path.clone();
            if self.add_hit(line, names_folder, from, hit)? {
                is_used = true;
                covered.extend(is_there.then_some(path));
            }
        }
        if !covered.is_empty() {
            self.covering.push(CoveringLine {
                line,
                from: from.clone(),
                paths: covered,
            });
        }
        if !missing.is_empty() {
            self.held.push(HeldLine {
                line,
                from: from.clone(),
                missing,
                is_used,
            });
        } else if !is_used {
            self.skip(from, line.key.word(), line.text.as_bytes(), unused_because);
        }
        Ok(())
    }

    /// Adds the rule of the line for one path it covers, and reports whether the line has a use for the path.
    fn add_hit(
        &mut self,
        line: &'a PathLine,
        names_folder: bool,
        from: &Source,
        hit: Hit,
    ) -> Result<bool, Refused> {
        let mut rule = self.rule_for(line, from, &hit);
        if !hit.exists && line.key == Key::Exclude && names_folder {
            self.missing_folders.push(MissingFolder {
                path: hit.path,
                line,
                rule,
            });
            return Ok(true);
        }
        if !hit.exists && (!line.key.opens_for_writing() || hit.starred.is_some()) {
            self.missing_hits.push(MissingHit {
                path: hit.path,
                from: from.clone(),
                only_folders: opens_only_folders(line.key),
            });
            return Ok(false);
        }
        if line.key == Key::Sockets && hit.starred.is_none() && !is_folder(&hit.path) {
            let reason = b" is no folder: sockets takes the folder that the sockets lie in";
            let reason = [hit.path.as_slice(), reason].concat();
            return Err(line.position.refuse(reason).into());
        }
        if line.key == Key::LockFiles && holds_other_than_a_file(&hit.named) {
            let reason = b" is no ordinary file, and lock-files takes nothing else: remove it";
            let reason = [hit.named.as_slice(), reason].concat();
            return Err(line.position.refuse(reason).into());
        }
        if opens_only_folders(line.key) && !is_folder(&hit.path) || is_socket_for(line, &hit) {
            return Ok(false);
        }
        if line.key != Key::Exclude {
            if !self
                .guard_own_names(&hit, &mut rule)
                .map_err(|reason| line.position.refuse(reason))?
            {
                return Ok(false);
            }
            self.add_links(&hit.links, from);
        }
        if line.key == Key::Scripts && hit.path.contains(&b':') {
            let reason = b" has a : in its path, so it cannot stand in PATH";
            let reason = [hit.path.as_slice(), reason].concat();
            return Err(line.position.refuse(reason).into());
        }
        if line.key == Key::Scripts {
            self.scripts.push(hit.path.clone());
        }
        if line.key.opens_for_writing() && hit.starred.is_none() {
            self.written.push(WrittenPath {
                line,
                path: hit.path.clone(),
            });
        }
        if !hit.exists && line.key == Key::LockFiles {
            let asked = self.files_to_make.entry(hit.path.clone());
            asked.or_insert_with(|| from.clone());
        } else if !hit.exists {
            self.make_folder(&hit.path, from);
        }
        self.add_rule(hit.path, rule);
        Ok(true)
    }

    /// Returns the rule that the line gives for the path, and records the links that lead a line under `exclude` there.
    pub fn rule_for(&mut self, line: &'a PathLine, from: &Source, hit: &Hit) -> Rule {
        let is_through_link = line.key == Key::Exclude && !hit.links.is_empty();
        if is_through_link {
            self.excluded_links.push(ExcludedLink {
                line,
                links: hit.links.clone(),
                target: hit.path.clone(),
                fate: TargetFate::Closed,
            });
        }
        let level = if self.yields_to_worktree(line, hit) {
            Level::ReadUnlessOpen
        } else {
            level_of(line.key)
        };
        Rule {
            is_starred: hit.starred.is_some(),
            is_through_link,
            ..Rule::new(level, from.clone())
        }
    }

    /// Reports whether the line opens for reading the very folder that the camp covers,
    /// while the tent's own worktree is that folder and another line opens it for writing.
    /// The line then speaks of what lies around the other worktrees, and takes no writing away.
    fn yields_to_worktree(&self, line: &PathLine, hit: &Hit) -> bool {
        line.key == Key::Read
            && !line.is_in_pack
            && !line.starts_in_worktree()
            && hit.path == self.input.project_folder.as_bytes()
            && self.written.iter().any(|written| {
                written.line.starts_in_worktree()
                    && written.line.key == Key::Write
                    && written.path == hit.path
            })
    }

    /// Keeps a rule that opens a path from opening what tenter closes or locks wherever it lies.
    /// A path that a `*` matched is left out, which gives false, or locked in the rule.
    /// Any other such path gives the reason to refuse the line.
    pub fn guard_own_names(&self, hit: &Hit, rule: &mut Rule) -> Result<bool, Vec<u8>> {
        let all: Vec<&[u8]> = names(&hit.path).collect();
        if all.contains(&RECORDS_NAME) {
            if hit.starred.is_some() {
                return Ok(false);
            }
            let reason = b" lies in a .tenter, which is always closed";
            return Err([hit.path.as_slice(), reason].concat());
        }
        if !rule.level.opens_for_writing() || all.is_empty() {
            return Ok(true);
        }
        if let Some(starred) = &hit.starred {
            // A name before the first * is written out in the line, so those do not count,
            // also when a link leads elsewhere.
            let first = names(parent(starred))
                .zip(&all)
                .take_while(|(above, name)| above == *name)
                .count();
            let is_held_locked = |name: &&[u8]| {
                is_always_locked(name) || is_protected(name) && !self.is_opened(name)
            };
            if all[first..].iter().any(is_held_locked) {
                rule.level = Level::Locked;
                return Ok(true);
            }
        }
        match all.iter().find(|name| is_always_locked(name)) {
            Some(name) => {
                let reason: [&[u8]; 4] = [
                    &hit.path,
                    b" lies in a ",
                    name,
                    b", which nothing opens for writing",
                ];
                Err(reason.concat())
            }
            None => Ok(true),
        }
    }

    /// Returns the lines under `exclude` that would close a folder with one of the names, once for each folder around one.
    /// The bare names come last.
    pub fn lines_closing(&self, wanted: &[&str]) -> Result<Vec<ClosingLine<'a>>, Refused> {
        let sources = self.input.sources;
        let of_policy = sources.policy.lines.exclude.iter();
        let of_packs = sources.packs.iter().flat_map(|pack| &pack.lines.exclude);
        let lines = of_policy
            .map(|line| (line, true))
            .chain(of_packs.map(|line| (line, false)));
        let (mut by_path, mut bare) = (Vec::new(), Vec::new());
        for (line, in_policy) in lines {
            let path = self.resolve(line)?;
            let resolved = replace(&path.text, FOLDER_AS_NAME.as_bytes(), &self.start_name);
            let closing = |folder: Option<Vec<u8>>, pattern: &[u8], links: Vec<Link>| ClosingLine {
                line,
                from: Source {
                    position: Some(line.position.clone()),
                    in_policy,
                },
                folder,
                pattern: pattern.to_vec(),
                links,
            };
            let start = match path.form {
                PathForm::Bare => {
                    bare.push(closing(None, &resolved, Vec::new()));
                    continue;
                }
                PathForm::Relative => self.input.project_folder.as_bytes(),
                PathForm::Worktree => &self.worktree,
                PathForm::Full => b"/",
            };
            let names: Vec<&[u8]> = names(&resolved).collect();
            let Some((last, above)) = names.split_last() else {
                continue;
            };
            if !wanted.iter().any(|name| matches(last, name.as_bytes())) {
                continue;
            }
            // A folder that cannot be reached is no top of a checkout that the policy opens.
            let reached = expand(&Hit::of(start), above).unwrap_or_default();
            // A * that ends these names would match a link, which one with a name after it passes over.
            let ends_in_star = above.last().is_some_and(|name| name.contains(&b'*'));
            by_path.extend(reached.into_iter().filter_map(|reached| match reached {
                Reached::Path(hit) if hit.exists && !(ends_in_star && hit.path != hit.named) => {
                    Some(closing(Some(hit.path), last, hit.links))
                }
                _ => None,
            }));
        }
        by_path.append(&mut bare);
        Ok(by_path)
    }

    /// Reports whether the policy opens the protected name for writing.
    pub fn is_opened(&self, name: &[u8]) -> bool {
        self.input
            .sources
            .policy
            .lines
            .write
            .iter()
            .any(|line| line.text.trim_end_matches('/').as_bytes() == name)
    }
}

/// Returns every path that the names lead to from the folder in `start`, where a `*` stands for a part of one name.
/// Without a `*` there is always one, which may not exist. A `*` matches no link and no `.git` but as the last name.
/// A folder that tenter made to hold a protected name counts as missing.
fn expand(start: &Hit, names: &[&[u8]]) -> io::Result<Vec<Reached>> {
    let first = names.iter().position(|name| name.contains(&b'*'));
    let fixed = &names[..first.unwrap_or(names.len())];
    let named = follow(&start.path, fixed);
    let found =
        look_up(as_path(&named)).map_err(|error| with_links(error, &named, &start.links))?;
    let reached = Hit {
        exists: found.exists && !is_tenters_own(&found.path),
        path: found.path,
        links: [start.links.as_slice(), &found.links].concat(),
        starred: start.starred.clone(),
        named,
        written: follow(&start.written, fixed),
    };
    let Some(first) = first else {
        return Ok(vec![Reached::Path(reached)]);
    };
    if !reached.exists || !is_folder(&reached.path) {
        return Ok(Vec::new());
    }
    let entries = read_folder(&reached.path)
        .map_err(|error| with_links(error, &reached.path, &reached.links))?;
    let (pattern, rest) = (names[first], &names[first + 1..]);
    let mut hits = Vec::new();
    for (name, is_folder) in entries {
        if !matches(pattern, &name) || !rest.is_empty() && (!is_folder || name == GIT_NAME) {
            continue;
        }
        let path = join(&reached.path, &name);
        if is_folder && is_tenters_own(&path) {
            continue;
        }
        let next = Hit {
            starred: reached.starred.clone().or_else(|| Some(path.clone())),
            named: reached.named.clone(),
            written: join(&reached.written, &name),
            path,
            exists: true,
            links: reached.links.clone(),
        };
        match expand(&next, rest) {
            Ok(below) => hits.extend(below),
            Err(error) if is_dead_end(&error) || is_out_of_reach(&error) => {}
            Err(error)
                if error.kind() == io::ErrorKind::PermissionDenied && !is_own(&next.path) => {}
            Err(error) => {
                // The error can lie at any name up to the next `*`.
                let star = rest.iter().position(|name| name.contains(&b'*'));
                let written = follow(&next.written, &rest[..star.unwrap_or(rest.len())]);
                match shut(&error, &written) {
                    Some(shut) => hits.push(shut),
                    None => return Err(error),
                }
            }
        }
    }
    Ok(hits)
}

/// Returns the path that the names lead to from the folder, with no link followed.
fn follow(folder: &[u8], names: &[&[u8]]) -> Vec<u8> {
    names
        .iter()
        .fold(folder.to_vec(), |path, name| join(&path, name))
}

/// Returns what cannot be looked up at the path, when the error is about the user's own rights beyond links.
fn shut(error: &io::Error, path: &[u8]) -> Option<Reached> {
    shut_links(error).map(|links| Reached::Shut {
        links: links.to_vec(),
        reason: explain(error, path),
    })
}

/// Reports whether the name fits the pattern, where each `*` stands for any part of a name.
pub fn matches(pattern: &[u8], name: &[u8]) -> bool {
    let parts: Vec<&[u8]> = pattern.split(|&byte| byte == b'*').collect();
    let [first, middle @ .., last] = parts.as_slice() else {
        return pattern == name;
    };
    let Some(mut rest) = name
        .strip_prefix(*first)
        .and_then(|rest| rest.strip_suffix(*last))
    else {
        return false;
    };
    for part in middle {
        let Some(at) = find(rest, part) else {
            return false;
        };
        rest = &rest[at + part.len()..];
    }
    true
}

/// Returns where the part first stands in the text.
fn find(text: &[u8], part: &[u8]) -> Option<usize> {
    (0..=text.len()).find(|&at| text[at..].starts_with(part))
}

/// Returns the text with every `word` in it replaced.
pub fn replace(mut text: &[u8], word: &[u8], with: &[u8]) -> Vec<u8> {
    let mut replaced = Vec::new();
    while let Some(at) = find(text, word) {
        replaced.extend_from_slice(&text[..at]);
        replaced.extend_from_slice(with);
        text = &text[at + word.len()..];
    }
    replaced.extend_from_slice(text);
    replaced
}

/// Returns what a line under the key does with its path. The key must be one that lists paths.
fn level_of(key: Key) -> Level {
    match key {
        Key::Write => Level::Write,
        Key::Cache | Key::LockFiles => Level::Cache,
        Key::Read => Level::Read,
        Key::Sockets => Level::Sockets,
        Key::Scripts => Level::ReadUnlessOpen,
        Key::Exclude => Level::Closed,
        Key::Path | Key::Files | Key::File => unreachable!("such a line lists no path"),
    }
}

/// Reports whether a line under the key opens no file by itself.
fn opens_only_folders(key: Key) -> bool {
    matches!(key, Key::Scripts | Key::Sockets)
}

/// Reports whether the path is a socket itself, and the line one under `write`, `cache` or `read`, which open none.
fn is_socket_for(line: &PathLine, hit: &Hit) -> bool {
    matches!(line.key, Key::Write | Key::Cache | Key::Read)
        && hit.exists
        && fs::symlink_metadata(as_path(&hit.path)).is_ok_and(|about| about.file_type().is_socket())
}

/// Reports whether something that is no ordinary file lies at the path, such as a link, also one to a file.
fn holds_other_than_a_file(path: &[u8]) -> bool {
    fs::symlink_metadata(as_path(path)).is_ok_and(|about| !about.is_file())
}

/// Reports whether the name is one that no line opens for writing.
pub fn is_always_locked(name: &[u8]) -> bool {
    name == GIT_NAME || name == TENTER_NAME
}

/// Refuses a line whose path cannot be looked up.
fn refuse_lookup(line: &policy::PathLine, reason: &[u8]) -> Refused {
    let reason = [b"the path cannot be looked up: ", reason].concat();
    line.position.refuse(reason).into()
}

/// Returns the top folder of the repository, worktree or submodule that the tent is started in,
/// and the folder that it is started in when there is none.
/// When that folder does not lie in the one that the camp covers, it is the latter.
fn worktree_of(input: &Input) -> Vec<u8> {
    let start = input.start_folder.as_path();
    let top = repositories::around(start).and_then(|checkout| checkout.folder);
    let folder = top.as_deref().unwrap_or(start).as_os_str().as_bytes();
    let covered = input.project_folder.as_bytes();
    if is_covered(folder, covered) {
        folder.to_vec()
    } else {
        covered.to_vec()
    }
}

/// Returns the path as one name, with a `-` for each character that is not an English letter or a digit.
/// A byte that is part of no character counts as one.
fn folder_as_name(path: &[u8]) -> Vec<u8> {
    let mut name = Vec::new();
    for chunk in path.utf8_chunks() {
        for sign in chunk.valid().chars() {
            let kept = u8::try_from(sign).ok().filter(u8::is_ascii_alphanumeric);
            name.push(kept.unwrap_or(b'-'));
        }
        name.extend(chunk.invalid().iter().map(|_| b'-'));
    }
    name
}

/// Returns the bytes, which must hold no zero byte, in the form that a finished list holds a text in.
pub fn text(bytes: &[u8]) -> Text {
    Text::new(bytes.to_vec()).expect("no path and no line of paths holds a zero byte")
}

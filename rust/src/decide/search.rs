//! Goes through the open folders for the names that are locked or closed wherever they lie.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs;
use std::io;
use std::mem;

use super::held::is_tenters_own;
use super::levels::{Level, strongest};
use super::lines::{
    ExcludedLink, GIT_NAME, Gathered, RECORDS_NAME, Rule, Source, TENTER_NAME, is_always_locked,
    matches,
};
use super::links_out::LinksIn;
use super::look_up::{
    as_path, explain, is_folder, join, list_folder, name_of, names, parent, way_to_read,
};
use super::made::{is_guarded, is_out_of_reach};
use super::making::{Refused, position_text, refuse_at};
use crate::finished::Skipped;
use crate::policy::{Key, PathLine, is_protected};
use crate::repositories::Checkout;

/// The reason why a bare name is skipped.
const UNMATCHED_REASON: &str = "nothing in the folders the policy opens has this name";

/// Reports whether the line is a bare name under `exclude` that matched nothing.
pub fn is_unmatched_exclude(skipped: &Skipped) -> bool {
    // A path under exclude is skipped for another reason. The text of the line does not tell the two apart,
    // since a variable in it can hold a path.
    skipped.key.as_bytes() == Key::Exclude.word().as_bytes()
        && skipped.reason.as_bytes() == UNMATCHED_REASON.as_bytes()
}

/// A line that covers every file and folder of a name.
pub struct BareName<'a> {
    pub pattern: Vec<u8>,
    pub only_folders: bool,
    pub level: Level,
    pub line: &'a PathLine,
    pub from: Source,
    /// Whether something in the folders the policy opens has the name.
    pub is_matched: bool,
}

impl BareName<'_> {
    /// Reports whether the line is under `exclude` and covers the name.
    pub fn closes(&self, name: &[u8]) -> bool {
        self.level == Level::Closed && matches(&self.pattern, name)
    }
}

/// What the search goes by and what it finds. It holds nothing before the first round.
#[derive(Default)]
pub struct Search<'a> {
    pub names: Vec<BareName<'a>>,
    /// The rules that the rounds have added for links and repositories.
    found: BTreeMap<Vec<u8>, Vec<Rule>>,
    /// Whether the round that goes on has added to `found`.
    has_new_rule: bool,
    /// The git folders outside the open folders that the pack `git` opens.
    pub outside: BTreeSet<Vec<u8>>,
    /// What the user is told that is as it should be.
    pub notes: Vec<Vec<u8>>,
    // What follows is filled in anew by each round.
    searched: HashSet<Vec<u8>>,
    /// The names in each folder that a rule names when the round starts.
    ruled: HashMap<Vec<u8>, HashSet<Vec<u8>>>,
    /// Each `.git` in the open folders, also one that is a link.
    pub git_paths: Vec<Vec<u8>>,
    /// Each link that has the place of a protected name.
    pub linked_names: Vec<Vec<u8>>,
    /// Each link on the way from a `.git` file or link to its git folder, with the path of that `.git`.
    pub links_to_git_folders: Vec<(Vec<u8>, Vec<u8>)>,
    /// Every link in the folders that the search went through.
    pub links: Vec<LinksIn>,
    /// Each link that a bare name under `exclude` covers and that leads to what counts as missing,
    /// with the line of that name.
    pub missing_targets: Vec<(Source, ExcludedLink<'a>)>,
    pub protected_names: Vec<Vec<u8>>,
    pub checkouts: Vec<Checkout>,
    /// The git folder of each repository that a worktree among `checkouts` belongs to,
    /// and each git folder that another `.git` file or a `.git` link leads to.
    pub common_folders: Vec<Vec<u8>>,
    /// The git folder and the top folder of each checkout that lies in the git folder its `.git` file or link leads to.
    pub checkouts_inside: Vec<(Vec<u8>, Vec<u8>)>,
}

/// What is left to look at.
enum Step {
    Path {
        path: Vec<u8>,
        is_folder: bool,
        /// Whether the policy itself opens the folder that the path lies in.
        is_in_policy_folder: bool,
    },
    Link {
        path: Vec<u8>,
        is_in_policy_folder: bool,
    },
}

impl Gathered<'_> {
    /// Adds a rule for each name that is locked or closed in what the rules so far open,
    /// but not in a cache that the policy itself does not open.
    /// It also closes what links under `exclude` lead to, and finds the repositories.
    pub fn search_open_folders(&mut self) -> Result<(), Refused> {
        let given = mem::take(&mut self.rules);
        // What a link closes, or a repository opens, changes which names count, so each such rule
        // starts the search anew.
        loop {
            self.start_round(&given);
            self.search_once()?;
            // A repository in a folder that a link has just closed must be neither locked nor opened.
            if !self.search.has_new_rule {
                self.find_repositories()?;
            }
            if !self.search.has_new_rule {
                break;
            }
        }
        self.close_records_in_cache();
        Ok(())
    }

    /// Adds a rule that holds from the next round of the search.
    pub fn add_found(&mut self, path: Vec<u8>, rule: Rule) {
        let rules = self.search.found.entry(path).or_default();
        if !rules.iter().any(|known| known.level == rule.level) {
            rules.push(rule);
            self.search.has_new_rule = true;
        }
    }

    /// Returns the rules that the rounds of the search have added for the path.
    pub fn found_rules(&self, path: &[u8]) -> &[Rule] {
        self.search.found.get(path).map_or(&[], Vec::as_slice)
    }

    /// Reports whether a bare name under `exclude` covers the name.
    pub fn has_closed_bare_name(&self, name: &[u8]) -> bool {
        self.search.names.iter().any(|bare| bare.closes(name))
    }

    /// Records the bare names that no file or folder has.
    pub fn skip_unmatched_names(&mut self) {
        let unmatched = self.search.names.iter().filter(|bare| !bare.is_matched);
        let unmatched: Vec<(Source, &PathLine)> = unmatched
            .map(|bare| (bare.from.clone(), bare.line))
            .collect();
        for (from, line) in unmatched {
            self.skip(
                &from,
                line.key.word(),
                line.text.as_bytes(),
                UNMATCHED_REASON,
            );
        }
    }

    /// Records the lines that open nothing, since bare names under `exclude` close all that they cover.
    pub fn skip_lines_closed_by_names(&mut self) {
        let opening = self.covering.iter();
        let of_paths = opening
            .filter(|covering| covering.line.key != Key::Exclude)
            .map(|covering| {
                let closing = self.name_closing_all(covering.paths.iter());
                (&covering.from, covering.line, closing)
            });
        let names = self.search.names.iter();
        let of_names = names
            .filter(|bare| bare.level != Level::Closed)
            .map(|bare| {
                let closing = self.name_closing_all(self.paths_of(bare));
                (&bare.from, bare.line, closing)
            });
        let closed: Vec<(Source, &PathLine, Vec<u8>)> = of_paths
            .chain(of_names)
            .filter_map(|(from, line, closing)| {
                let name = closing?;
                let reason: [&[u8]; 5] = [
                    b"exclude: ",
                    name.line.text.as_bytes(),
                    b" (",
                    &position_text(name.from.position.as_ref()),
                    b") closes all that the line opens",
                ];
                Some((from.clone(), line, reason.concat()))
            })
            .collect();
        for (from, line, reason) in closed {
            self.skip(&from, line.key.word(), line.text.as_bytes(), &reason);
        }
    }

    /// Returns the bare name under `exclude` that closes the first of the looked-up paths,
    /// when there is a path and such a name closes each of them.
    fn name_closing_all<'p>(
        &self,
        mut paths: impl Iterator<Item = &'p Vec<u8>>,
    ) -> Option<&BareName<'_>> {
        let first = self.name_closing(paths.next()?)?;
        paths
            .all(|path| self.name_closing(path).is_some())
            .then_some(first)
    }

    /// Returns the looked-up paths that the bare name has a rule for.
    fn paths_of<'b>(&'b self, bare: &'b BareName) -> impl Iterator<Item = &'b Vec<u8>> {
        // Several names in one list share a position, so the name of the path must fit too.
        let is_its =
            |rule: &Rule| rule.level == bare.level && rule.from.position == bare.from.position;
        let ruled = self.rules.iter().filter(move |(path, rules)| {
            matches(&bare.pattern, name_of(path)) && rules.iter().any(is_its)
        });
        ruled.map(|(path, _)| path)
    }

    /// Returns the bare name under `exclude` that closes the looked-up path itself, when one does.
    fn name_closing(&self, path: &[u8]) -> Option<&BareName<'_>> {
        let wins = strongest(self.rules.get(path)?)?;
        let mut names = self.search.names.iter();
        names.find(|bare| {
            wins.level == Level::Closed
                && bare.from.position == wins.from.position
                && bare.closes(name_of(path))
        })
    }

    /// Refuses the line that decides for the path, which could not be read, or no line when none does.
    /// The reason begins with the fault, and says what the user can do when that is known.
    pub fn refuse_unread(&self, fault: &[u8], path: &[u8], error: &io::Error) -> Refused {
        let mut reason = [fault, explain(error, path).as_slice()].concat();
        let way = way_to_read(path);
        if !way.is_empty() {
            reason.extend(way);
            reason
                .extend_from_slice(b", or move the folder out of what the policy opens and closes");
        }
        match self.line_around(path) {
            Some(from) => refuse_at(from, reason),
            None => Refused::without_line(&reason),
        }
    }

    /// Sets the rules to those given and those found, and forgets what the round before filled in.
    fn start_round(&mut self, given: &BTreeMap<Vec<u8>, Vec<Rule>>) {
        self.rules.clone_from(given);
        for (path, rules) in &self.search.found {
            self.rules
                .entry(path.clone())
                .or_default()
                .extend_from_slice(rules);
        }
        let search = &mut self.search;
        search.has_new_rule = false;
        search.searched.clear();
        search.git_paths.clear();
        search.linked_names.clear();
        search.links_to_git_folders.clear();
        search.links.clear();
        search.missing_targets.clear();
        search.protected_names.clear();
        search.ruled.clear();
        for path in self.rules.keys() {
            let names = search.ruled.entry(parent(path).to_vec()).or_default();
            names.insert(name_of(path).to_vec());
        }
    }

    /// Goes through what the rules open, and adds the rules for the names in it.
    fn search_once(&mut self) -> Result<(), Refused> {
        // A folder sorts before what lies in it, so what closes a folder is known before the search
        // comes to its inside.
        let paths: Vec<Vec<u8>> = self.rules.keys().cloned().collect();
        for path in paths {
            if self.opens(&path).is_none()
                || self.search.searched.contains(&path)
                || names(parent(&path)).any(|name| name == GIT_NAME)
            {
                continue;
            }
            let is_folder = is_folder(&path) || self.is_to_be_made(&path);
            // No listing of a folder shows a file that is yet to be made.
            let is_in_policy_folder =
                self.files_to_make.contains_key(&path) && self.is_opened_by_policy(parent(&path));
            self.search_below(path, is_folder, is_in_policy_folder)?;
        }
        Ok(())
    }

    /// Adds the rules for the path and for all that lies in it.
    /// `is_in_policy_folder` says whether the path counts as lying in a folder that the policy itself opens.
    fn search_below(
        &mut self,
        top: Vec<u8>,
        is_folder: bool,
        is_in_policy_folder: bool,
    ) -> Result<(), Refused> {
        // A program in a tent can make folders so deep that a call for each level would use up the stack.
        let mut waiting = vec![Step::Path {
            path: top,
            is_folder,
            is_in_policy_folder,
        }];
        while let Some(step) = waiting.pop() {
            match step {
                Step::Link {
                    path,
                    is_in_policy_folder,
                } => self.match_link(&path, is_in_policy_folder)?,
                Step::Path {
                    path,
                    is_folder,
                    is_in_policy_folder,
                } => {
                    let into = self.look_at(&path, is_folder, is_in_policy_folder);
                    if let Some(by_policy) = into {
                        // The last step is taken first.
                        let inside = self.steps_in(&path, by_policy)?;
                        waiting.extend(inside.into_iter().rev());
                    }
                }
            }
        }
        Ok(())
    }

    /// Adds the rules for the path itself. When it is a folder to be gone into, it returns
    /// whether the policy itself opens it or a folder around it.
    fn look_at(&mut self, path: &[u8], is_folder: bool, is_in_policy_folder: bool) -> Option<bool> {
        if self.rules.contains_key(path) {
            self.search.searched.insert(path.to_vec());
        }
        let by_policy = is_in_policy_folder || self.opens(path) == Some(true);
        let name = name_of(path);
        // A git folder outside the open folders is only opened for reading: it is no checkout of the tent.
        let is_outside = self.search.outside.contains(path);
        if is_guarded(name, is_in_policy_folder) {
            self.search.protected_names.push(path.to_vec());
        }
        let is_locked = is_always_locked(name) && !is_outside
            || is_in_policy_folder && is_protected(name) && !self.is_opened(name);
        let level = if name == RECORDS_NAME {
            Some(Level::Closed)
        } else {
            is_locked.then_some(Level::Locked)
        };
        if let Some(level) = level {
            self.add_rule(path.to_vec(), Rule::of_tenter(level, false));
        }
        if by_policy {
            self.match_bare_names(path, name, is_folder);
        }
        // What another line opens in a cache has a rule of its own, and the search starts there too.
        let is_passed_over = self.is_closed(path) || !by_policy && self.is_cache(path);
        // A closed .git counts too: the repository that its worktree belongs to must still be locked.
        if name == GIT_NAME && !is_outside {
            self.add_git_path(path);
        }
        (is_folder && name != GIT_NAME && !is_passed_over).then_some(by_policy)
    }

    /// Records a `.git` in the open folders, once in each round.
    pub fn add_git_path(&mut self, path: &[u8]) {
        if !self.search.git_paths.iter().any(|known| known == path) {
            self.search.git_paths.push(path.to_vec());
        }
    }

    /// Returns a step for each thing in the folder that matters, in the order of their names.
    /// Every folder matters, but for one that tenter made to hold a protected name, and of the rest only
    /// what a rule or a name may cover. It notes the links there.
    fn steps_in(&mut self, folder: &[u8], by_policy: bool) -> Result<Vec<Step>, Refused> {
        let entries = entries(folder).map_err(|error| {
            let fault = b"tenter cannot look for names to lock and close: ";
            self.refuse_unread(fault, folder, &error)
        })?;
        let ruled = self.search.ruled.get(folder);
        let mut steps = Vec::new();
        let mut links = Vec::new();
        for (name, kind) in entries {
            let is_held = name == RECORDS_NAME || is_guarded(&name, by_policy);
            if kind.is_symlink() {
                if is_held || by_policy && self.has_closed_bare_name(&name) {
                    steps.push(Step::Link {
                        path: join(folder, &name),
                        is_in_policy_folder: by_policy,
                    });
                }
                links.push(name);
                continue;
            }
            if is_protected(&name) && is_tenters_own(&join(folder, &name)) {
                continue;
            }
            let is_named = || {
                let is_bare = |bare: &BareName| matches(&bare.pattern, &name);
                by_policy && self.search.names.iter().any(is_bare)
                    || ruled.is_some_and(|ruled| ruled.contains(&name))
            };
            if kind.is_dir() || is_held || is_named() {
                steps.push(Step::Path {
                    path: join(folder, &name),
                    is_folder: kind.is_dir(),
                    is_in_policy_folder: by_policy,
                });
            }
        }
        if !links.is_empty() {
            self.search.links.push(LinksIn {
                folder: folder.to_vec(),
                names: links,
            });
        }
        Ok(steps)
    }

    /// Adds a rule for the path for each bare name that covers it.
    fn match_bare_names(&mut self, path: &[u8], name: &[u8], is_folder: bool) {
        for at in 0..self.search.names.len() {
            let bare = &mut self.search.names[at];
            if bare.only_folders && !is_folder || !matches(&bare.pattern, name) {
                continue;
            }
            if bare.level == Level::Write && names(path).any(|part| part == TENTER_NAME) {
                continue;
            }
            bare.is_matched = true;
            let mut rule = Rule::new(bare.level, bare.from.clone());
            rule.is_starred = true;
            self.add_rule(path.to_vec(), rule);
        }
    }

    /// Reports whether the rules for the path close it.
    fn is_closed(&self, path: &[u8]) -> bool {
        let wins = self.rules.get(path).and_then(|rules| strongest(rules));
        wins.is_some_and(|rule| rule.level == Level::Closed)
    }
}

/// Returns the name and the kind of each thing in the folder, sorted by name.
/// It returns nothing for a folder that is gone, and for one that a folder of another user's closes.
fn entries(folder: &[u8]) -> io::Result<Vec<(Vec<u8>, fs::FileType)>> {
    match list_folder(folder) {
        Ok(mut entries) => {
            entries.sort_by(|a, b| a.0.cmp(&b.0));
            Ok(entries)
        }
        Err(error) if is_out_of_reach(&error, as_path(folder)) => Ok(Vec::new()),
        Err(error) => Err(error),
    }
}

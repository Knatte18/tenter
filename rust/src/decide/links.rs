//! Refuses the links an agent could have made to open something, and closes what links under `exclude` lead to.

use super::held::is_tenters_own;
use super::levels::{Decision, Decisions, Level};
use super::lines::{ExcludedLink, GIT_NAME, Gathered, RECORDS_NAME, Rule, TargetFate, matches};
use super::look_up::{
    Link, as_path, explain, is_dead_end, is_folder, is_out_of_reach, look_up, name_of, parent,
    shut_links,
};
use super::made::is_guarded;
use super::making::{Refused, position_text, refuse_at};
use crate::finished::Kind;
use crate::policy::PathLine;

/// Returns what `decided` opens for writing around the path, when an agent can therefore replace what lies there.
fn folder_replaceable_in<'a>(decided: &'a Decisions, path: &[u8]) -> Option<&'a Decision> {
    let around = decided.nearest(parent(path));
    around.filter(|around| around.kind == Kind::Write)
}

impl<'a> Gathered<'a> {
    /// Refuses the links that an agent can replace.
    /// Those that have the place of a protected name are refused when `decided` lets the agent of this tent do it.
    /// Those that a line opens something through,
    /// and those on the way from a `.git` file or link to its git folder,
    /// are refused when `by_all` lets the agent of any tent do it.
    pub fn check_links(&self, decided: &Decisions, by_all: &Decisions) -> Result<(), Refused> {
        for used in &self.used_links {
            let Some(around) = folder_replaceable_in(by_all, &used.path) else {
                continue;
            };
            let opener = position_text(around.from.position.as_ref());
            let reason: [&[u8]; 7] = [
                b"the path leads through the link ",
                &used.path,
                b", which an agent could have made: ",
                &opener,
                b" opens ",
                &around.path,
                b" for writing. Name what the link leads to instead",
            ];
            return Err(refuse_at(&used.from, reason.concat()));
        }
        for path in &self.search.linked_names {
            let Some(around) = folder_replaceable_in(decided, path) else {
                continue;
            };
            let end =
                b" is a link, and tenter cannot lock or close a name that an agent can replace: \
                        put what it leads to in its place";
            return Err(refuse_at(&around.from, [path, &end[..]].concat()));
        }
        for (link, git_path) in &self.search.links_to_git_folders {
            let Some(around) = folder_replaceable_in(by_all, link) else {
                continue;
            };
            let reason: [&[u8]; 5] = [
                git_path,
                b" leads through the link ",
                link,
                b", which an agent can replace: put the path of the git folder itself in ",
                git_path,
            ];
            return Err(refuse_at(&around.from, reason.concat()));
        }
        Ok(())
    }

    /// Closes what the link at the path leads to for each bare name under `exclude` that covers the link.
    /// It also keeps a link that has the place of a protected name, and a bare name that opens the link has a use.
    pub fn match_link(&mut self, path: &[u8], is_in_policy_folder: bool) -> Result<(), Refused> {
        let name = name_of(path);
        if name == GIT_NAME {
            self.add_git_path(path);
        }
        let has_guarded_name = is_guarded(name, is_in_policy_folder);
        if has_guarded_name {
            self.search.protected_names.push(path.to_vec());
        }
        if name == RECORDS_NAME || has_guarded_name && !self.is_opened(name) {
            self.search.linked_names.push(path.to_vec());
        }
        if !is_in_policy_folder {
            return Ok(());
        }
        for at in 0..self.search.names.len() {
            let bare = &mut self.search.names[at];
            if bare.closes(name) {
                self.close_through_link(at, path)?;
            } else if matches(&bare.pattern, name) {
                bare.is_matched = true;
            }
        }
        Ok(())
    }

    /// Closes what the link at the path leads to for the bare name with the index `at`.
    fn close_through_link(&mut self, at: usize, path: &[u8]) -> Result<(), Refused> {
        let bare = &self.search.names[at];
        let (line, from, only_folders) = (bare.line, bare.from.clone(), bare.only_folders);
        let found = look_up(as_path(path));
        if let Err(error) = &found {
            if let Some(links) = shut_links(error) {
                self.search.names[at].is_matched = true;
                self.leave_shut(line, links.to_vec());
                return Ok(());
            }
            if !is_dead_end(error) && !is_out_of_reach(error) {
                let start = b"a link that the line covers cannot be looked up: ";
                let reason = [start, explain(error, path).as_slice()].concat();
                return Err(line.position.refuse(reason).into());
            }
        }
        let Ok(found) = found else {
            self.search.names[at].is_matched = true;
            return Ok(());
        };
        let is_missing = !found.exists || is_tenters_own(&found.path);
        if only_folders && !is_missing && !is_folder(&found.path) {
            return Ok(());
        }
        self.search.names[at].is_matched = true;
        if is_missing {
            let excluded = ExcludedLink {
                line,
                links: found.links,
                target: found.path,
                fate: TargetFate::Closed,
            };
            self.search.missing_targets.push((from, excluded));
            return Ok(());
        }
        let fate = if self.refused_place(&found.path).is_some() {
            TargetFate::Refused
        } else if !self.is_closed_by_link(&found.path) && !self.is_opened_by_policy(&found.path) {
            TargetFate::Outside
        } else {
            let mut rule = Rule::new(Level::Closed, from);
            rule.is_through_link = true;
            self.add_found(found.path.clone(), rule);
            TargetFate::Closed
        };
        self.excluded_links.push(ExcludedLink {
            line,
            links: found.links,
            target: found.path,
            fate,
        });
        Ok(())
    }

    /// Warns about what the links under `exclude` closed in `decided`, and what they left as it is.
    pub fn add_link_warnings(&mut self, decided: &Decisions) {
        let mut warnings: Vec<Vec<u8>> = Vec::new();
        for excluded in &self.excluded_links {
            let paths: Vec<&[u8]> = excluded.links.iter().map(|link| &link.path[..]).collect();
            let opener = position_text(Some(&excluded.line.position));
            let start: [&[u8]; 7] = [
                b"exclude: ",
                excluded.line.text.as_bytes(),
                b" (",
                &opener,
                b") leads through the link ",
                &paths.join(&b" and the link "[..]),
                b" to ",
            ];
            let mut warning = start.concat();
            let is_left_open = || {
                let around = decided.nearest(&excluded.target);
                around.is_some_and(|around| around.kind.is_readable())
            };
            match excluded.fate {
                TargetFate::Shut => warning
                    .extend_from_slice(b"a place that cannot be looked up, which is left as it is"),
                TargetFate::Refused => {
                    warning.extend(self.refused_place(&excluded.target).unwrap_or_default());
                    warning.extend_from_slice(
                        b", which tenter makes for every tent and leaves as it is",
                    );
                }
                TargetFate::Outside if is_left_open() => {
                    warning.extend_from_slice(&excluded.target);
                    warning.extend_from_slice(
                        b", which is left open, since the policy itself does not open it: \
                          list its full path under exclude to close it",
                    );
                }
                TargetFate::Closed
                    if self.is_closed_only_through_links(decided, &excluded.target) =>
                {
                    warning.extend_from_slice(&excluded.target);
                    warning.extend_from_slice(
                        b", which is closed only while the link is there: list that path itself under exclude",
                    );
                }
                TargetFate::Outside | TargetFate::Closed => continue,
            }
            warnings.push(warning);
        }
        for warning in warnings {
            self.warn(warning);
        }
    }

    /// Records that the line under `exclude` leads through links to what cannot be looked up.
    pub fn leave_shut(&mut self, line: &'a PathLine, links: Vec<Link>) {
        let target = links.last().map(|link| link.path.clone());
        let target = target.expect("a path is shut only beyond a link");
        self.excluded_links.push(ExcludedLink {
            line,
            links,
            target,
            fate: TargetFate::Shut,
        });
    }

    /// Reports whether an earlier round of the search closed the path through a link.
    fn is_closed_by_link(&self, path: &[u8]) -> bool {
        let is_by_link = |rule: &Rule| rule.level == Level::Closed && rule.is_through_link;
        self.found_rules(path).iter().any(is_by_link)
    }

    /// Reports whether the path would be open in `decided` without the links under `exclude`.
    fn is_closed_only_through_links(&self, decided: &Decisions, path: &[u8]) -> bool {
        let is_closed = decided
            .of(path)
            .filter(|decision| matches!(decision.kind, Kind::ClosedFile | Kind::ClosedFolder))
            .is_some_and(|decision| !decision.is_redundant);
        is_closed
            && !self.rules.get(path).is_some_and(|rules| {
                rules
                    .iter()
                    .any(|rule| rule.level == Level::Closed && !rule.is_through_link)
            })
    }
}

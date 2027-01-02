//! Finds the hooks that git would have run without the doorman, so that the answer can name those that were skipped.

use std::fs;
use std::os::unix::fs::MetadataExt;
use std::path::PathBuf;

use rustix::fs::{Access, access};

use super::rooms::Room;
use super::settings::{HookSettings, Purpose};
use crate::doors::door::waiting::Ends;
use crate::doors::git_door::shim::request::Request;
use crate::doors::git_door::table::{Command, Work};
use crate::faults::failure;
use crate::look_up::{as_path, clean, join, look_up};

/// The setting that names the folder with the hooks, as git writes it.
const HOOKS_SETTING: &[u8] = b"core.hookspath";

/// The events that git has hooks for, as far as a command of the door leads to them.
const PRE_COMMIT: &str = "pre-commit";
const PREPARE_MESSAGE: &str = "prepare-commit-msg";
const COMMIT_MESSAGE: &str = "commit-msg";
const POST_COMMIT: &str = "post-commit";
const POST_CHECKOUT: &str = "post-checkout";
const POST_MERGE: &str = "post-merge";
const POST_INDEX_CHANGE: &str = "post-index-change";
const REFERENCE_TRANSACTION: &str = "reference-transaction";
const PRE_PUSH: &str = "pre-push";

/// A hook that the repository's settings hold under a name of its own.
#[derive(Default)]
struct NamedHook {
    events: Vec<Vec<u8>>,
    has_command: bool,
    is_off: bool,
}

impl NamedHook {
    /// Returns the hook that the settings describe.
    fn of(settings: &HookSettings) -> Self {
        let mut hook = Self::default();
        for (key, value) in settings {
            let is_set = value.is_some();
            let value = value.as_deref().unwrap_or_default();
            match key.as_slice() {
                // Git forgets those before an empty one.
                b"event" if value.is_empty() => hook.events.clear(),
                b"event" => hook.events.push(value.to_vec()),
                b"command" => hook.has_command = !value.is_empty(),
                b"enabled" => {
                    let off: [&[u8]; 5] = [b"", b"0", b"false", b"no", b"off"];
                    hook.is_off = is_set && off.contains(&value.to_ascii_lowercase().as_slice());
                }
                _ => {}
            }
        }
        hook
    }
}

/// Returns the events that the request leads to when git does all that it asks for.
fn events_of(command: &Command, request: &Request) -> Vec<&'static str> {
    match command.work {
        Work::Restore | Work::CheckOut => return vec![POST_INDEX_CHANGE, POST_CHECKOUT],
        Work::GoTo => return vec![POST_INDEX_CHANGE, POST_CHECKOUT, REFERENCE_TRANSACTION],
        Work::Reset => return vec![POST_INDEX_CHANGE, REFERENCE_TRANSACTION],
        Work::Merge => return vec![POST_INDEX_CHANGE, POST_MERGE, REFERENCE_TRANSACTION],
        Work::Branch | Work::Tag => return vec![REFERENCE_TRANSACTION],
        Work::Push => return vec![PRE_PUSH],
        Work::Pick | Work::Revert if !request.has("--no-commit") && !request.has("--quit") => {
            return vec![
                PREPARE_MESSAGE,
                POST_COMMIT,
                POST_INDEX_CHANGE,
                REFERENCE_TRANSACTION,
            ];
        }
        Work::Commit if !request.has("--dry-run") => {}
        _ => return vec![POST_INDEX_CHANGE],
    }
    let mut events = vec![
        PREPARE_MESSAGE,
        POST_COMMIT,
        POST_INDEX_CHANGE,
        REFERENCE_TRANSACTION,
    ];
    if !request.has("--no-verify") {
        events.extend([PRE_COMMIT, COMMIT_MESSAGE]);
    }
    events
}

impl Room {
    /// Returns those of the events of the request that the repository has a hook for.
    pub(super) fn hooked_events(
        &mut self,
        command: &Command,
        request: &Request,
        ends: &Ends,
    ) -> Result<Vec<&'static str>, Vec<u8>> {
        let mut events = events_of(command, request);
        let named: Vec<NamedHook> = self.own.hooks.values().map(NamedHook::of).collect();
        let has_named = |event: &str| {
            named.iter().any(|hook| {
                hook.has_command
                    && !hook.is_off
                    && hook.events.iter().any(|one| one == event.as_bytes())
            })
        };
        let runs_named =
            events.iter().any(|event| has_named(event)) && self.runs_named_hooks(ends)?;
        let folder = self.hook_folder()?;
        events.retain(|event| {
            runs_named && has_named(event) || self.is_hook(&join(&folder, event.as_bytes()))
        });
        Ok(events)
    }

    /// Reports whether git is of a version that runs hooks which the settings name.
    fn runs_named_hooks(&mut self, ends: &Ends) -> Result<bool, Vec<u8>> {
        let question = self.git(Purpose::Question, ["version"]);
        let done = self.ask(question, &[], ends)?;
        let version = version_of(&done.output).ok_or_else(|| {
            let start: &[u8] = b"git says that its version is ";
            [start, done.output.trim_ascii()].concat()
        })?;
        Ok(version >= (2, 54))
    }

    /// Returns the path of the folder where the repository has its hooks, by its own settings.
    fn hook_folder(&self) -> Result<Vec<u8>, Vec<u8>> {
        let Some(path) = self.own.settings.get(HOOKS_SETTING) else {
            let folder = self.checkout.common_folder.join("hooks");
            return Ok(folder.into_os_string().into_encoded_bytes());
        };
        // Git looks in the root for an empty path.
        if path.is_empty() {
            return Ok(b"/".to_vec());
        }
        if let Some(after_tilde) = path.strip_prefix(b"~") {
            return self.folder_in_home(after_tilde);
        }
        let folder: PathBuf = if path.starts_with(b"/") {
            as_path(path).to_path_buf()
        } else {
            clean(&join(self.top(), path))
        };
        Ok(folder.into_os_string().into_encoded_bytes())
    }

    /// Returns the folder that a path names by what follows its `~`.
    /// For a user that the machine does not list, it returns a path that nothing can lie below.
    fn folder_in_home(&self, after_tilde: &[u8]) -> Result<Vec<u8>, Vec<u8>> {
        let mut parts = after_tilde.splitn(2, |&byte| byte == b'/');
        let name = parts.next().unwrap_or_default();
        let below = parts.next().unwrap_or_default();
        let home = if name.is_empty() {
            Some(self.list.home.as_bytes().to_vec())
        } else {
            home_of_user(name)?
        };
        Ok(match home {
            Some(home) if !home.is_empty() => clean(&join(&home, below))
                .into_os_string()
                .into_encoded_bytes(),
            _ => b"/dev/null".to_vec(),
        })
    }

    /// Reports whether the path leads to a file that git would run and that the tent can read.
    /// The agent can have chosen the path, so it is told nothing about a file that it cannot read.
    fn is_hook(&self, path: &[u8]) -> bool {
        let Ok(found) = look_up(as_path(path)) else {
            return false;
        };
        let is_readable = self
            .list
            .decide(&found.path)
            .is_some_and(|place| place.kind.is_readable());
        found.exists
            && is_readable
            && fs::symlink_metadata(as_path(&found.path)).is_ok_and(|about| about.is_file())
            && access(as_path(&found.path), Access::EXEC_OK).is_ok()
    }

    /// Returns which file the index of the checkout is, when there is one.
    pub(super) fn index_file(&self) -> Option<(u64, u64)> {
        let about = fs::symlink_metadata(self.checkout.git_folder.join("index")).ok()?;
        Some((about.dev(), about.ino()))
    }

    /// Reports whether git has written the index since it was the file `before`.
    /// Git puts a new file in its place then.
    pub(super) fn has_new_index(&self, before: Option<(u64, u64)>) -> bool {
        self.index_file().is_some_and(|now| before != Some(now))
    }
}

/// Returns the two first numbers of the version in what `git version` printed.
fn version_of(printed: &[u8]) -> Option<(u32, u32)> {
    let text = std::str::from_utf8(printed).ok()?;
    let mut numbers = text.strip_prefix("git version ")?.split('.').map(|part| {
        let end = part.find(|one: char| !one.is_ascii_digit());
        part[..end.unwrap_or(part.len())].parse().ok()
    });
    Some((numbers.next()??, numbers.next()??))
}

/// Returns the home folder of the user with the name, when the machine's file of users has one.
fn home_of_user(name: &[u8]) -> Result<Option<Vec<u8>>, Vec<u8>> {
    let file = "/etc/passwd";
    let users = fs::read(file).map_err(|error| failure("read", file.as_ref(), error))?;
    Ok(users.split(|&byte| byte == b'\n').find_map(|line| {
        let fields: Vec<&[u8]> = line.split(|&byte| byte == b':').collect();
        (fields.len() > 5 && fields[0] == name).then(|| fields[5].to_vec())
    }))
}

/// Returns the line that names those of the hooked events that git came to, and nothing when it came to none.
/// `code` is git's exit code for the request, and `has_new_index` says whether it left another index.
pub(super) fn skipped_hooks(
    mut hooked: Vec<&'static str>,
    request: &Request,
    code: u8,
    has_new_index: bool,
) -> Vec<u8> {
    // Git ends with 1 when there is nothing to commit, which it finds out after the first hook.
    const NOTHING_TO_COMMIT: u8 = 1;
    let has_looked = code == 0 || code == NOTHING_TO_COMMIT;
    hooked.retain(|&event| match event {
        POST_INDEX_CHANGE => has_new_index || has_looked && writes_passing_index(request),
        PRE_COMMIT => has_looked,
        // Git writes no index when a merge has nothing to do.
        POST_MERGE => code == 0 && has_new_index,
        _ => code == 0,
    });
    if hooked.is_empty() {
        return Vec::new();
    }
    hooked.sort_unstable();
    format!("tenter: git hooks were skipped: {}\n", hooked.join(", ")).into_bytes()
}

/// Reports whether the request is a dry run for which git writes an index and then throws it away.
fn writes_passing_index(request: &Request) -> bool {
    request.command == "commit"
        && request.has("--dry-run")
        && (request.has("--all") || request.has("--include") || !request.paths.is_empty())
}

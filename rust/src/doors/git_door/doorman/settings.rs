//! Decides which settings git gets in a room: your name, address and ignore file, and what turns off
//! the settings of the repository that start a program.

use std::collections::{BTreeMap, BTreeSet};
use std::os::unix::ffi::OsStrExt;

use super::covers::split_zero;
use super::rooms::{Changes, IGNORE_FILE, Room, Run};
use super::your_settings::Reader;
use crate::doors::door::doorway::Variables;
use crate::doors::door::waiting::Ends;
use crate::escape;
use crate::look_up::join;

/// The setting that names an ignore file, as git writes it.
const IGNORE_SETTING: &[u8] = b"core.excludesfile";

/// What the settings of a hook and of a filter begin with.
const HOOK_PREFIX: &[u8] = b"hook.";
pub(super) const FILTER_PREFIX: &[u8] = b"filter.";

/// Matches the settings that the doorman asks the repository for.
const ASKED_SETTINGS: &str = concat!(
    r"^((hook|filter)\..*|(user|author|committer)\.(name|email)",
    r"|core\.(attributesfile|excludesfile|hookspath|sparsecheckout)",
    r"|extensions\.partialclone|remote\..*\.promisor)$"
);

/// The setting that says that the checkout holds only a part of the files.
const SPARSE_SETTING: &[u8] = b"core.sparsecheckout";

/// The setting that names an attributes file, as git writes it.
const ATTRIBUTES_SETTING: &[u8] = b"core.attributesfile";

/// The setting that names the remote of a partial clone, and what one that a remote has for that ends with.
const PARTIAL_CLONE_SETTING: &[u8] = b"extensions.partialclone";
const PROMISOR_SETTING: &[u8] = b".promisor";

/// The settings that win over those of every repository, so that git starts no program.
const FIXED_SETTINGS: [(&str, &str); 16] = [
    ("core.fsmonitor", "false"),
    ("core.hooksPath", "/dev/null"),
    ("commit.gpgSign", "false"),
    ("tag.gpgSign", "false"),
    ("tag.forceSignAnnotated", "false"),
    ("merge.autoStash", "false"),
    // A new branch would otherwise get lines in the settings of the repository.
    ("branch.autoSetupMerge", "false"),
    // The advice names options that the door does not take.
    ("advice.mergeConflict", "false"),
    ("commit.verbose", "false"),
    ("commit.cleanup", "whitespace"),
    ("rerere.enabled", "false"),
    ("gc.auto", "0"),
    ("maintenance.auto", "false"),
    ("status.submoduleSummary", "false"),
    ("submodule.recurse", "false"),
    ("checkout.workers", "1"),
];

/// The settings that git merges files by in the question of what a command would change.
/// The command itself has them too, so that it changes no others.
const MERGE_SETTINGS: [(&str, &str); 3] = [
    ("merge.renames", "true"),
    ("merge.renameLimit", "7000"),
    ("merge.directoryRenames", "conflict"),
];

/// The settings that turn a filter off, by what follows its name.
const FILTER_OFF: [(&str, &str); 3] = [("clean", ""), ("process", ""), ("required", "false")];

/// The settings of one hook that has a name, each with its key and value, in the order git gives them.
/// A setting without a value has none.
pub(super) type HookSettings = Vec<(Vec<u8>, Option<Vec<u8>>)>;

/// What the repository itself sets, of what the doorman asks for.
#[derive(Default)]
pub(super) struct Own {
    /// The settings that are no hook's and no filter's, by their names.
    pub settings: BTreeMap<Vec<u8>, Vec<u8>>,
    /// Each hook that has a name of its own, by that name.
    pub hooks: BTreeMap<Vec<u8>, HookSettings>,
    /// The name of each filter that is described.
    pub filters: BTreeSet<Vec<u8>>,
}

impl Own {
    /// Reports whether the repository can lack objects that git would fetch when it needs them.
    pub fn is_partial_clone(&self) -> bool {
        self.settings.iter().any(|(name, value)| {
            name == PARTIAL_CLONE_SETTING || name.ends_with(PROMISOR_SETTING) && value != b"false"
        })
    }

    /// Reports whether the checkout is sparse, as git writes it when it makes one so.
    pub fn is_sparse_checkout(&self) -> bool {
        let value = self.settings.get(SPARSE_SETTING);
        value.is_some_and(|value| value == b"true")
    }
}

/// What a git in a room is for, which decides its settings.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Purpose {
    /// Asks something, and changes nothing.
    Question,
    /// Does the agent's command, and may change the git folder.
    TheCommand,
    /// Does the agent's command, and may change the project's files.
    TheCommandOnFiles,
    /// Does the agent's command, and may change the project's files and the git folder.
    TheCommandOnBoth,
}

impl Room {
    /// Returns a git with the arguments for the purpose, with every variable that it gets in a room.
    pub fn git<A: Into<Vec<u8>>>(
        &self,
        purpose: Purpose,
        arguments: impl IntoIterator<Item = A>,
    ) -> Run {
        Run {
            arguments: arguments.into_iter().map(Into::into).collect(),
            environment: self.environment(purpose),
            changes: match purpose {
                Purpose::Question => Changes::Nothing,
                Purpose::TheCommand => Changes::GitFolder,
                Purpose::TheCommandOnFiles => Changes::ProjectFiles,
                Purpose::TheCommandOnBoth => Changes::FilesAndGitFolder,
            },
            ..Run::default()
        }
    }

    /// Learns what the repository sets. The room for questions must be open.
    /// The words of a refusal are not safe to print.
    pub fn take_settings(&mut self, ends: &Ends) -> Result<(), Vec<u8>> {
        const NONE_FOUND: u8 = 1;
        let question = self.git(
            Purpose::Question,
            [
                "config",
                "--null",
                "--show-scope",
                "--get-regexp",
                ASKED_SETTINGS,
            ],
        );
        let done = self.ask(question, &[NONE_FOUND], ends)?;
        let mut own = Own::default();
        // Each setting has two texts: its scope, and its name with the value.
        for &[scope, setting] in split_zero(&done.output).as_chunks::<2>().0 {
            // The settings that the doorman itself gives git have this scope.
            if scope == b"command" {
                continue;
            }
            let (name, value) = match setting.iter().position(|&byte| byte == b'\n') {
                Some(at) => (&setting[..at], Some(&setting[at + 1..])),
                None => (setting, None),
            };
            if let Some((hook, key)) = cut_name(name, HOOK_PREFIX) {
                let settings = own.hooks.entry(hook.to_vec()).or_default();
                settings.push((key.to_vec(), value.map(<[u8]>::to_vec)));
            } else if let Some((filter, _)) = cut_name(name, FILTER_PREFIX) {
                own.filters.insert(filter.to_vec());
            } else {
                let value = value.unwrap_or_default().to_vec();
                own.settings.insert(name.to_vec(), value);
            }
        }
        self.own = own;
        Ok(())
    }

    /// Reports whether the repository names an ignore file of its own.
    pub fn sets_ignore_file(&self) -> bool {
        self.own.settings.contains_key(IGNORE_SETTING)
    }

    /// Returns the line that says that the attributes file which the repository names is not used,
    /// since the tent does not open it, and nothing otherwise. The line is safe to print.
    pub(super) fn unused_attributes_line(&self) -> Vec<u8> {
        let value = self.own.settings.get(ATTRIBUTES_SETTING);
        let Some(value) = value.filter(|value| !value.is_empty() && *value != b"/dev/null") else {
            return Vec::new();
        };
        let path = match value.strip_prefix(b"~/") {
            Some(in_home) => join(self.list.home.as_bytes(), in_home),
            None if value.starts_with(b"/") => value.clone(),
            None => join(self.top(), value),
        };
        if self.list.reached_by(&path).is_some() {
            return Vec::new();
        }
        format!(
            "tenter: the attributes file {} that the repository's settings name is not used, \
             since this tent does not open it\n",
            escape::text(value)
        )
        .into_bytes()
    }

    /// Returns the content of your own ignore file, and nothing when none counts.
    /// It refuses a file that is reached through a link which an agent could have made.
    /// The words of a refusal are not safe to print.
    pub fn read_ignore_file(&self, yours: &Reader) -> Result<Option<Vec<u8>>, Vec<u8>> {
        yours.read_ignore_file(self.folder.as_path(), &self.list)
    }

    /// Returns the variables that give a commit or tag its author and committer.
    /// For each setting, the value of the repository counts when it has one, and else yours.
    /// The words of a refusal are not safe to print.
    pub fn identity(&self, yours: &Reader) -> Result<Variables, Vec<u8>> {
        let yours = yours.read(self.folder.as_path())?;
        if let Some(unread) = yours.unread {
            return Err(unread);
        }
        let value_of = |name: String| {
            let own = self.own.settings.get(name.as_bytes());
            own.filter(|value| !value.is_empty())
                .or_else(|| yours.settings.get(name.as_bytes()))
        };
        let mut variables = Vec::new();
        for who in ["author", "committer"] {
            for what in ["name", "email"] {
                let value =
                    value_of(format!("{who}.{what}")).or_else(|| value_of(format!("user.{what}")));
                let Some(value) = value else {
                    return Err(format!(
                        "a commit or tag needs the setting user.{what}: someone outside the tent must set it, \
                         as with git config --global user.{what}"
                    )
                    .into_bytes());
                };
                let name = format!("GIT_{who}_{what}").to_ascii_uppercase();
                variables.push((name.into_bytes(), value.clone()));
            }
        }
        Ok(variables)
    }

    /// Returns the settings that a git in a room gets beside the repository's, each with its name and value.
    /// A later one wins over an earlier one, and each wins over the repository's.
    fn settings_for(&self, purpose: Purpose) -> Variables {
        let mut settings = Variables::new();
        if purpose == Purpose::TheCommandOnBoth {
            let files = self.settings_files().into_iter();
            settings.extend(files.map(|file| ("include.path".into(), file)));
        }
        let fixed = FIXED_SETTINGS.iter().chain(&MERGE_SETTINGS);
        settings.extend(fixed.map(|&(name, value)| (name.into(), value.into())));
        // Git would otherwise look for a file of yours in the home folder that the tent has.
        if !self.own.settings.contains_key(ATTRIBUTES_SETTING) {
            settings.push((ATTRIBUTES_SETTING.to_vec(), "/dev/null".into()));
        }
        if purpose == Purpose::TheCommandOnFiles {
            // Git keeps the larger part of a split index in the git folder, where it cannot write.
            settings.push(("core.splitIndex".into(), "false".into()));
        }
        if purpose == Purpose::Question {
            // The real info/attributes lies in the room for questions, so the filters are turned off by their names.
            for filter in &self.own.filters {
                for (key, value) in FILTER_OFF {
                    let name = [b"filter.", filter.as_slice(), b".", key.as_bytes()].concat();
                    settings.push((name, value.into()));
                }
            }
        }
        if self.ignored.is_some() {
            settings.push((IGNORE_SETTING.to_vec(), IGNORE_FILE.to_vec()));
        }
        for hook in self.own.hooks.keys() {
            let name = [HOOK_PREFIX, hook, b".enabled"].concat();
            settings.push((name, "false".into()));
        }
        settings
    }

    /// Returns the variables that a git in a room gets, with its settings among them.
    fn environment(&self, purpose: Purpose) -> Variables {
        let is_moved = purpose == Purpose::TheCommandOnBoth;
        let settings = self.settings_for(purpose);
        let checkout = &self.checkout;
        let top = checkout.folder.as_deref().unwrap_or(&checkout.git_folder);
        let count = settings.len().to_string();
        let [git_folder, common_folder] =
            [&checkout.git_folder, &checkout.common_folder].map(|folder| {
                let path = folder.as_os_str().as_bytes();
                let moved = is_moved.then(|| self.moved(path)).flatten();
                moved.unwrap_or_else(|| path.to_vec())
            });
        let objects = is_moved.then(|| self.real_objects()).flatten();
        let mut variables: Vec<(&str, &[u8])> = vec![
            ("HOME", self.list.home.as_bytes()),
            ("GIT_DIR", &git_folder),
            ("GIT_WORK_TREE", top.as_os_str().as_bytes()),
            ("GIT_COMMON_DIR", &common_folder),
            ("GIT_NO_LAZY_FETCH", b"1"),
            ("GIT_CONFIG_NOSYSTEM", b"1"),
            ("GIT_CONFIG_GLOBAL", b"/dev/null"),
            ("GIT_EDITOR", b":"),
            ("GIT_CONFIG_COUNT", count.as_bytes()),
        ];
        if purpose == Purpose::Question {
            variables.push(("GIT_OPTIONAL_LOCKS", b"0"));
        }
        if let Some(objects) = &objects {
            variables.push(("GIT_ALTERNATE_OBJECT_DIRECTORIES", objects));
        }
        let mut variables: Variables = variables
            .into_iter()
            .map(|(name, value)| (name.into(), value.to_vec()))
            .collect();
        for (number, (name, value)) in settings.into_iter().enumerate() {
            variables.push((format!("GIT_CONFIG_KEY_{number}").into_bytes(), name));
            variables.push((format!("GIT_CONFIG_VALUE_{number}").into_bytes(), value));
        }
        variables
    }

    /// Returns the files with the settings of the repository, at their own paths.
    /// A file that one of them includes by a path of its own is found only from there.
    fn settings_files(&self) -> Vec<Vec<u8>> {
        let checkout = &self.checkout;
        [
            checkout.common_folder.join("config"),
            checkout.git_folder.join("config.worktree"),
        ]
        .map(|file| file.into_os_string().into_encoded_bytes())
        .into()
    }

    /// Returns the folder with the objects at its own path, as git reads it from a variable, when it names others.
    /// Such a name can begin at the folder, and then leads nowhere from another path.
    fn real_objects(&self) -> Option<Vec<u8>> {
        let objects = self.checkout.common_folder.join("objects");
        if !objects.join("info/alternates").exists() {
            return None;
        }
        let mut quoted = vec![b'"'];
        for &byte in objects.as_os_str().as_bytes() {
            if matches!(byte, b'"' | b'\\') {
                quoted.push(b'\\');
            }
            quoted.push(byte);
        }
        quoted.push(b'"');
        Some(quoted)
    }
}

/// Returns the name of the hook or the filter that a setting is about, and what follows that name.
/// A setting that does not begin with the prefix, or has no such name in it, as `hook.enabled`, has none.
pub(super) fn cut_name<'a>(setting: &'a [u8], prefix: &[u8]) -> Option<(&'a [u8], &'a [u8])> {
    let rest = setting.strip_prefix(prefix)?;
    let end = rest.iter().rposition(|&byte| byte == b'.')?;
    Some((&rest[..end], &rest[end + 1..]))
}

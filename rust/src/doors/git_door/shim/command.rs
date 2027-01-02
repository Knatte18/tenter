//! Reads what git was asked for, and finds out whether the lock can be why it failed.

use std::env;
use std::ffi::{OsStr, OsString};
use std::fs;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;
use std::process::{Command, ExitStatus};

use rustix::fs::{Access, access};

use super::REAL_GIT;
use super::words::{Unread, Words};
use crate::doors::git_door::table::{self, Operands};
use crate::list::{GIT_COMMANDS_FILE, OWN_GIT_DOORMAN_FILE};

/// What a name of git begins with when the rest of it is the command.
pub const COMMAND_PREFIX: &[u8] = b"git-";

/// Git's own options that take the next argument as their value.
const VALUE_OPTIONS: [&str; 9] = [
    "-C",
    "-c",
    "--git-dir",
    "--work-tree",
    "--namespace",
    "--config-env",
    "--attr-source",
    "--super-prefix",
    "--shallow-file",
];

/// The commands that change nothing in a git folder. The empty one is git without a command.
const ASKING_WORDS: [&str; 21] = [
    "",
    "status",
    "diff",
    "log",
    "show",
    "grep",
    "blame",
    "ls-files",
    "ls-tree",
    "cat-file",
    "rev-parse",
    "rev-list",
    "merge-base",
    "describe",
    "shortlog",
    "show-ref",
    "for-each-ref",
    "check-ignore",
    "check-attr",
    "help",
    "version",
];

/// The variables that lead git to other folders or files than those it finds itself.
const FOLDER_VARIABLES: [&str; 3] = ["GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"];

/// What git was asked for.
pub struct Asked<'a> {
    /// Those of git itself, which stand before the word.
    pub options: &'a [OsString],
    /// The name of the command, which is empty when there is none.
    pub word: &'a [u8],
    /// Those that stand after the word.
    pub words: &'a [OsString],
    /// Whether an option or a variable leads git to other folders than those it finds itself.
    pub names_folders: bool,
}

impl<'a> Asked<'a> {
    /// Returns the command in the arguments, which begin with the name that git was started by.
    pub fn read(arguments: &'a [OsString]) -> Self {
        let mut asked = Self {
            options: &[],
            word: b"",
            words: &[],
            names_folders: !set_among(&FOLDER_VARIABLES).is_empty(),
        };
        let [name, rest @ ..] = arguments else {
            return asked;
        };
        let name = Path::new(name).file_name().unwrap_or_default().as_bytes();
        if let Some(word) = name.strip_prefix(COMMAND_PREFIX) {
            asked.word = word;
            asked.words = rest;
            return asked;
        }
        let mut at = 0;
        while let Some(option) = rest.get(at) {
            let option = option.as_bytes();
            if !option.starts_with(b"-") {
                asked.options = &rest[..at];
                asked.word = option;
                asked.words = &rest[at + 1..];
                return asked;
            }
            match option.split(|&byte| byte == b'=').next() {
                Some(b"-h" | b"--help" | b"-v" | b"--version") => return asked,
                Some(b"--git-dir" | b"--work-tree") => asked.names_folders = true,
                _ => {}
            }
            at += if is_among(option, &VALUE_OPTIONS) {
                2
            } else {
                1
            };
        }
        asked
    }

    /// Reports whether the command is known to change nothing in a git folder.
    pub fn only_asks(&self) -> bool {
        is_among(self.word, &ASKING_WORDS)
    }

    /// Returns the forms of the command as the doorman knows it that the words `taken` let in.
    pub fn for_doorman(&self, taken: &[&str]) -> Vec<&'static table::Command> {
        let forms = table::Command::named(self.word);
        forms
            .filter(|command| command.is_let_in_by(taken))
            .collect()
    }

    /// Reports whether the command, which has these forms, can only list branches or tags.
    /// One with an option that the door does not know counts as such, since the lock stops it when it does more.
    pub fn only_lists(&self, forms: &[&'static table::Command]) -> bool {
        let can_list = |form: &&table::Command| matches!(form.operands, Operands::NameAndCommit);
        forms.iter().any(can_list)
            && match Words::read(forms, self.words) {
                Ok(read) => read.only_lists(),
                Err(Unread::UnknownOption(_)) => true,
                Err(Unread::Refused(_)) => false,
            }
    }

    /// Reports whether the command is there to show how it is used.
    pub fn asks_for_help(&self) -> bool {
        matches!(self.words, [word] if word == "-h" || word == "--help")
    }

    /// Reports whether the status, which the command ended with, means that it failed.
    pub fn has_failed(&self, status: ExitStatus) -> bool {
        const IS_NOT_SET: i32 = 1;
        let is_answer = self.word == b"config" && status.code() == Some(IS_NOT_SET);
        !status.success() && !is_answer
    }

    /// Reports whether the command works in a repository whose git folder cannot be written.
    pub fn is_locked(&self) -> bool {
        let question = ["rev-parse", "--path-format=absolute", "--git-dir"];
        let arguments = self.options.iter().map(OsString::as_os_str);
        let Some(folder) = ask(arguments.chain(question.map(OsStr::new))) else {
            return false;
        };
        let folder = folder.strip_suffix(b"\n").unwrap_or(&folder);
        access(folder, Access::WRITE_OK).is_err()
    }

    /// Returns the line about why the command failed and what to do instead, in a tent whose door takes
    /// what the words `taken` stand for.
    pub fn advice(&self, taken: &[&str]) -> String {
        let commands = table::commands_among(taken);
        let works = match commands.as_slice() {
            [] => "nothing that changes it works there".to_owned(),
            [one] => format!("of what changes it only git {one} works there"),
            _ => format!(
                "of what changes it only git {} work there",
                table::joined(&commands, "and")
            ),
        };
        let ways = table::ways_round(taken).join(", ");
        let is_known = ask([OsStr::new("--list-cmds=main,others")]).is_none_or(|known| {
            known
                .split(u8::is_ascii_whitespace)
                .any(|name| name == self.word)
        });
        let lacking = table::Command::named(self.word).find(|command| !command.is_let_in_by(taken));
        let more = if let Some(command) = lacking {
            let lacks_first = table::FIRST_WORDS.contains(&command.name);
            let first: &[&str] = if lacks_first {
                &table::FIRST_WORDS
            } else {
                &[]
            };
            let listed = table::in_order(&[taken, &[command.name], first].concat());
            format!(
                " Someone outside can let git {} in for the next tent, with the pack git and the line git: [{}] in the policy.",
                command.name,
                listed.join(", ")
            )
        } else if is_known || commands.is_empty() {
            String::new()
        } else {
            format!(
                " Git has no command of this name: if it is an alias, write {} out.",
                table::joined(&commands, "or")
            )
        };
        format!(
            ".git is locked in the tent, and {works}: {ways}, \
             and ask for anything else to be run outside the tent.{more}"
        )
    }
}

/// Returns the words of the policy for what the git door takes from this tent.
pub fn taken_words() -> Vec<&'static str> {
    // Without the file, git says itself that the folder is locked.
    let content = fs::read(GIT_COMMANDS_FILE).unwrap_or_default();
    let lines: Vec<&[u8]> = content.split(|&byte| byte == b'\n').collect();
    table::in_order(&lines)
}

/// Reports whether a program of the user's own stands in the place of the git doorman for this tent.
pub fn has_own_doorman() -> bool {
    Path::new(OWN_GIT_DOORMAN_FILE).exists()
}

/// Reports whether git takes the text for the name of a commit or of another object.
pub fn names_commit(text: &[u8]) -> bool {
    let question = ["rev-parse", "--verify", "--quiet", "--end-of-options"].map(OsStr::new);
    let words = question.into_iter().chain([OsStr::from_bytes(text)]);
    ask(words).is_some()
}

/// Returns those of the variables that are set.
pub fn set_among(variables: &[&'static str]) -> Vec<&'static str> {
    let is_set = |variable: &&str| env::var_os(variable).is_some();
    variables.iter().copied().filter(is_set).collect()
}

/// Reports whether the text is one of the words.
fn is_among(text: &[u8], words: &[&str]) -> bool {
    words.iter().any(|word| word.as_bytes() == text)
}

/// Returns what the real git writes when it is started with the arguments, and nothing when it fails.
fn ask<'a>(arguments: impl IntoIterator<Item = &'a OsStr>) -> Option<Vec<u8>> {
    let ended = Command::new(REAL_GIT).args(arguments).output().ok()?;
    ended.status.success().then_some(ended.stdout)
}

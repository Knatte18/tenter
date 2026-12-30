//! The one table of the commands and options that the git door takes, the names that a policy lets them in by,
//! and what an agent is told to do where its tent lacks a command.
//!
//! A further command is a row here, and what is new in its work.

/// The words of the policy that a tent has when its policy does not list any.
pub const USUAL_WORDS: [&str; 2] = ["add", "commit"];

/// The commands that no policy can let in, each of which can change what runs outside the tent.
const NEVER_TAKEN: [&str; 14] = [
    "bisect",
    "config",
    "difftool",
    "filter-branch",
    "gc",
    "hook",
    "init",
    "lfs",
    "maintenance",
    "mergetool",
    "remote",
    "repack",
    "submodule",
    "worktree",
];

/// A command that the door takes.
pub struct Command {
    /// The name that git knows the command by.
    pub name: &'static str,
    /// Another name that git has for the same command.
    pub other_name: Option<&'static str>,
    /// The word of the policy that lets the command in.
    pub word: &'static str,
    pub work: Work,
    pub options: &'static [Choice],
    pub leading: Leading,
    /// Options that the door does not take, each group with what to do instead.
    instead: &'static [(&'static [&'static str], &'static str)],
}

/// What a command does.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Work {
    /// Stages files.
    Add,
    /// Makes a commit.
    Commit,
    /// Removes files from the index, and from the project.
    Remove,
    /// Gives files another name.
    Move,
    /// Gives files the content that they have in the index or a commit, there or in the project.
    Restore,
    /// Gives files in the index the content that they have in a commit.
    Unstage,
    /// Gives files in the project, and in the index, the content that they have in the index or a commit.
    CheckOut,
}

/// What can stand before the paths of a command.
#[derive(Clone, Copy)]
pub enum Leading {
    /// Nothing but options.
    Options,
    /// A commit. The command must have paths.
    Commit {
        /// All that the door takes of the command, as it is written.
        form: &'static str,
        /// Whether `--` must stand before the paths.
        needs_separator: bool,
    },
}

/// What an option is for.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Purpose {
    /// Git gets it as it is.
    PassedOn,
    /// Git gets it with `+x` or `-x`.
    Mode,
    /// Its value is a paragraph of the message.
    Message,
    /// Its value is a file with the message.
    MessageFile,
    /// Its value is a file with paths.
    PathFile,
    /// A zero byte ends each path in that file.
    EndsPathsWithZero,
    /// Its value is a commit.
    Source,
}

/// An option that the door takes.
pub struct Choice {
    /// The letter of its short form.
    pub short: Option<char>,
    /// Its long form with the dashes, or its short one when git has no other.
    pub long: &'static str,
    pub purpose: Purpose,
}

impl Choice {
    /// Reports whether a value stands after the option.
    pub fn takes_value(&self) -> bool {
        !matches!(self.purpose, Purpose::PassedOn | Purpose::EndsPathsWithZero)
    }
}

/// Returns an option that git gets as it is.
const fn flag(short: char, long: &'static str) -> Choice {
    choice(Some(short), long, Purpose::PassedOn)
}

/// Returns an option with the purpose given.
const fn choice(short: Option<char>, long: &'static str, purpose: Purpose) -> Choice {
    Choice {
        short,
        long,
        purpose,
    }
}

const PATH_FILE: Choice = choice(None, "--pathspec-from-file", Purpose::PathFile);
const PATHS_END_WITH_ZERO: Choice = choice(None, "--pathspec-file-nul", Purpose::EndsPathsWithZero);

/// The commands that the door takes.
pub const COMMANDS: [Command; 7] = [
    Command {
        name: "add",
        other_name: Some("stage"),
        word: "add",
        work: Work::Add,
        options: &[
            flag('A', "--all"),
            flag('u', "--update"),
            flag('f', "--force"),
            flag('n', "--dry-run"),
            flag('v', "--verbose"),
            flag('N', "--intent-to-add"),
            choice(None, "--chmod", Purpose::Mode),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        leading: Leading::Options,
        instead: &[
            (&["-p", "--patch", "-e", "--edit"], "add whole files"),
            (&["-i", "--interactive"], "name the files"),
        ],
    },
    Command {
        name: "commit",
        other_name: None,
        word: "commit",
        work: Work::Commit,
        options: &[
            choice(Some('m'), "--message", Purpose::Message),
            choice(Some('F'), "--file", Purpose::MessageFile),
            flag('a', "--all"),
            flag('i', "--include"),
            flag('o', "--only"),
            flag('q', "--quiet"),
            flag('s', "--signoff"),
            flag('n', "--no-verify"),
            choice(None, "--no-gpg-sign", Purpose::PassedOn),
            choice(None, "--allow-empty", Purpose::PassedOn),
            choice(None, "--dry-run", Purpose::PassedOn),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        leading: Leading::Options,
        instead: &[
            (&["-p", "--patch"], "commit whole files"),
            (
                &["--amend"],
                "make a new commit, since the door changes none that is there",
            ),
            (&["--no-edit"], "leave it out, and give the message with -m"),
            (&["-e", "--edit"], "give the whole message with -m"),
            (
                &["--author"],
                "leave it out, since a commit has the name in the git settings outside the tent",
            ),
            (&["--trailer"], "write it as the last line of the message"),
        ],
    },
    Command {
        name: "rm",
        other_name: None,
        word: "rm",
        work: Work::Remove,
        options: &[
            flag('r', "-r"),
            flag('f', "--force"),
            flag('q', "--quiet"),
            flag('n', "--dry-run"),
            choice(None, "--cached", Purpose::PassedOn),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        leading: Leading::Options,
        instead: &[],
    },
    Command {
        name: "mv",
        other_name: None,
        word: "mv",
        work: Work::Move,
        options: &[
            flag('f', "--force"),
            flag('k', "-k"),
            flag('n', "--dry-run"),
            flag('v', "--verbose"),
        ],
        leading: Leading::Options,
        instead: &[],
    },
    Command {
        name: "restore",
        other_name: None,
        word: "restore",
        work: Work::Restore,
        options: &[
            flag('S', "--staged"),
            flag('W', "--worktree"),
            choice(Some('s'), "--source", Purpose::Source),
            flag('q', "--quiet"),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        leading: Leading::Options,
        instead: &[(&["-p", "--patch"], "take whole files")],
    },
    Command {
        name: "reset",
        other_name: None,
        word: "restore",
        work: Work::Unstage,
        options: &[flag('q', "--quiet")],
        leading: Leading::Commit {
            form: "git reset [-q] [<commit>] [--] <paths>",
            needs_separator: false,
        },
        instead: &[(&["-p", "--patch"], "take whole files")],
    },
    Command {
        name: "checkout",
        other_name: None,
        word: "restore",
        work: Work::CheckOut,
        options: &[],
        leading: Leading::Commit {
            form: "git checkout [<commit>] -- <paths>",
            needs_separator: true,
        },
        instead: &[(&["-p", "--patch"], "take whole files")],
    },
];

impl Command {
    /// Returns the command that git knows by the name.
    pub fn named(name: &[u8]) -> Option<&'static Self> {
        COMMANDS.iter().find(|one| {
            let names = [Some(one.name), one.other_name];
            names
                .into_iter()
                .flatten()
                .any(|own| own.as_bytes() == name)
        })
    }

    /// Reports whether one of the policy's words lets the command in.
    pub fn is_let_in_by<Word: AsRef<[u8]>>(&self, words: &[Word]) -> bool {
        words
            .iter()
            .any(|word| word.as_ref() == self.word.as_bytes())
    }

    /// Returns what to do instead of an option that the door does not take, when that is known.
    pub fn instead_of(&self, option: &[u8]) -> Option<&'static str> {
        let mut groups = self.instead.iter();
        groups
            .find(|(options, _)| options.iter().any(|one| one.as_bytes() == option))
            .map(|(_, instead)| *instead)
    }

    /// Returns the options that need no text of their own, each as git gets it.
    pub fn plain_options(&self) -> Vec<String> {
        let plain = self.options.iter().flat_map(|one| match one.purpose {
            Purpose::PassedOn => vec![one.long.to_owned()],
            Purpose::Mode => vec![format!("{}=+x", one.long), format!("{}=-x", one.long)],
            _ => Vec::new(),
        });
        plain.collect()
    }

    /// Reports whether the command can be about a commit that the agent names.
    pub fn takes_commit(&self) -> bool {
        matches!(self.leading, Leading::Commit { .. })
            || self
                .options
                .iter()
                .any(|one| one.purpose == Purpose::Source)
    }
}

/// Returns why a policy cannot list the word among the commands of the door, and nothing for one that it can.
pub fn fault_of(word: &str) -> Option<String> {
    let taken = policy_words();
    if taken.contains(&word) {
        return None;
    }
    let taken = joined(&taken, "and");
    if NEVER_TAKEN.contains(&word) {
        return Some(format!(
            "git {word} can change what runs outside the tent, so no policy can let it in: git takes {taken}"
        ));
    }
    Some(format!(
        "the git door knows no command {word}: git takes {taken}"
    ))
}

/// Returns the words that a policy can list.
fn policy_words() -> Vec<&'static str> {
    let mut words: Vec<&str> = COMMANDS.iter().map(|one| one.word).collect();
    words.dedup();
    words
}

/// Returns those of the words that a policy can list, each once and in the order of the table.
pub fn in_order<Word: AsRef<[u8]>>(words: &[Word]) -> Vec<&'static str> {
    let mut known = policy_words();
    known.retain(|one| words.iter().any(|word| word.as_ref() == one.as_bytes()));
    known
}

/// Returns the names as they stand in a sentence, with `last` before the last one.
pub fn joined(names: &[impl AsRef<str>], last: &str) -> String {
    let names: Vec<&str> = names.iter().map(AsRef::as_ref).collect();
    match names.as_slice() {
        [] => String::new(),
        [one] => (*one).to_owned(),
        [first @ .., end] => format!("{} {last} {end}", first.join(", ")),
    }
}

/// Returns how to undo a change in a tent with these words of the policy.
/// It also says what to use for the commands that the tent lacks and that a plain program can do the work of.
pub fn ways_round(words: &[&str]) -> Vec<String> {
    let undo = if words.contains(&"restore") {
        "undo a change with git restore <file>"
    } else {
        "undo a change with git show HEAD:<file> > <file>"
    };
    let mut plain = vec!["rm", "mv"];
    plain.retain(|program| !words.contains(program));
    let mut ways = vec![undo.to_owned()];
    if !plain.is_empty() {
        let lacking: Vec<String> = plain.iter().map(|name| format!("git {name}")).collect();
        let (plain, lacking) = (joined(&plain, "or"), joined(&lacking, "or"));
        ways.push(format!("use {plain} in place of {lacking}"));
    }
    ways
}

//! The one table of the commands and options that the git door takes, the names that a policy lets them in by,
//! and what an agent is told to do where its tent lacks a command.
//!
//! A further command is a row here, and what is new in its work.

/// The words that are proposed for a policy that lists none, since a commit mostly needs both.
/// No tent has them before its policy lists them.
pub const FIRST_WORDS: [&str; 2] = ["add", "commit"];

/// The word of the policy that lets `git push` send to a main branch too. It lets in no command by itself.
pub const PUSH_MAIN: &str = "push-main";

/// The one remote that the door pushes to.
pub const REMOTE: &str = "origin";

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

/// A command that the door takes, or one of the two forms of a command that is about paths or about a commit.
/// The form with paths stands first.
pub struct Command {
    /// The name that git knows the command by.
    pub name: &'static str,
    /// Another name that git has for the same command.
    pub other_name: Option<&'static str>,
    /// The words of the policy that let the command in, each of them alone.
    pub words: &'static [&'static str],
    pub work: Work,
    pub options: &'static [Choice],
    pub operands: Operands,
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
    /// Moves the checked-out branch to a commit, and the index and the files with it when asked to.
    Reset,
    /// Checks out a branch, which can be a new one, or a commit.
    GoTo,
    /// Makes a branch.
    Branch,
    /// Makes a tag.
    Tag,
    /// Makes the change of a commit once more.
    Pick,
    /// Takes the change of a commit back.
    Revert,
    /// Removes the files that git does not know.
    Clean,
    /// Moves the checked-out branch forward to another commit.
    Merge,
    /// Sends the checked-out branch to the address that the repository has.
    Push,
}

/// What stands after the options of a command.
#[derive(Clone, Copy)]
pub enum Operands {
    /// Any number of paths.
    Paths,
    /// Paths, of which there must be one, and a commit before them when one is named.
    CommitAndPaths {
        /// All that the door takes of the command, as it is written.
        form: &'static str,
        /// Whether `--` must stand before the paths.
        needs_separator: bool,
    },
    /// At most one commit, or a branch that stands for one.
    Commit,
    /// A new name, and the commit that gets it when one is named.
    NameAndCommit,
    /// Nothing, or the remote and the branch that is checked out.
    RemoteAndBranch {
        /// All that the door takes of the command, as it is written.
        form: &'static str,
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
    /// Its value is the name of a branch to make.
    NewName,
    /// It makes the command list something and change nothing.
    Listing,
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
        !matches!(
            self.purpose,
            Purpose::PassedOn | Purpose::EndsPathsWithZero | Purpose::Listing
        )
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

/// Returns an option without a short form that git gets as it is.
const fn long_flag(long: &'static str) -> Choice {
    choice(None, long, Purpose::PassedOn)
}

const PATH_FILE: Choice = choice(None, "--pathspec-from-file", Purpose::PathFile);
const PATHS_END_WITH_ZERO: Choice = choice(None, "--pathspec-file-nul", Purpose::EndsPathsWithZero);

/// Options that the door does not take, with what to do instead.
type Instead = (&'static [&'static str], &'static str);

const WHOLE_FILES: Instead = (&["-p", "--patch"], "take whole files");
const LEAVE_OUT: &str = "leave it out";
const DONE_OUTSIDE: &str = "have it done outside the tent";
const NEW_NAME: &str = "make a branch with a new name";
const IN_THE_SETTINGS: &str =
    "it changes the settings of the repository, so have it done outside the tent";
const NEVER_SIGNED: &str = "leave it out, since the door never signs with your key";
const REAL_MERGE: &str = "have a merge that is more than --ff-only done outside the tent";
const COMMIT_ONCE_STAGED: &str = "make the commit with git commit -m once the files are staged";

/// What a tent that has `git reset` does instead of giving a merge up with git's own option for that.
const GIVE_UP_WITH_RESET: &str = "give the merge up with git reset --hard, which also drops every other change that is in no commit";

/// What going to a branch or commit does not take, whatever the command for it is called.
const NOT_WHEN_GOING: [Instead; 4] = [
    (
        &["--ignore-other-worktrees"],
        "make a branch of your own, since another worktree has that one",
    ),
    (&["-t", "--track"], IN_THE_SETTINGS),
    (&["--orphan"], "make a branch that starts from a commit"),
    (&["-m", "--merge", "--conflict"], "commit the changes first"),
];

/// What taking over or back the change of a commit does not take.
const NOT_WHEN_PICKING: [Instead; 5] = [
    (&["--continue"], COMMIT_ONCE_STAGED),
    (
        &["--abort", "--skip"],
        "forget the commit with --quit, which leaves the files as they are",
    ),
    (&["-S", "--gpg-sign"], NEVER_SIGNED),
    (
        &["-m", "--mainline"],
        "the door takes only a commit with one parent, so have it done outside the tent",
    ),
    (
        &["-e", "--edit", "-X", "--strategy", "--strategy-option"],
        LEAVE_OUT,
    ),
];

/// The commands that the door takes.
pub const COMMANDS: [Command; 17] = [
    Command {
        name: "add",
        other_name: Some("stage"),
        words: &["add"],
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
        operands: Operands::Paths,
        instead: &[
            (&["-p", "--patch", "-e", "--edit"], "add whole files"),
            (&["-i", "--interactive"], "name the files"),
        ],
    },
    Command {
        name: "commit",
        other_name: None,
        words: &["commit"],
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
            long_flag("--no-gpg-sign"),
            long_flag("--allow-empty"),
            long_flag("--dry-run"),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        operands: Operands::Paths,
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
        words: &["rm"],
        work: Work::Remove,
        options: &[
            flag('r', "-r"),
            flag('f', "--force"),
            flag('q', "--quiet"),
            flag('n', "--dry-run"),
            long_flag("--cached"),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        operands: Operands::Paths,
        instead: &[],
    },
    Command {
        name: "mv",
        other_name: None,
        words: &["mv"],
        work: Work::Move,
        options: &[
            flag('f', "--force"),
            flag('k', "-k"),
            flag('n', "--dry-run"),
            flag('v', "--verbose"),
        ],
        operands: Operands::Paths,
        instead: &[],
    },
    Command {
        name: "restore",
        other_name: None,
        words: &["restore"],
        work: Work::Restore,
        options: &[
            flag('S', "--staged"),
            flag('W', "--worktree"),
            choice(Some('s'), "--source", Purpose::Source),
            flag('q', "--quiet"),
            PATH_FILE,
            PATHS_END_WITH_ZERO,
        ],
        operands: Operands::Paths,
        instead: &[WHOLE_FILES],
    },
    Command {
        name: "reset",
        other_name: None,
        words: &["restore", "reset"],
        work: Work::Unstage,
        options: &[flag('q', "--quiet")],
        operands: Operands::CommitAndPaths {
            form: "git reset [-q] [<commit>] [--] <paths>",
            needs_separator: false,
        },
        instead: &[WHOLE_FILES],
    },
    Command {
        name: "reset",
        other_name: None,
        words: &["reset"],
        work: Work::Reset,
        options: &[
            long_flag("--soft"),
            long_flag("--mixed"),
            long_flag("--hard"),
            flag('q', "--quiet"),
        ],
        operands: Operands::Commit,
        instead: &[
            WHOLE_FILES,
            (
                &["--merge", "--keep"],
                "commit the changes first, and use --hard",
            ),
        ],
    },
    Command {
        name: "checkout",
        other_name: None,
        words: &["restore", "checkout"],
        work: Work::CheckOut,
        options: &[flag('q', "--quiet")],
        operands: Operands::CommitAndPaths {
            form: "git checkout [-q] [<commit>] -- <paths>",
            needs_separator: true,
        },
        instead: &[WHOLE_FILES],
    },
    Command {
        name: "checkout",
        other_name: None,
        words: &["checkout"],
        work: Work::GoTo,
        options: &[
            choice(Some('b'), "-b", Purpose::NewName),
            flag('f', "--force"),
            long_flag("--detach"),
            long_flag("--no-track"),
            flag('q', "--quiet"),
        ],
        operands: Operands::Commit,
        instead: &[
            WHOLE_FILES,
            (&["-B"], NEW_NAME),
            NOT_WHEN_GOING[0],
            NOT_WHEN_GOING[1],
            NOT_WHEN_GOING[2],
            NOT_WHEN_GOING[3],
        ],
    },
    Command {
        name: "switch",
        other_name: None,
        words: &["switch"],
        work: Work::GoTo,
        options: &[
            choice(Some('c'), "--create", Purpose::NewName),
            flag('f', "--force"),
            long_flag("--detach"),
            long_flag("--no-track"),
            flag('q', "--quiet"),
        ],
        operands: Operands::Commit,
        instead: &[
            (&["-C", "--force-create"], NEW_NAME),
            NOT_WHEN_GOING[0],
            NOT_WHEN_GOING[1],
            NOT_WHEN_GOING[2],
            NOT_WHEN_GOING[3],
        ],
    },
    Command {
        name: "branch",
        other_name: None,
        words: &["branch"],
        work: Work::Branch,
        options: &[
            choice(Some('l'), "--list", Purpose::Listing),
            choice(Some('a'), "--all", Purpose::Listing),
            choice(Some('r'), "--remotes", Purpose::Listing),
            choice(Some('v'), "--verbose", Purpose::Listing),
            choice(None, "--show-current", Purpose::Listing),
            choice(None, "--contains", Purpose::Listing),
            long_flag("--no-track"),
        ],
        operands: Operands::NameAndCommit,
        instead: &[
            (&["-m", "-M", "--move", "-c", "-C", "--copy"], NEW_NAME),
            (&["-d", "-D", "--delete", "-f", "--force"], DONE_OUTSIDE),
            (
                &[
                    "-u",
                    "--set-upstream-to",
                    "--unset-upstream",
                    "-t",
                    "--track",
                    "--edit-description",
                ],
                IN_THE_SETTINGS,
            ),
            (
                &["-q", "--quiet", "--create-reflog", "--recurse-submodules"],
                LEAVE_OUT,
            ),
        ],
    },
    Command {
        name: "tag",
        other_name: None,
        words: &["tag"],
        work: Work::Tag,
        options: &[
            flag('a', "--annotate"),
            choice(Some('m'), "--message", Purpose::Message),
            choice(Some('F'), "--file", Purpose::MessageFile),
            choice(Some('l'), "--list", Purpose::Listing),
            choice(Some('n'), "-n", Purpose::Listing),
        ],
        operands: Operands::NameAndCommit,
        instead: &[
            (&["-s", "--sign", "-u", "--local-user"], NEVER_SIGNED),
            (&["-f", "--force", "-d", "--delete"], DONE_OUTSIDE),
            (&["-e", "--edit"], "give the whole message with -m"),
            (
                &["--no-sign", "--cleanup", "--trailer", "--create-reflog"],
                LEAVE_OUT,
            ),
        ],
    },
    Command {
        name: "revert",
        other_name: None,
        words: &["revert"],
        work: Work::Revert,
        options: &[
            long_flag("--no-edit"),
            flag('n', "--no-commit"),
            long_flag("--quit"),
        ],
        operands: Operands::Commit,
        instead: &NOT_WHEN_PICKING,
    },
    Command {
        name: "cherry-pick",
        other_name: None,
        words: &["cherry-pick"],
        work: Work::Pick,
        options: &[
            flag('x', "-x"),
            flag('n', "--no-commit"),
            long_flag("--quit"),
        ],
        operands: Operands::Commit,
        instead: &NOT_WHEN_PICKING,
    },
    Command {
        name: "clean",
        other_name: None,
        words: &["clean"],
        work: Work::Clean,
        options: &[
            flag('f', "--force"),
            flag('n', "--dry-run"),
            flag('q', "--quiet"),
        ],
        operands: Operands::Paths,
        instead: &[
            (&["-d"], "name the folder, as in git clean -f -- <folder>"),
            (
                &["-x", "-X"],
                "remove the ignored files with rm, by their names",
            ),
            (&["-i", "--interactive"], "look with -n, and name the files"),
        ],
    },
    Command {
        name: "merge",
        other_name: None,
        words: &["merge"],
        work: Work::Merge,
        options: &[long_flag("--ff-only"), flag('q', "--quiet")],
        operands: Operands::Commit,
        instead: &[
            (&["--continue"], COMMIT_ONCE_STAGED),
            (&["--abort", "--quit"], DONE_OUTSIDE),
            (
                &[
                    "--ff",
                    "--no-ff",
                    "--squash",
                    "--commit",
                    "--no-commit",
                    "-m",
                    "-F",
                    "--file",
                    "-e",
                    "--edit",
                    "--no-edit",
                    "-s",
                    "--strategy",
                    "-X",
                    "--strategy-option",
                    "-S",
                    "--gpg-sign",
                    "--autostash",
                    "--allow-unrelated-histories",
                ],
                REAL_MERGE,
            ),
        ],
    },
    Command {
        name: "push",
        other_name: None,
        words: &["push"],
        work: Work::Push,
        options: &[flag('u', "--set-upstream")],
        operands: Operands::RemoteAndBranch {
            form: "git push, git push origin <branch> and git push -u origin <branch>",
        },
        instead: &[
            (
                &["-f", "--force", "--force-with-lease", "--force-if-includes"],
                "make a new commit on top, since the door never pushes with force",
            ),
            (&["-d", "--delete", "--prune", "--mirror"], DONE_OUTSIDE),
            (
                &["--all", "--branches", "--tags", "--follow-tags"],
                "the door sends only the branch that is checked out, so have the rest pushed outside the tent",
            ),
            (&["--signed"], NEVER_SIGNED),
            (
                &["--no-verify", "-q", "--quiet", "-v", "--verbose"],
                LEAVE_OUT,
            ),
        ],
    },
];

impl Command {
    /// Returns the command that git knows by the name, once for each form that the door has a row for.
    pub fn named(name: &[u8]) -> impl Iterator<Item = &'static Self> {
        COMMANDS.iter().filter(move |one| {
            let names = [Some(one.name), one.other_name];
            names
                .into_iter()
                .flatten()
                .any(|own| own.as_bytes() == name)
        })
    }

    /// Returns the command with git's own name for it, in the form that has paths or in the one that has none.
    /// A command of one form has that one.
    pub fn in_form(name: &str, has_paths: bool) -> Option<&'static Self> {
        let forms = || COMMANDS.iter().filter(move |one| one.name == name);
        forms()
            .find(|one| one.takes_paths() == has_paths)
            .or_else(|| forms().next())
    }

    /// Reports whether one of the policy's words lets the command in.
    pub fn is_let_in_by<Word: AsRef<[u8]>>(&self, words: &[Word]) -> bool {
        let mut own = self.words.iter();
        own.any(|own| words.iter().any(|word| word.as_ref() == own.as_bytes()))
    }

    /// Returns what to do instead of an option that the door does not take, when that is known,
    /// in a tent that has the words `taken` of the policy.
    pub fn instead_of(&self, option: &[u8], taken: &[&str]) -> Option<&'static str> {
        if self.work == Work::Merge && option == b"--abort" && taken.contains(&"reset") {
            return Some(GIVE_UP_WITH_RESET);
        }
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
        !matches!(self.operands, Operands::Paths) || self.has_option_for(Purpose::Source)
    }

    /// Reports whether the command can be about paths.
    pub fn takes_paths(&self) -> bool {
        matches!(
            self.operands,
            Operands::Paths | Operands::CommitAndPaths { .. }
        )
    }

    /// Reports whether the command can make a branch or a tag with a name that the agent gives.
    pub fn takes_new_name(&self) -> bool {
        matches!(self.operands, Operands::NameAndCommit) || self.has_option_for(Purpose::NewName)
    }

    /// Reports whether the command makes something that has the name of whoever makes it.
    pub fn has_author(&self) -> bool {
        matches!(
            self.work,
            Work::Commit | Work::Tag | Work::Pick | Work::Revert
        )
    }

    /// Reports whether one of the options has the purpose.
    fn has_option_for(&self, purpose: Purpose) -> bool {
        self.options.iter().any(|one| one.purpose == purpose)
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
    let mut words = Vec::new();
    for word in COMMANDS.iter().flat_map(|one| one.words) {
        if !words.contains(word) {
            words.push(*word);
        }
    }
    words.push(PUSH_MAIN);
    words
}

/// Returns those of the words of a policy that each stand for a command, in the order that they have.
pub fn commands_among<'a>(words: &[&'a str]) -> Vec<&'a str> {
    let mut commands = words.to_vec();
    commands.retain(|word| *word != PUSH_MAIN);
    commands
}

/// Returns those of the words that a policy can list, each once and in the order of the table.
pub fn in_order<Word: AsRef<[u8]>>(words: &[Word]) -> Vec<&'static str> {
    let mut known = policy_words();
    known.retain(|one| words.iter().any(|word| word.as_ref() == one.as_bytes()));
    known
}

/// Returns the words that a policy can list beside those given, in the order of the table.
pub fn words_beside(words: &[&str]) -> Vec<&'static str> {
    let mut others = policy_words();
    others.retain(|one| !words.contains(one));
    others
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
    } else if words.contains(&"checkout") {
        "undo a change with git checkout -- <file>"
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

//! Reads the words that stand after add or commit on a command line, and knows which options the git door takes.

use std::ffi::{OsStr, OsString};
use std::os::unix::ffi::OsStrExt;

use crate::escape;
use crate::refusal::Refusal;

/// A command that the git guard runs.
#[derive(Clone, Copy)]
pub enum GuardCommand {
    Add,
    Commit,
}

/// What an option is for.
#[derive(Clone, Copy)]
enum Purpose {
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
}

/// An option that the door takes.
struct Taken {
    /// The letter of its short form.
    short: Option<char>,
    /// Its long form, with the dashes.
    long: &'static str,
    purpose: Purpose,
}

/// Returns an option that git gets as it is.
const fn flag(short: Option<char>, long: &'static str) -> Taken {
    taken(short, long, Purpose::PassedOn)
}

/// Returns an option with the purpose given.
const fn taken(short: Option<char>, long: &'static str, purpose: Purpose) -> Taken {
    Taken {
        short,
        long,
        purpose,
    }
}

/// The options that only add has.
const ADD_OPTIONS: &[Taken] = &[
    flag(Some('A'), "--all"),
    flag(Some('u'), "--update"),
    flag(Some('f'), "--force"),
    flag(Some('n'), "--dry-run"),
    flag(Some('v'), "--verbose"),
    flag(Some('N'), "--intent-to-add"),
    taken(None, "--chmod", Purpose::Mode),
];

/// The options that only commit has.
const COMMIT_OPTIONS: &[Taken] = &[
    taken(Some('m'), "--message", Purpose::Message),
    taken(Some('F'), "--file", Purpose::MessageFile),
    flag(Some('a'), "--all"),
    flag(Some('i'), "--include"),
    flag(Some('o'), "--only"),
    flag(Some('q'), "--quiet"),
    flag(Some('s'), "--signoff"),
    flag(Some('n'), "--no-verify"),
    flag(None, "--no-gpg-sign"),
    flag(None, "--allow-empty"),
    flag(None, "--dry-run"),
];

/// The options for a file with paths, which both commands have.
const PATH_OPTIONS: &[Taken] = &[
    taken(None, "--pathspec-from-file", Purpose::PathFile),
    taken(None, "--pathspec-file-nul", Purpose::EndsPathsWithZero),
];

impl GuardCommand {
    /// Returns the name that git knows the command by.
    pub fn name(self) -> &'static str {
        match self {
            Self::Add => "add",
            Self::Commit => "commit",
        }
    }

    /// Returns the options of the command that the door takes.
    fn options(self) -> impl Iterator<Item = &'static Taken> {
        let own = match self {
            Self::Add => ADD_OPTIONS,
            Self::Commit => COMMIT_OPTIONS,
        };
        own.iter().chain(PATH_OPTIONS)
    }

    /// Returns what to do instead of an option that the door does not take, when that is known.
    fn instead_of(self, option: &[u8]) -> Option<&'static str> {
        let instead = match (self, option) {
            (Self::Add, b"-p" | b"--patch" | b"-e" | b"--edit") => "add whole files",
            (Self::Add, b"-i" | b"--interactive") => "name the files",
            (Self::Commit, b"-p" | b"--patch") => "commit whole files",
            (Self::Commit, b"--amend") => {
                "make a new commit, since the door changes none that is there"
            }
            (Self::Commit, b"--no-edit") => "leave it out, and give the message with -m",
            (Self::Commit, b"-e" | b"--edit") => "give the whole message with -m",
            (Self::Commit, b"--author") => {
                "leave it out, since a commit has the name in the git settings outside the tent"
            }
            (Self::Commit, b"--trailer") => "write it as the last line of the message",
            _ => return None,
        };
        Some(instead)
    }

    /// Returns the refusal of an option that the door does not take.
    fn refuse(self, option: &[u8]) -> Refusal {
        let refused = format!(
            "the git door does not take git {} {}",
            self.name(),
            escape::text(option)
        );
        if let Some(instead) = self.instead_of(option) {
            return Refusal::because(&refused, instead);
        }
        let taken: Vec<String> = self
            .options()
            .flat_map(|one| {
                let short = one.short.map(|letter| format!("-{letter}"));
                short.into_iter().chain([one.long.to_owned()])
            })
            .collect();
        Refusal::because(&refused, format!("it takes {}", taken.join(", ")))
    }
}

/// What the words after a command ask for.
pub struct Words<'a> {
    pub command: GuardCommand,
    /// The options without a text of their own, each in its long form.
    pub options: Vec<String>,
    /// The paragraphs of the message.
    pub messages: Vec<&'a [u8]>,
    /// The file with the message, where `-` is standard input. There is none beside `messages`.
    pub message_file: Option<&'a OsStr>,
    /// Empty when there is a `path_file`.
    pub paths: Vec<&'a [u8]>,
    /// The file with the paths, where `-` is standard input.
    pub path_file: Option<&'a OsStr>,
    /// Whether a zero byte ends each path in `path_file`, and not a line break.
    pub has_zero_bytes: bool,
}

impl<'a> Words<'a> {
    /// Reads the words after the command as git would.
    /// It refuses what the door does not take, and says what to do instead.
    pub fn read(command: GuardCommand, words: &'a [OsString]) -> Result<Self, Refusal> {
        let mut read = Self {
            command,
            options: Vec::new(),
            messages: Vec::new(),
            message_file: None,
            paths: Vec::new(),
            path_file: None,
            has_zero_bytes: false,
        };
        let mut words = words.iter().map(|word| word.as_bytes());
        while let Some(word) = words.next() {
            match word {
                b"--" => read.paths.extend(words.by_ref()),
                [b'-', b'-', ..] => read.take_long(word, &mut words)?,
                [b'-', letters @ ..] if !letters.is_empty() => {
                    read.take_short(letters, &mut words)?;
                }
                _ => read.paths.push(word),
            }
        }
        read.check()?;
        Ok(read)
    }

    /// Takes in the option in its long form that `word` holds, with its value from there or from `words`.
    fn take_long(
        &mut self,
        word: &'a [u8],
        words: &mut impl Iterator<Item = &'a [u8]>,
    ) -> Result<(), Refusal> {
        let end = word.iter().position(|&byte| byte == b'=');
        let name = &word[..end.unwrap_or(word.len())];
        let given = end.map(|end| &word[end + 1..]);
        let mut options = self.command.options();
        let Some(taken) = options.find(|one| one.long.as_bytes() == name) else {
            return Err(self.command.refuse(name));
        };
        let value = match (taken.takes_value(), given) {
            (false, None) => b"",
            (false, Some(_)) => {
                let reason = format!("the option {} takes no value", taken.long);
                return Err(Refusal::new(reason));
            }
            (true, Some(value)) => value,
            (true, None) => next_value(taken.long, words)?,
        };
        self.take(taken, value)
    }

    /// Takes in the options that the letters stand for. The value of the last can stand in `words`.
    fn take_short(
        &mut self,
        letters: &'a [u8],
        words: &mut impl Iterator<Item = &'a [u8]>,
    ) -> Result<(), Refusal> {
        for (at, &letter) in letters.iter().enumerate() {
            let mut options = self.command.options();
            let Some(taken) = options.find(|one| one.short == Some(char::from(letter))) else {
                return Err(self.command.refuse(&[b'-', letter]));
            };
            if !taken.takes_value() {
                self.take(taken, b"")?;
                continue;
            }
            let value = match &letters[at + 1..] {
                b"" => next_value(&format!("-{}", char::from(letter)), words)?,
                rest => rest,
            };
            return self.take(taken, value);
        }
        Ok(())
    }

    /// Takes in one option. The value is empty when it has none.
    fn take(&mut self, taken: &Taken, value: &'a [u8]) -> Result<(), Refusal> {
        match taken.purpose {
            Purpose::PassedOn => self.options.push(taken.long.to_owned()),
            Purpose::Mode => {
                let mode = match value {
                    b"+x" => "+x",
                    b"-x" => "-x",
                    _ => {
                        let reason = format!("the option {} takes +x or -x", taken.long);
                        return Err(Refusal::new(reason));
                    }
                };
                self.options.push(format!("{}={mode}", taken.long));
            }
            Purpose::Message => self.messages.push(value),
            Purpose::MessageFile => self.message_file = Some(file_name(taken, value)?),
            Purpose::PathFile => self.path_file = Some(file_name(taken, value)?),
            Purpose::EndsPathsWithZero => self.has_zero_bytes = true,
        }
        Ok(())
    }

    /// Refuses options that git does not take together.
    fn check(&self) -> Result<(), Refusal> {
        let reason = if !self.messages.is_empty() && self.message_file.is_some() {
            "the options -m and -F cannot be used together"
        } else if !self.paths.is_empty() && self.path_file.is_some() {
            "the option --pathspec-from-file cannot be used together with paths"
        } else if self.has_zero_bytes && self.path_file.is_none() {
            "the option --pathspec-file-nul needs --pathspec-from-file"
        } else {
            return Ok(());
        };
        Err(Refusal::new(reason))
    }
}

impl Taken {
    /// Reports whether a value stands after the option.
    fn takes_value(&self) -> bool {
        !matches!(self.purpose, Purpose::PassedOn | Purpose::EndsPathsWithZero)
    }
}

/// Returns the next of the words as the value of the option, whose name must be safe to print.
fn next_value<'a>(
    option: &str,
    words: &mut impl Iterator<Item = &'a [u8]>,
) -> Result<&'a [u8], Refusal> {
    let missing = || Refusal::new(format!("the option {option} needs a value"));
    words.next().ok_or_else(missing)
}

/// Returns the value of an option that takes the name of a file.
fn file_name<'a>(taken: &Taken, value: &'a [u8]) -> Result<&'a OsStr, Refusal> {
    if value.is_empty() {
        let reason = format!("the option {} needs the name of a file", taken.long);
        return Err(Refusal::new(reason));
    }
    Ok(OsStr::from_bytes(value))
}

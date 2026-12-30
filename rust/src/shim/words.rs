//! Reads the words that stand after a command of the git door on a command line.

use std::ffi::{OsStr, OsString};
use std::fs;
use std::os::unix::ffi::OsStrExt;

use super::command::names_commit;
use crate::door::{Choice, Command, Leading, Purpose};
use crate::escape;
use crate::refusal::Refusal;

/// What the words after a command ask for.
pub struct Words<'a> {
    pub command: &'static Command,
    /// The options without a text of their own, each as git gets it.
    pub options: Vec<String>,
    /// The paragraphs of the message.
    pub messages: Vec<&'a [u8]>,
    /// The file with the message, where `-` is standard input. There is none beside `messages`.
    pub message_file: Option<&'a OsStr>,
    /// The commit that the files get their content from, when one is named.
    pub source: Option<&'a [u8]>,
    /// Empty when there is a `path_file`.
    pub paths: Vec<&'a [u8]>,
    /// The file with the paths, where `-` is standard input.
    pub path_file: Option<&'a OsStr>,
    /// Whether a zero byte ends each path in `path_file`, and not a line break.
    pub has_zero_bytes: bool,
}

impl<'a> Words<'a> {
    /// Reads the words after the command as git would, in the folder that the command works in.
    /// It refuses what the door does not take, and says what to do instead.
    pub fn read(command: &'static Command, words: &'a [OsString]) -> Result<Self, Refusal> {
        let mut read = Self {
            command,
            options: Vec::new(),
            messages: Vec::new(),
            message_file: None,
            source: None,
            paths: Vec::new(),
            path_file: None,
            has_zero_bytes: false,
        };
        // How many words stand before the `--`, when there is one.
        let mut before = None;
        let mut words = words.iter().map(|word| word.as_bytes());
        while let Some(word) = words.next() {
            match word {
                b"--" => {
                    before = Some(read.paths.len());
                    read.paths.extend(words.by_ref());
                }
                [b'-', b'-', ..] => read.take_long(word, &mut words)?,
                [b'-', letters @ ..] if !letters.is_empty() => {
                    read.take_short(letters, &mut words)?;
                }
                _ => read.paths.push(word),
            }
        }
        read.take_leading_commit(before)?;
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
        let mut options = self.command.options.iter();
        let Some(taken) = options.find(|one| one.long.as_bytes() == name) else {
            return Err(refuse(self.command, name));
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
            let mut options = self.command.options.iter();
            let Some(taken) = options.find(|one| one.short == Some(char::from(letter))) else {
                return Err(refuse(self.command, &[b'-', letter]));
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
    fn take(&mut self, taken: &Choice, value: &'a [u8]) -> Result<(), Refusal> {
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
            Purpose::Source => self.source = Some(value),
        }
        Ok(())
    }

    /// Takes the commit that stands first out of the paths, for a command that has it there.
    /// `before` is how many of the paths stand before a `--`, when there is one.
    /// It refuses a form of the command that is about no paths, and says what is missing.
    fn take_leading_commit(&mut self, before: Option<usize>) -> Result<(), Refusal> {
        let Leading::Commit {
            form,
            needs_separator,
        } = self.command.leading
        else {
            return Ok(());
        };
        let lacking = |what: &str| Refusal::new(format!("the git door takes only {form}: {what}"));
        let has_commit = match (before, self.paths.first()) {
            (Some(0), _) | (None, None) => false,
            (Some(1), _) => true,
            (Some(_), _) => return Err(lacking("only one commit can stand before the --")),
            (None, _) if needs_separator => {
                return Err(lacking("the -- before the paths is missing"));
            }
            (None, Some(first)) => {
                let is_commit = names_commit(first);
                if is_commit && fs::symlink_metadata(OsStr::from_bytes(first)).is_ok() {
                    let what = format!(
                        "{} is both a commit and a file, so write -- before the paths",
                        escape::text(first)
                    );
                    return Err(lacking(&what));
                }
                is_commit
            }
        };
        if has_commit {
            self.source = Some(self.paths.remove(0));
        }
        if self.paths.is_empty() {
            return Err(lacking("the paths are missing"));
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

/// Returns the refusal of an option that the door does not take with the command.
fn refuse(command: &Command, option: &[u8]) -> Refusal {
    let refused = format!(
        "the git door does not take git {} {}",
        command.name,
        escape::text(option)
    );
    if let Some(instead) = command.instead_of(option) {
        return Refusal::because(&refused, instead);
    }
    if let Leading::Commit { form, .. } = command.leading {
        return Refusal::because(&refused, format!("it takes only {form}"));
    }
    let mut taken = Vec::new();
    for one in command.options {
        taken.extend(one.short.map(|letter| format!("-{letter}")));
        taken.push(one.long.to_owned());
    }
    // An option without a long form is listed by its short one alone.
    taken.dedup();
    Refusal::because(&refused, format!("it takes {}", taken.join(", ")))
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
fn file_name<'a>(taken: &Choice, value: &'a [u8]) -> Result<&'a OsStr, Refusal> {
    if value.is_empty() {
        let reason = format!("the option {} needs the name of a file", taken.long);
        return Err(Refusal::new(reason));
    }
    Ok(OsStr::from_bytes(value))
}

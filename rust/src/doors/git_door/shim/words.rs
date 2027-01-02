//! Reads the words that stand after a command of the git door on a command line.

use std::ffi::{OsStr, OsString};
use std::fs;
use std::os::unix::ffi::OsStrExt;

use super::command::{names_commit, taken_words};
use crate::doors::git_door::table::{Choice, Command, Operands, Purpose, REMOTE};
use crate::escape;
use crate::refusal::Refusal;

/// What the words after a command ask for.
pub struct Words<'a> {
    /// The forms of the command that the tent has.
    forms: Vec<&'static Command>,
    /// The one of the forms that the words are for.
    pub command: &'static Command,
    /// The options without a text of their own, each as git gets it.
    pub options: Vec<String>,
    /// The paragraphs of the message.
    pub messages: Vec<&'a [u8]>,
    /// The file with the message, where `-` is standard input. There is none beside `messages`.
    pub message_file: Option<&'a OsStr>,
    /// The commit or branch that the command is about, when one is named.
    pub source: Option<&'a [u8]>,
    /// The name of the branch or tag to make, when one is given.
    pub new_name: Option<&'a [u8]>,
    /// Whether an option makes the command list something and change nothing.
    has_listing: bool,
    /// Empty when there is a `path_file`.
    pub paths: Vec<&'a [u8]>,
    /// The file with the paths, where `-` is standard input.
    pub path_file: Option<&'a OsStr>,
    /// Whether a zero byte ends each path in `path_file`, and not a line break.
    pub has_zero_bytes: bool,
}

/// Why the door does not take the words after a command.
pub enum Unread {
    /// They hold an option that the door does not know, so nothing is known of what it does.
    UnknownOption(Refusal),
    Refused(Refusal),
}

impl From<Refusal> for Unread {
    fn from(refusal: Refusal) -> Self {
        Self::Refused(refusal)
    }
}

impl From<Unread> for Refusal {
    fn from(unread: Unread) -> Self {
        match unread {
            Unread::UnknownOption(refusal) | Unread::Refused(refusal) => refusal,
        }
    }
}

impl<'a> Words<'a> {
    /// Reads the words after the command as git would, in the folder that the command works in.
    /// `forms` are those of the command that the tent has, at least one, as they stand in the table of the door.
    /// It refuses what the door does not take, and says what to do instead.
    pub fn read(forms: &[&'static Command], words: &'a [OsString]) -> Result<Self, Unread> {
        let mut read = Self {
            forms: forms.to_vec(),
            command: forms.last().expect("a command has a form"),
            options: Vec::new(),
            messages: Vec::new(),
            message_file: None,
            source: None,
            new_name: None,
            has_listing: false,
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
        read.choose_form(before)?;
        read.take_operands(before)?;
        read.check()?;
        Ok(read)
    }

    /// Reports whether the command only lists branches or tags.
    pub fn only_lists(&self) -> bool {
        let is_about_name = matches!(self.command.operands, Operands::NameAndCommit);
        self.has_listing || is_about_name && self.new_name.is_none()
    }

    /// Returns the option of the command that `is_it` picks, when the door takes it in one of the forms.
    fn option(&self, is_it: impl Fn(&Choice) -> bool) -> Option<&'static Choice> {
        let mut options = self.forms.iter().flat_map(|form| form.options);
        options.find(|one| is_it(one))
    }

    /// Takes in the option in its long form that `word` holds, with its value from there or from `words`.
    fn take_long(
        &mut self,
        word: &'a [u8],
        words: &mut impl Iterator<Item = &'a [u8]>,
    ) -> Result<(), Unread> {
        let end = word.iter().position(|&byte| byte == b'=');
        let name = &word[..end.unwrap_or(word.len())];
        let given = end.map(|end| &word[end + 1..]);
        let Some(taken) = self.option(|one| one.long.as_bytes() == name) else {
            return Err(refuse(self.command, name));
        };
        let value = match (taken.takes_value(), given) {
            // Git reads the value itself when it lists something.
            (false, Some(_)) if taken.purpose != Purpose::Listing => {
                let reason = format!("the option {} takes no value", taken.long);
                return Err(Refusal::new(reason).into());
            }
            (false, _) => b"",
            (true, Some(value)) => value,
            (true, None) => next_value(taken.long, words)?,
        };
        Ok(self.take(taken, value)?)
    }

    /// Takes in the options that the letters stand for. The value of the last can stand in `words`.
    fn take_short(
        &mut self,
        letters: &'a [u8],
        words: &mut impl Iterator<Item = &'a [u8]>,
    ) -> Result<(), Unread> {
        for (at, &letter) in letters.iter().enumerate() {
            let Some(taken) = self.option(|one| one.short == Some(char::from(letter))) else {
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
            return Ok(self.take(taken, value)?);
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
            Purpose::NewName => self.new_name = Some(value),
            Purpose::Listing => self.has_listing = true,
        }
        Ok(())
    }

    /// Finds out which of two forms the words are for, and leaves the last one when there is no other.
    /// `before` is how many of the paths stand before a `--`, when there is one.
    fn choose_form(&mut self, before: Option<usize>) -> Result<(), Refusal> {
        let &[with_paths, _] = self.forms.as_slice() else {
            return Ok(());
        };
        let Operands::CommitAndPaths {
            form,
            needs_separator,
        } = with_paths.operands
        else {
            return Ok(());
        };
        let taken = with_paths.plain_options();
        let is_for_commit =
            self.new_name.is_some() || self.options.iter().any(|one| !taken.contains(one));
        let has_paths = match (before, self.paths.as_slice()) {
            (Some(before), all) => all.len() > before,
            (None, _) if is_for_commit || needs_separator => false,
            (None, []) => false,
            (None, [one]) => !names_commit(one),
            (None, _) => true,
        };
        // Git takes a word without a -- for a path only when such a file is there, or when it is a pattern.
        if before.is_none()
            && !is_for_commit
            && !needs_separator
            && let Some(&first) = self.paths.first()
            && !is_pattern(first)
            && !is_file(first)
            && !names_commit(first)
        {
            let reason = format!(
                "{} is neither a commit nor a file: write -- before the paths",
                escape::text(first)
            );
            return Err(Refusal::new(reason));
        }
        if has_paths && is_for_commit {
            let reason = format!("with paths, the git door takes only {form}");
            return Err(Refusal::new(reason));
        }
        if has_paths {
            self.command = with_paths;
        }
        Ok(())
    }

    /// Takes the commit and the new name out of the paths, for a command that has them there.
    /// `before` is how many of the paths stand before a `--`, when there is one.
    fn take_operands(&mut self, before: Option<usize>) -> Result<(), Refusal> {
        let most = match self.command.operands {
            Operands::Paths => return Ok(()),
            Operands::CommitAndPaths { .. } => return self.take_leading_commit(before),
            Operands::RemoteAndBranch { form } => return self.take_branch(form),
            _ if self.has_listing => return Ok(()),
            Operands::Commit => 1,
            Operands::NameAndCommit => 2,
        };
        let name = self.command.name;
        let words = std::mem::take(&mut self.paths);
        let has_two_forms = self.forms.len() > 1;
        if has_two_forms
            && before.is_none()
            && words.iter().any(|one| is_file(one) && !names_commit(one))
        {
            let reason = format!("git {name} takes files only after a --");
            return Err(Refusal::new(reason));
        }
        if words.len() > most {
            let reason = match self.command.operands {
                Operands::Commit => format!("the git door takes only one commit with git {name}"),
                _ => format!("git {name} takes a name and one commit"),
            };
            return Err(Refusal::new(reason));
        }
        if before.is_some_and(|before| words.len() > before) {
            return Err(Refusal::new(format!("git {name} takes no paths")));
        }
        let mut words = words.into_iter();
        if most > 1 {
            self.new_name = words.next();
        }
        self.source = words.next();
        Ok(())
    }

    /// Takes the branch to send out of the paths, and refuses any other remote than the one that the door knows.
    /// `form` is all that the door takes of the command.
    fn take_branch(&mut self, form: &str) -> Result<(), Refusal> {
        let has_options = !self.options.is_empty();
        match std::mem::take(&mut self.paths).as_slice() {
            [] if !has_options => Ok(()),
            [remote, branch] if *remote == REMOTE.as_bytes() => {
                self.source = Some(*branch);
                Ok(())
            }
            _ => Err(Refusal::new(format!("the git door takes only {form}"))),
        }
    }

    /// Takes the commit that stands first out of the paths, for a command that has it there.
    /// `before` is how many of the paths stand before a `--`, when there is one.
    /// It refuses a form of the command that is about no paths, and says what is missing.
    fn take_leading_commit(&mut self, before: Option<usize>) -> Result<(), Refusal> {
        let Operands::CommitAndPaths {
            form,
            needs_separator,
        } = self.command.operands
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
                if is_commit && is_file(first) {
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

/// Reports whether something with the name is there, also a link that leads nowhere.
fn is_file(name: &[u8]) -> bool {
    fs::symlink_metadata(OsStr::from_bytes(name)).is_ok()
}

/// Reports whether git can take the word for a pattern of paths.
fn is_pattern(word: &[u8]) -> bool {
    word.starts_with(b":") || word.iter().any(|byte| b"*?[\\".contains(byte))
}

/// Returns the refusal of an option that the door does not take with the command.
fn refuse(command: &Command, option: &[u8]) -> Unread {
    let refused = format!(
        "the git door does not take git {} {}",
        command.name,
        escape::text(option)
    );
    if let Some(instead) = command.instead_of(option, &taken_words()) {
        return Refusal::because(&refused, instead).into();
    }
    if let Operands::CommitAndPaths { form, .. } = command.operands {
        return Refusal::because(&refused, format!("it takes only {form}")).into();
    }
    let mut taken = Vec::new();
    for one in command.options {
        taken.extend(one.short.map(|letter| format!("-{letter}")));
        taken.push(one.long.to_owned());
    }
    // An option without a long form is listed by its short one alone.
    taken.dedup();
    let reason = format!("it takes {}", taken.join(", "));
    Unread::UnknownOption(Refusal::because(&refused, reason))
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

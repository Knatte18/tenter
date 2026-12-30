//! Reads a command line by the table of commands, and says what is wrong with one that is not written right.

use std::ffi::{OsStr, OsString};
use std::os::unix::ffi::OsStrExt;
use std::slice;

use super::commands::{Command, Does, TENTER, Takes};
use super::help::full_name;
use super::output::readable;
use crate::refusal::Refusal;

/// The most letters that a misspelt command may differ in from one that is suggested for it.
const MOST_WRONG_LETTERS: usize = 2;

/// What a command line asks for.
pub struct Asked {
    /// The commands that were named, each below the one before. The first is `tenter` itself.
    pub path: Vec<&'static Command>,
    pub wants_help: bool,
    /// The switches that are on.
    on: Vec<&'static str>,
    /// Each value that came with an option, after the name of that option. None is empty.
    values: Vec<(&'static str, OsString)>,
    /// What the command got beside its options. It is right for the command, unless a help or the version is wanted.
    /// What a proposal or a number holds is not looked at.
    pub arguments: Vec<OsString>,
}

/// A command line that is not written right.
pub struct Wrong {
    /// The command that was named last before the mistake.
    pub command: &'static Command,
    pub refusal: Refusal,
}

impl Asked {
    /// Reads the command line, which does not hold the name of the program.
    /// Everything after a program to run, or after the key of a proposal, is taken as it is.
    pub fn read(line: &[OsString]) -> Result<Self, Wrong> {
        let mut asked = Self {
            path: vec![&TENTER],
            wants_help: false,
            on: Vec::new(),
            values: Vec::new(),
            arguments: Vec::new(),
        };
        match asked.take_line(line) {
            Ok(()) => Ok(asked),
            Err(refusal) => Err(Wrong {
                command: asked.command(),
                refusal,
            }),
        }
    }

    /// Takes every word of the command line, and refuses a line that is not written right.
    fn take_line(&mut self, line: &[OsString]) -> Result<(), Refusal> {
        let mut are_options_over = false;
        let mut words = line.iter();
        while let Some(word) = words.next() {
            let text = word.as_bytes();
            if are_options_over {
                // What follows -- names no command.
                self.arguments.push(word.to_owned());
            } else if !text.starts_with(b"-") || text == b"-" {
                self.take_word(word);
            } else if text == b"--" {
                are_options_over = true;
            } else {
                self.take_option(text, &mut words)?;
            }
            let takes_all = matches!(
                self.command().takes,
                Takes::Program | Takes::Proposal | Takes::Listed
            );
            if takes_all && !self.arguments.is_empty() {
                self.arguments.extend(words.cloned());
                break;
            }
        }
        if !self.wants_help && !self.wants_version() {
            self.check_arguments()?;
        }
        Ok(())
    }

    /// Reports whether the version of tenter is wanted, and not that a command is done.
    pub fn wants_version(&self) -> bool {
        self.is_on("version")
    }

    /// Returns the command that was named last.
    pub fn command(&self) -> &'static Command {
        self.path.last().copied().unwrap_or(&TENTER)
    }

    /// Reports whether the switch with the name is on.
    pub fn is_on(&self, name: &str) -> bool {
        self.on.contains(&name)
    }

    /// Returns the values that came with the option, in the order they were given.
    pub fn values_for(&self, name: &str) -> Vec<&OsStr> {
        let values = self.values.iter().filter(|(option, _)| *option == name);
        values.map(|(_, value)| value.as_os_str()).collect()
    }

    /// Takes a word that is no option: the name of a command, or else an argument.
    fn take_word(&mut self, word: &OsStr) {
        let named = below(self.command(), word).filter(|_| self.arguments.is_empty());
        match named {
            Some(command) => self.path.push(command),
            None => self.arguments.push(word.to_owned()),
        }
    }

    /// Turns a switch on or off, or takes the value of an option. The text begins with a dash.
    /// A value that does not stand in the text is taken from the words that follow.
    fn take_option(
        &mut self,
        text: &[u8],
        following: &mut slice::Iter<OsString>,
    ) -> Result<(), Refusal> {
        let command = full_name(&self.path);
        let unknown = |option: &[u8]| {
            let option = readable(option);
            Refusal::new(format!("{command} has no option {option}"))
        };
        let not_a_switch = |name: &str, value: &[u8]| {
            let value = readable(value);
            Refusal::new(format!(
                "the option --{name} takes true or false, and got {value}"
            ))
        };
        let Some(long) = text.strip_prefix(b"--") else {
            let Some(at) = text[1..].iter().position(|&letter| letter != b'h') else {
                self.wants_help = true;
                return Ok(());
            };
            let rest = &text[1 + at..];
            // The last -h can have a value, as in -h=false.
            return match rest.strip_prefix(b"=") {
                Some(value) if at > 0 && !value.is_empty() => {
                    let is_on = read_switch(value).ok_or_else(|| not_a_switch("help", value))?;
                    self.wants_help = is_on;
                    Ok(())
                }
                _ => Err(unknown(&[b"-", rest].concat())),
            };
        };
        let mut parts = long.splitn(2, |&byte| byte == b'=');
        let name = parts.next().unwrap_or_default();
        let options = self.command().options;
        let mut with_value = options
            .iter()
            .filter_map(|option| Some((option.name, option.value?)));
        if let Some((name, kind)) = with_value.find(|(known, _)| known.as_bytes() == name) {
            let value = parts
                .next()
                .map(|value| OsStr::from_bytes(value).to_owned());
            let value = value.or_else(|| following.next().cloned());
            let value = value.filter(|value| !value.is_empty()).ok_or_else(|| {
                let (word, example) = (kind.word(), kind.example());
                let program = match self.command().takes {
                    Takes::Program => " bash",
                    _ => "",
                };
                Refusal::new(format!(
                    "--{name} needs a {word}, as in {command} --{name} {example}{program}"
                ))
            })?;
            self.values.push((name, value));
            return Ok(());
        }
        let known = options
            .iter()
            .map(|option| option.name)
            .chain(["help"])
            .find(|known| known.as_bytes() == name)
            .ok_or_else(|| unknown(&[b"--", name].concat()))?;
        let is_on = match parts.next() {
            None => true,
            Some(value) => read_switch(value).ok_or_else(|| not_a_switch(known, value))?,
        };
        if known == "help" {
            self.wants_help = is_on;
            return Ok(());
        }
        self.on.retain(|&other| other != known);
        if is_on {
            self.on.push(known);
        }
        Ok(())
    }

    /// Refuses arguments that the command does not take.
    fn check_arguments(&self) -> Result<(), Refusal> {
        let command = self.command();
        let name = full_name(&self.path);
        match command.takes {
            _ if command.does == Does::Group => {
                Err(refuse_name(&self.path, self.arguments.first()))
            }
            Takes::Nothing if !self.arguments.is_empty() => {
                let got = readable(self.arguments.join(OsStr::new(" ")).as_bytes());
                Err(Refusal::new(format!(
                    "{name} takes no arguments, and got {got}"
                )))
            }
            Takes::Folder | Takes::Path if self.arguments.len() > 1 => {
                let count = self.arguments.len();
                Err(Refusal::new(format!(
                    "{name} takes one path, and got {count} arguments"
                )))
            }
            Takes::Number if self.arguments.len() > 1 => {
                let count = self.arguments.len();
                Err(Refusal::new(format!(
                    "{name} takes one number, and got {count} arguments"
                )))
            }
            Takes::Folder | Takes::Path if self.arguments.iter().any(|path| path.is_empty()) => {
                Err(Refusal::new(format!("{name} got an empty path")))
            }
            Takes::Program if self.arguments.first().is_none_or(|name| name.is_empty()) => {
                Err(Refusal::new(format!("name a program, as in {name} bash")))
            }
            Takes::Listed if self.arguments.is_empty() => Err(Refusal::new(format!(
                "name a command, as in {name} start-db: in a tent, /etc/tenter names those that it has"
            ))),
            _ => Ok(()),
        }
    }
}

/// Returns the command with the name right below the one given.
pub fn below(command: &'static Command, name: &OsStr) -> Option<&'static Command> {
    command.below.iter().find(|one| name == one.name)
}

/// Returns the refusal of a word that names no command below the last one of the path, or of no word at all.
pub fn refuse_name(path: &[&'static Command], word: Option<&OsString>) -> Refusal {
    let advice = format!("{} --help lists the commands", full_name(path));
    let word = readable(word.map_or(b"", |word| word.as_bytes()));
    if word.is_empty() {
        return Refusal::new(format!("name a command: {advice}"));
    }
    let commands = path.last().map_or(&[][..], |command| command.below);
    let near: Vec<&str> = commands
        .iter()
        .map(|command| command.name)
        .filter(|name| is_near(&word.to_lowercase(), name))
        .collect();
    // A word that is the name of a command stands where it names none, so no name is a better one.
    if near.is_empty() || near.contains(&word.as_str()) {
        return Refusal::new(format!("unknown command {word}: {advice}"));
    }
    let near = near.join(" or ");
    Refusal::new(format!(
        "unknown command {word}: did you mean {near}? {advice}"
    ))
}

/// Reports whether the word can be a misspelling or the beginning of the name.
fn is_near(word: &str, name: &str) -> bool {
    name.starts_with(word) || wrong_letters(word, name) <= MOST_WRONG_LETTERS
}

/// Returns how many letters must be put in, taken out or replaced to make one text of the other.
fn wrong_letters(from: &str, to: &str) -> usize {
    let to: Vec<char> = to.chars().collect();
    // Each number is how far what was read of `from` is from that many of the first letters of `to`.
    let mut distances: Vec<usize> = (0..=to.len()).collect();
    for (row, letter) in from.chars().enumerate() {
        let mut before = distances[0];
        distances[0] = row + 1;
        for (column, other) in to.iter().enumerate() {
            let replaced = before + usize::from(letter != *other);
            before = distances[column + 1];
            distances[column + 1] = replaced.min(before + 1).min(distances[column] + 1);
        }
    }
    distances[to.len()]
}

/// Returns whether the value turns a switch on, and nothing when it says neither.
fn read_switch(value: &[u8]) -> Option<bool> {
    match value {
        b"1" | b"t" | b"T" | b"true" | b"TRUE" | b"True" => Some(true),
        b"0" | b"f" | b"F" | b"false" | b"FALSE" | b"False" => Some(false),
        _ => None,
    }
}

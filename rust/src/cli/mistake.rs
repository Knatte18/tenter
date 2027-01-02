//! Says in one line what is wrong with a command line that is not written right, and finds a mistaken option
//! in one that asks for a help or the version.

use std::ffi::OsString;
use std::os::unix::ffi::OsStrExt;

use clap::error::{ContextKind, ContextValue};
use clap::{Arg, Command, CommandFactory, Error};

use super::commands::CommandLine;
use super::output::readable;
use crate::refusal::Refusal;

/// Returns the refusal of the first option that the line gets wrong, and nothing when it gets none wrong.
/// A missing or surplus argument or command is no mistake here,
/// and nothing is read after a word that takes all later words as they are.
pub fn mistaken_option(line: &[OsString]) -> Option<Refusal> {
    let mut table = CommandLine::command();
    table.build();
    let mut command = &table;
    let mut has_argument = false;
    let mut words = line.iter();
    while let Some(word) = words.next() {
        let bytes = word.as_bytes();
        if bytes == b"--" {
            break;
        }
        if let Some(long) = bytes.strip_prefix(b"--") {
            let mistake = long_option_mistake(command, long, &mut words);
            if mistake.is_some() {
                return mistake;
            }
        } else if let Some(flags) = bytes.strip_prefix(b"-").filter(|flags| !flags.is_empty()) {
            if !are_short_flags(command, flags) {
                return Some(unexpected(bytes));
            }
        } else if let Some(found) = command.find_subcommand(word).filter(|_| !has_argument) {
            command = found;
        } else if command.get_positionals().any(Arg::is_trailing_var_arg_set) {
            break;
        } else {
            has_argument = true;
        }
    }
    None
}

/// Returns the refusal of a long option, given without its two dashes, that the command does not have
/// or that is given a value wrongly. An option that takes the next word as its value takes it from `words`.
fn long_option_mistake<'a>(
    command: &Command,
    long: &[u8],
    words: &mut impl Iterator<Item = &'a OsString>,
) -> Option<Refusal> {
    let mut parts = long.splitn(2, |&byte| byte == b'=');
    let name = parts.next().unwrap_or_default();
    let value = parts.next();
    let Some(option) = command
        .get_arguments()
        .find(|option| option.get_long().map(str::as_bytes) == Some(name))
    else {
        return Some(unexpected(&[b"--", name].concat()));
    };
    if !option.get_action().takes_values() {
        return value.map(|_| unexpected(&[b"--", long].concat()));
    }
    let value = value.or_else(|| words.next().map(|word| word.as_bytes()));
    if value.is_some_and(|value| !value.is_empty()) {
        return None;
    }
    let name = readable(name);
    Some(Refusal::new(format!(
        "the option '--{name}' needs a value that is not empty; For more information, try '--help'."
    )))
}

/// Reports whether a word with one dash, given without it, holds only short flags of the command,
/// with nothing or `=true` or `=false` after them.
fn are_short_flags(command: &Command, flags: &[u8]) -> bool {
    let mut parts = flags.splitn(2, |&byte| byte == b'=');
    let letters = parts.next().unwrap_or_default();
    let is_flag = |letter: &u8| {
        let mut options = command.get_arguments();
        options.any(|option| option.get_short() == Some(char::from(*letter)))
    };
    !letters.is_empty()
        && letters.iter().all(is_flag)
        && matches!(parts.next(), None | Some(b"true" | b"false"))
}

/// Returns the refusal of a word that has no place in the line.
fn unexpected(word: &[u8]) -> Refusal {
    let word = readable(word);
    Refusal::new(format!(
        "unexpected argument '{word}' found; For more information, try '--help'."
    ))
}

/// Returns the refusal of a command line, in which the words of the user are safe to print.
pub fn refusal_of(mut mistake: Error) -> Refusal {
    let parts: Vec<(ContextKind, ContextValue)> = mistake
        .context()
        .filter_map(|(kind, value)| Some((kind, made_readable(value)?)))
        .collect();
    for (kind, value) in parts {
        mistake.insert(kind, value);
    }
    let text = mistake.to_string();
    let text = text.strip_prefix("error: ").unwrap_or(&text);
    let lines = text.lines().map(str::trim).filter(|line| !line.is_empty());
    Refusal::new(lines.collect::<Vec<_>>().join("; "))
}

/// Returns the part of a message with what a user can have written made safe to print,
/// and nothing for a part that holds no such words.
fn made_readable(part: &ContextValue) -> Option<ContextValue> {
    match part {
        ContextValue::String(text) => Some(ContextValue::String(readable(text.as_bytes()))),
        ContextValue::StyledStrs(texts) => {
            let texts = texts.iter();
            let texts = texts.map(|text| readable(text.to_string().as_bytes()).into());
            Some(ContextValue::StyledStrs(texts.collect()))
        }
        _ => None,
    }
}

//! Writes the help of a command from the table of commands.

use std::ffi::OsString;

use super::arguments::{below, refuse_name};
use super::commands::{Command, Does, TENTER, Takes};
use crate::refusal::Refusal;

/// Returns the names on the way to a command, as a user writes them.
pub fn full_name(path: &[&'static Command]) -> String {
    let names: Vec<&str> = path.iter().map(|command| command.name).collect();
    names.join(" ")
}

/// Returns the help of the command that the names lead to, or that of tenter as a whole without any.
/// What follows the name of a command that has none below it is passed over.
pub fn asked_for(names: &[OsString]) -> Result<String, Refusal> {
    let mut path = vec![&TENTER];
    let mut command = &TENTER;
    for name in names {
        if command.does != Does::Group {
            break;
        }
        command = below(command, name).ok_or_else(|| refuse_name(&path, Some(name)))?;
        path.push(command);
    }
    Ok(text(&path))
}

/// Returns the help of the last command of the path.
pub fn text(path: &[&'static Command]) -> String {
    let command = path.last().copied().unwrap_or(&TENTER);
    let name = full_name(path);
    let takes = match command.takes {
        _ if command.does == Does::Group => " [command]",
        Takes::Nothing => "",
        Takes::Folder => " [folder]",
        Takes::Path => " [path]",
        Takes::Program => " <program> [argument]...",
        Takes::Proposal => " <key> <value> <reason>",
        Takes::Listed => " <name> [argument]...",
        Takes::Number => " [number]",
        Takes::Command => " [command]",
    };
    let options = command.options.iter();
    let with_value: String = options
        .filter_map(|option| {
            Some(format!(
                " [--{} <{}>]...",
                option.name,
                option.value?.word()
            ))
        })
        .collect();
    let mut text = format!("{}\n\nUsage:\n  {name}{with_value}{takes}\n", command.about);
    if !command.examples.is_empty() {
        let examples = command.examples.join("\n  ");
        text.push_str(&format!("\nExamples:\n  {examples}\n"));
    }
    if !command.below.is_empty() {
        let rows = command.below.iter().map(|one| (one.name.into(), one.line));
        text.push_str(&format!("\nAvailable Commands:\n{}", lines(rows)));
    }
    let options = command.options.iter();
    let options = options.map(|option| {
        let value = option.value.map(|value| format!(" <{}>", value.word()));
        let value = value.unwrap_or_default();
        (format!("    --{}{value}", option.name), option.line)
    });
    let help = ("-h, --help".into(), "print this help");
    text.push_str(&format!("\nFlags:\n{}", lines(options.chain([help]))));
    if !command.below.is_empty() {
        text.push_str(&format!(
            "\nUse \"{name} [command] --help\" for more information about a command.\n"
        ));
    }
    text
}

/// Returns a line for each name and what is said about it, in two columns.
fn lines(rows: impl Iterator<Item = (String, &'static str)>) -> String {
    let rows: Vec<_> = rows.collect();
    let width = rows.iter().map(|(name, _)| name.len()).max().unwrap_or(0);
    rows.iter()
        .map(|(name, line)| format!("  {name:width$}   {line}\n"))
        .collect()
}

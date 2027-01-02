//! Writes the help of one command, and the list of every command, from the table of commands.

use std::ffi::OsString;
use std::os::unix::ffi::OsStrExt;

use clap::{Arg, Command, CommandFactory};

use super::commands::{CommandLine, FOR_TENTS};
use super::output::readable;
use crate::misspelling::is_near;
use crate::refusal::Refusal;

/// The word that stands for the list of every command where the name of a command can stand.
const INDEX: &str = "index";

/// Returns the help of the command that the names lead to, or that of tenter as a whole without any.
/// What follows the name of a command that has none below it is passed over.
pub fn asked_for(names: &[OsString]) -> Result<String, Refusal> {
    let mut table = CommandLine::command();
    table.build();
    if names.first().is_some_and(|name| name == INDEX) {
        return Ok(rows_below(&table, ""));
    }
    let mut command = &table;
    for name in names {
        if !command.has_subcommands() {
            break;
        }
        command = command
            .find_subcommand(name)
            .ok_or_else(|| unknown_below(command, name))?;
    }
    Ok(command.clone().render_long_help().to_string())
}

/// Returns the refusal of a name that no command below the one given has, which must be of a built table.
/// It asks whether a command with a near name was meant, if there is one.
fn unknown_below(above: &Command, name: &OsString) -> Refusal {
    let name = readable(name.as_bytes());
    let word = name.to_lowercase();
    let near = above
        .get_subcommands()
        .map(Command::get_name)
        // Every name begins with an empty word.
        .filter(|known| !word.is_empty() && is_near(&word, known));
    let near = near.collect::<Vec<_>>().join(" or ");
    let meant = if near.is_empty() {
        String::new()
    } else {
        format!("did you mean {near}? ")
    };
    let above = full_name(above);
    Refusal::new(format!(
        "unknown command {name}: {meant}{above} --help lists the commands"
    ))
}

/// Returns the names on the way to a command of a built table, as a user writes them.
fn full_name(command: &Command) -> &str {
    command.get_bin_name().unwrap_or(command.get_name())
}

/// Returns a row of a markdown list for each command below the one given, which must be of a built table.
/// The rows of the commands below another stand further in. Each row begins with the indent.
fn rows_below(above: &Command, indent: &str) -> String {
    let rows = above.get_subcommands().map(|command| {
        let below = rows_below(command, &format!("{indent}  "));
        format!("{indent}- {}\n{below}", row(command))
    });
    rows.collect()
}

/// Returns how the command of a built table is written, its options, and what it is for.
fn row(command: &Command) -> String {
    let usage = command.clone().render_usage().to_string();
    let usage = usage.replace(" [OPTIONS]", "");
    let written = usage.trim_start_matches("Usage: tenter ").trim_end();
    let options = command.get_arguments().filter(|option| !is_help(option));
    let options: Vec<String> = options
        .filter_map(|option| Some(format!("--{}", option.get_long()?)))
        .collect();
    let options = match options.as_slice() {
        [] => String::new(),
        options => format!(" `{}`", options.join(" ")),
    };
    let line = command.get_about().map(ToString::to_string);
    let line = line.unwrap_or_default();
    let place = if FOR_TENTS.contains(&command.get_name()) {
        " (works only in a tent)"
    } else {
        ""
    };
    format!("`{written}`{options}: {line}{place}")
}

/// Reports whether the option is the one for the help, which every command has.
fn is_help(option: &Arg) -> bool {
    option.get_long() == Some("help")
}

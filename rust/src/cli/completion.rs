//! Writes the completion script of each shell from the table of commands.

use clap::{Command, CommandFactory};
use clap_complete::{Shell, generate};

use super::commands::{CommandLine, Script};

/// Returns the script that is asked for.
pub fn script(asked: &Script) -> String {
    let (shell, options) = match asked {
        Script::Bash(options) => (Shell::Bash, options),
        Script::Zsh(options) => (Shell::Zsh, options),
        Script::Fish(options) => (Shell::Fish, options),
    };
    let mut table = CommandLine::command();
    if options.no_descriptions {
        table = without_descriptions(table);
    }
    let mut script = Vec::new();
    generate(shell, &mut table, "tenter", &mut script);
    String::from_utf8(script).expect("the table of commands holds only text")
}

/// Returns the command without what it, its options and the commands below it are for.
fn without_descriptions(command: Command) -> Command {
    command
        .about(None::<&str>)
        .long_about(None::<&str>)
        .mut_args(|option| option.help(None::<&str>))
        .mut_subcommands(without_descriptions)
}

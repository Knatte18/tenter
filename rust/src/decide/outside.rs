//! Gathers the commands that an agent can have run outside its tent, and finds the program of each.

use std::os::unix::ffi::OsStrExt;

use super::levels::full_path;
use super::lines::{Gathered, text};
use super::making::{Refused, position_text};
use super::renewal::find_command;
use super::sources::Sources;
use crate::finished::OutsideCommand;
use crate::policy::OutsideLine;

/// Returns each line under `outside` in the policy and then in the packs, in the order they are written.
fn lines_of(sources: &Sources) -> impl Iterator<Item = &OutsideLine> {
    let packs = sources.packs.iter().map(|pack| &pack.lines);
    [&sources.policy.lines]
        .into_iter()
        .chain(packs)
        .flat_map(|lines| &lines.outside)
}

/// Returns the commands that the policy and the packs list.
/// The program of each is looked up in `outside_path`, a value of `PATH`, when it is written as a name.
pub fn outside_commands(sources: &Sources, outside_path: &[u8]) -> Vec<OutsideCommand> {
    let commands = lines_of(sources).map(|line| {
        let program = find_command(line.words[0].as_bytes(), outside_path);
        OutsideCommand {
            file: text(&line.position.file),
            name: text(line.name.as_bytes()),
            words: line
                .words
                .iter()
                .map(|word| text(word.as_bytes()))
                .collect(),
            takes_arguments: line.takes_arguments,
            program: program.map(|path| full_path(path.as_os_str().as_bytes())),
        }
    });
    commands.collect()
}

impl Gathered<'_> {
    /// Refuses a name under `outside` that another file lists too.
    pub fn check_outside_names(&self) -> Result<(), Refused> {
        let mut earlier: Vec<&OutsideLine> = Vec::new();
        for line in lines_of(self.input.sources) {
            if let Some(first) = earlier.iter().find(|first| first.name == line.name) {
                let place = position_text(Some(&first.position));
                let start = format!("the command {} is listed twice, first in ", line.name);
                let reason = [start.as_bytes(), &place].concat();
                return Err(line.position.refuse(reason).into());
            }
            earlier.push(line);
        }
        Ok(())
    }
}

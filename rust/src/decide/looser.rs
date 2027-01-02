//! Opens what the tent of `tenter learn` has beyond the lines, and takes away what such a tent must not have.

use super::levels::Level;
use super::lines::{Gathered, Hit, Rule, Source};
use super::look_up::{as_path, explain, look_up};
use super::making::{Refused, refuse_at};
use super::refused::refused_reason;
use crate::finished::List;
use crate::list::Text;

/// The folder with the programs of the system and all that they need.
const SYSTEM_FOLDER: &[u8] = b"/usr";

/// What makes a list looser than its lines: it opens all of `/usr` for reading, every address on the internet,
/// and the programs here. In return it has no login, no command that runs outside and nothing for the git door.
#[derive(Clone)]
pub struct Looser {
    /// Each is the name of a program in `PATH`, or the full path of one.
    pub programs: Vec<Text>,
}

impl Gathered<'_> {
    /// Adds the rules for what a looser list opens, when one is asked for.
    /// A line that closes something in it wins. The rules of every line must be known.
    pub fn open_more(&mut self) -> Result<(), Refused> {
        let Some(looser) = self.input.looser else {
            return Ok(());
        };
        let rule = Rule::of_tenter(Level::ReadUnlessOpen, false);
        self.add_rule(SYSTEM_FOLDER.to_vec(), rule);
        for program in &looser.programs {
            let from = Source {
                position: None,
                in_policy: false,
            };
            if program.as_bytes().starts_with(b"/") {
                self.open_program_at(program.as_bytes(), &from)?;
            } else if let Ok(name) = str::from_utf8(program.as_bytes()) {
                self.add_command(name, from)?;
            }
        }
        Ok(())
    }

    /// Adds the rule for the program at the full path, and the links that lead to it. A missing one gets none.
    fn open_program_at(&mut self, path: &[u8], from: &Source) -> Result<(), Refused> {
        let found = look_up(as_path(path)).map_err(|error| {
            let start = b"the program cannot be looked up: ".as_slice();
            refuse_at(from, [start, &explain(&error, path)].concat())
        })?;
        if !found.exists {
            return Ok(());
        }
        if let Some(refused) = self.refused_place(&found.path) {
            return Err(refuse_at(from, refused_reason(&found.path, &refused)));
        }
        let mut rule = Rule::new(Level::ReadUnlessOpen, from.clone());
        self.guard_own_names(&Hit::of(&found.path), &mut rule)
            .map_err(|reason| refuse_at(from, reason))?;
        self.add_rule(found.path, rule);
        self.add_links(&found.links, from);
        Ok(())
    }

    /// Opens every address in a looser list, and takes its logins and the commands that run outside away.
    /// It leaves any other list as it is.
    pub fn take_logins_away(&self, list: &mut List) {
        if self.input.looser.is_none() {
            return;
        }
        list.every_address = true;
        list.entries.clear();
        list.logins.clear();
        list.false_key = None;
        list.outside.clear();
    }
}

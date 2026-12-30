//! Reads the commands that an agent can have run outside its tent, each under a name of its own.

use super::yaml::{Content, Node};
use super::{LineError, Position, Reader, has_only};

/// The signs that a shell would take as more than themselves, and that a user may expect to mean something.
const QUOTES: [char; 3] = ['"', '\'', '\\'];

/// The word that lets the agent add arguments of its own.
const ANY: &str = "any";

/// The name of the command that takes the place of tenter's own doorman for git.
const GIT_DOORMAN: &str = "git";

/// A command that an agent can have run outside its tent.
#[derive(Debug, PartialEq, Eq)]
pub struct OutsideLine {
    pub position: Position,
    /// What the agent calls the command by.
    pub name: String,
    /// The command, one text for each word. It begins with the name of a program or its full path.
    pub words: Vec<String>,
    /// Whether the agent can add arguments, which then come last.
    pub takes_arguments: bool,
}

impl Reader {
    /// Returns the commands that a map under `outside` names.
    pub(super) fn outside_lines(&self, value: &Node) -> Result<Vec<OutsideLine>, LineError> {
        let Content::Map(pairs) = &value.content else {
            let reason =
                "outside takes names with a command each, such as {start-db: docker start testdb}";
            return Err(self.refuse(value, reason));
        };
        let lines = pairs.iter().map(|(key, value)| {
            let name = key.text();
            if !name.starts_with(|first: char| first.is_ascii_alphanumeric())
                || !has_only(name, "-_.")
            {
                let reason = format!(
                    "{name} cannot be the name of a command under outside: \
                     begin with a letter or a digit, and use only letters, digits, '-', '_' and '.'"
                );
                return Err(self.refuse(key, reason));
            }
            let (words, takes_arguments) = self.outside_command(name, value)?;
            if name == GIT_DOORMAN && !takes_arguments {
                let reason = "a command with the name git takes the place of tenter's own doorman for git, \
                    and gets what the agent gives git: write it as {run: my-git-doorman, arguments: any}, \
                    or give it another name";
                return Err(self.refuse(key, reason));
            }
            Ok(OutsideLine {
                position: self.at(key),
                name: name.to_owned(),
                words,
                takes_arguments,
            })
        });
        lines.collect()
    }

    /// Returns the words of the command with the name, and whether the agent can add arguments to them.
    fn outside_command(&self, name: &str, value: &Node) -> Result<(Vec<String>, bool), LineError> {
        let Content::Map(pairs) = &value.content else {
            return Ok((self.outside_words(name, value)?, false));
        };
        let mut words = None;
        let mut takes_arguments = false;
        for (key, value) in pairs {
            match key.text() {
                "run" => words = Some(self.outside_words(name, value)?),
                "arguments" => {
                    if self.checked("arguments", value)? != ANY {
                        let reason = "arguments takes only the word any: \
                            leave the line out, and what the agent adds is refused";
                        return Err(self.refuse(value, reason));
                    }
                    takes_arguments = true;
                }
                unknown => {
                    let reason = format!("unknown key {unknown} in the command {name}");
                    return Err(self.refuse(key, reason));
                }
            }
        }
        let words = words.ok_or_else(|| {
            let reason = format!("the command {name} needs a run line, such as run: my-jobs");
            self.refuse(value, reason)
        })?;
        Ok((words, takes_arguments))
    }

    /// Returns the words of the command that the node holds for the name.
    fn outside_words(&self, name: &str, node: &Node) -> Result<Vec<String>, LineError> {
        let words = self.command_words(name, node)?;
        if node.text().contains(QUOTES) {
            let reason = format!(
                "{name} runs as it is written, without a shell, so quotes and backslashes would be passed on: \
                 write a script of your own for it, and name that here"
            );
            return Err(self.refuse(node, reason));
        }
        Ok(words)
    }
}

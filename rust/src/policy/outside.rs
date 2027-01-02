//! Reads the commands that an agent can have run outside its tent, each under a name of its own.

use super::adding::{PLAIN_SIGNS, written};
use super::yaml::{Content, Node, Pair};
use super::{LineError, Position, Reader, has_only};

/// The signs that a shell would take as more than themselves, and that a user may expect to mean something.
const QUOTES: [char; 3] = ['"', '\'', '\\'];

/// The key for a program that judges what the agent asks for.
const DOORMAN: &str = "doorman";

/// The keys that earlier versions had for the program and for whether the agent can add arguments.
const OLD_PROGRAM: &str = "run";
const OLD_ARGUMENTS: &str = "arguments";

/// The program that a refusal shows in the form with `doorman`, when the entry names none that can be used.
const EXAMPLE_DOORMAN: &str = "my-doorman";

/// The command that a refusal shows in the form of a fixed command, when the entry names none that can be used.
const EXAMPLE_COMMAND: &str = "my-command";

/// The name of the command that takes the place of tenter's own doorman for git.
const GIT_DOORMAN: &str = "git";

/// The name that an agent finds tenter itself by.
const TENTER: &str = "tenter";

/// The most bytes that Linux takes in the name of a file, which a command has in the tent.
const LONGEST_NAME: usize = 255;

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
            self.check_not_empty("outside", value)?;
            self.check_space_after_colon(value)?;
            let reason =
                "outside takes names with a command each, such as {start-db: docker start testdb}";
            return Err(self.refuse(value, reason));
        };
        let lines = pairs.iter().map(|(key, value)| {
            let name = key.text();
            // In braces, a name and its command with no space between are one name with no command.
            self.check_space_in_name(key, value)?;
            if let Some(reason) = why_no_name(name) {
                return Err(self.refuse(key, reason));
            }
            let (words, takes_arguments) = self.outside_command(name, value)?;
            if name == GIT_DOORMAN && !takes_arguments {
                let reason = "a command with the name git takes the place of tenter's own doorman for git, \
                    and gets what the agent gives git: write it as git: {doorman: my-git-doorman}, \
                    or give it another name, which keeps tenter's own";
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
        for (key, value) in pairs {
            match key.text() {
                DOORMAN => words = Some(self.outside_words(name, value)?),
                OLD_PROGRAM | OLD_ARGUMENTS => {
                    let entry = self.in_new_form(name, pairs);
                    let effect = if name == GIT_DOORMAN {
                        ", which takes the place of tenter's git door, \
                         or give it another name, which keeps that door"
                    } else {
                        ""
                    };
                    let reason = format!(
                        "a command under outside no longer has the keys run and arguments: \
                         write it as {entry}{effect}"
                    );
                    return Err(self.refuse(key, reason));
                }
                _ => {
                    let place = format!(" in the command {name}");
                    return Err(self.unknown_key(key, &place, &[DOORMAN]));
                }
            }
        }
        let words = words.ok_or_else(|| {
            let reason = format!(
                "the command {name} names no program: write it as {name}: {{doorman: {EXAMPLE_DOORMAN}}}"
            );
            self.refuse(value, reason)
        })?;
        Ok((words, true))
    }

    /// Returns the entry that says what the pairs with keys of earlier versions say, as a policy holds it now.
    fn in_new_form(&self, name: &str, pairs: &[Pair]) -> String {
        let value_of = |wanted: [&str; 2]| {
            let mut pairs = pairs.iter();
            let found = pairs.find(|(key, _)| wanted.contains(&key.text()));
            found.map(|(_, value)| value)
        };
        let is_doorman = name == GIT_DOORMAN || value_of([OLD_ARGUMENTS, DOORMAN]).is_some();
        let words = value_of([OLD_PROGRAM, DOORMAN])
            .and_then(|program| self.outside_words(name, program).ok());
        let example = if is_doorman {
            EXAMPLE_DOORMAN
        } else {
            EXAMPLE_COMMAND
        };
        let command = words.map_or_else(|| example.to_owned(), |words| line_of(&words));
        if is_doorman {
            format!("{name}: {{doorman: {command}}}")
        } else {
            format!("{name}: {command}")
        }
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

/// Returns why no command under `outside` can have the name, and nothing when one can.
fn why_no_name(name: &str) -> Option<String> {
    if !name.starts_with(|first: char| first.is_ascii_alphanumeric()) || !has_only(name, "-_.") {
        return Some(format!(
            "{name} cannot be the name of a command under outside: \
             begin with a letter or a digit, and use only letters, digits, '-', '_' and '.'"
        ));
    }
    if name == TENTER {
        return Some(
            "tenter cannot be the name of a command under outside: in the tent, the command would take the place \
             of tenter itself, which the agent needs for tenter ask and tenter outside: give it another name"
                .into(),
        );
    }
    (name.len() > LONGEST_NAME).then(|| {
        format!(
            "the name of a command under outside is that of a file in the tent, \
             so it has at most {LONGEST_NAME} characters"
        )
    })
}

/// Returns the words as one text of a policy, in quotes when a sign in them could mean something there.
/// There is at least one word.
fn line_of(words: &[String]) -> String {
    let line = words.join(" ");
    let is_plain =
        written(&words[0]) == words[0] && words[1..].iter().all(|word| has_only(word, PLAIN_SIGNS));
    if is_plain { line } else { written(&line) }
}

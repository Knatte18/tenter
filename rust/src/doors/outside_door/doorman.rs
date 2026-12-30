//! Judges the calls of one tent by the commands that its policy lists, and says how each command is started.

use std::ffi::{OsStr, OsString};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::process::Command;
use std::sync::Arc;

use rustix::fs::{CWD, OFlags};

use crate::camp::HeldTent;
use crate::doors::door::calling::Call;
use crate::doors::door::doorway::serve::{Doorman, Programs, Work};
use crate::doors::git_door::doorman::settings::Variables;
use crate::finished::{List, OutsideCommand};
use crate::list::{FullPath, Text};
use crate::tent::open::without_links_as;

/// The variable with the folder that the tent was started in.
const FOLDER_VARIABLE: &str = "TENTER_FOLDER";

/// The variable with the folders given with `--write`, one on each line, which is empty when nothing was narrowed.
const WRITE_VARIABLE: &str = "TENTER_WRITE";

/// The variable with the label of the tent, which is empty without one.
const LABEL_VARIABLE: &str = "TENTER_LABEL";

/// The most characters of a name or a path that a refusal repeats.
const MOST_SHOWN: usize = 200;

/// Judges the calls of one tent.
pub(super) struct TentDoorman<'a> {
    list: &'a List,
    /// The commands that the user has settled, of the whole camp.
    settled: &'a [OutsideCommand],
    /// What every command gets.
    environment: &'a Variables,
    programs: &'a Arc<Programs>,
    /// What says who asks, which goes before a variable of the same name.
    about_tent: [(&'static str, OsString); 3],
}

impl<'a> TentDoorman<'a> {
    /// Returns what judges the calls of the tent.
    pub fn new(
        tent: &'a HeldTent,
        settled: &'a [OutsideCommand],
        environment: &'a Variables,
        programs: &'a Arc<Programs>,
    ) -> Self {
        let folder = tent.list.start_folder.as_path().as_os_str();
        let written: Vec<&[u8]> = tent
            .only_write
            .iter()
            .map(|folder| folder.as_os_str().as_bytes())
            .collect();
        Self {
            list: &tent.list,
            settled,
            environment,
            programs,
            about_tent: [
                (FOLDER_VARIABLE, folder.to_owned()),
                (
                    WRITE_VARIABLE,
                    OsString::from_vec(written.join(b"\n".as_slice())),
                ),
                (LABEL_VARIABLE, tent.label.clone()),
            ],
        }
    }

    /// Returns the command with the name, as the policy of the tent lists it and the user has settled it.
    fn command(&self, name: &Text) -> Result<&OutsideCommand, String> {
        let shown = shortened(name.as_bytes());
        let mut listed = self.list.outside.iter();
        let command = listed
            .find(|command| command.name == *name)
            .ok_or_else(|| {
                format!("the policy of this tent lists no {shown} under outside: /etc/tenter names what it lists")
            })?;
        if !self.settled.contains(command) {
            return Err(format!(
                "{shown} is no longer settled as this tent has it: someone outside must start a new tent"
            ));
        }
        Ok(command)
    }
}

impl Doorman for TentDoorman<'_> {
    fn judge(&self, call: &Call) -> Result<Work, String> {
        let (name, arguments) = call.words.split_first().expect("a call has a word");
        let listed = self.command(name)?;
        if !listed.takes_arguments && !arguments.is_empty() {
            let shown = shortened(name.as_bytes());
            return Err(format!(
                "{shown} takes no arguments: the policy lists it as a fixed command, and not as a doorman"
            ));
        }
        let program = listed.program.as_ref().ok_or_else(|| {
            let program = String::from_utf8_lossy(listed.words[0].as_bytes());
            format!("{program} was not found when the camp was started: someone outside must run tenter up")
        })?;
        let path = call.folder.as_bytes();
        let shown = shortened(path);
        let is_open = FullPath::new(path.to_vec()).is_some_and(|path| {
            let around = self.list.decide(path.as_bytes());
            around.is_some_and(|place| place.kind.is_readable())
        });
        if !is_open {
            return Err(format!(
                "the policy does not open {shown}, where it would start: go to a folder that it opens"
            ));
        }
        // What was judged is the path as it stands, so no link may lead from it to another place.
        let flags = OFlags::PATH | OFlags::DIRECTORY | OFlags::CLOEXEC;
        let folder = without_links_as(CWD, path, flags)
            .map_err(|error| format!("the folder {shown} cannot be used outside: {error}"))?;
        let mut command = Command::new(program.as_path());
        command
            .args(listed.words[1..].iter().chain(arguments).map(as_text))
            .env_clear()
            .envs(
                self.environment
                    .iter()
                    .map(|(name, value)| (OsStr::from_bytes(name), OsStr::from_bytes(value))),
            )
            .env("PWD", as_text(&call.folder))
            .envs(self.about_tent.iter().map(|(name, value)| (name, value)));
        Ok(Work::Program {
            command,
            folder,
            programs: Arc::clone(self.programs),
        })
    }
}

/// Returns the bytes as a refusal repeats them: a long text is cut off, with a sign that the rest is left out.
fn shortened(text: &[u8]) -> String {
    let text = String::from_utf8_lossy(text);
    match text.char_indices().nth(MOST_SHOWN) {
        Some((end, _)) => format!("{}...", &text[..end]),
        None => text.into_owned(),
    }
}

/// Returns the text in the form that programs are started with.
fn as_text(text: &Text) -> &OsStr {
    OsStr::from_bytes(text.as_bytes())
}

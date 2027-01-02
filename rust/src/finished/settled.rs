//! What a user has settled for a camp, in the one form that its file has, which `docs/design/rust.md` describes.

use serde::{Deserialize, Serialize};

use super::unread::{UnreadForm, why_unread};
use super::{OutsideCommand, PushAddress, WrittenLogin};
use crate::list::{Object, objects};

/// The only version of the form that is taken.
const VERSION: u64 = 2;

/// What `v1.1.0` and older versions called their form of it.
const OLD_NAME: &str = "loginsForm";

/// Everything that a policy and its packs let an agent do and that needs a yes from the user.
#[derive(Clone, Default, PartialEq, Eq)]
pub struct Agreement {
    pub logins: Vec<WrittenLogin>,
    pub outside: Vec<OutsideCommand>,
    /// Where each repository that an agent can push from sends its branch. No two have the same repository.
    pub pushes: Vec<PushAddress>,
}

impl Agreement {
    /// Reports whether nothing in it needs a yes.
    pub fn is_empty(&self) -> bool {
        self.logins.is_empty() && self.outside.is_empty() && self.pushes.is_empty()
    }

    /// Returns what `known` does not hold as it is.
    #[must_use]
    pub fn without_known(&self, known: &Self) -> Self {
        let logins = self.logins.iter();
        let outside = self.outside.iter();
        let pushes = self.pushes.iter();
        Self {
            logins: logins
                .filter(|login| !known.logins.contains(login))
                .cloned()
                .collect(),
            outside: outside
                .filter(|command| !known.outside.contains(command))
                .cloned()
                .collect(),
            pushes: pushes
                .filter(|push| !known.pushes.contains(push))
                .cloned()
                .collect(),
        }
    }
}

/// What is settled, as it is written. A file without commands for outside or without pushes was written
/// before there were any, or for a camp that has none.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Form {
    version: u64,
    #[serde(deserialize_with = "objects")]
    logins: Vec<WrittenLogin>,
    #[serde(default, deserialize_with = "objects")]
    outside: Vec<OutsideCommand>,
    #[serde(default, deserialize_with = "objects")]
    pushes: Vec<PushAddress>,
    /// Whether the yes to a command named git was one to a doorman for git.
    /// `v1.6.0` wrote no such field, and ran that command only by `tenter outside git`.
    #[serde(default)]
    own_git_doorman: bool,
}

/// An agreement that is to be written.
#[derive(Serialize)]
pub(crate) struct ToSettle<'a> {
    version: u64,
    logins: &'a [WrittenLogin],
    #[serde(skip_serializing_if = "<[_]>::is_empty")]
    outside: &'a [OutsideCommand],
    #[serde(skip_serializing_if = "<[_]>::is_empty")]
    pushes: &'a [PushAddress],
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    own_git_doorman: bool,
}

/// Returns the agreement in the form that its file has.
pub(crate) fn settled_form(agreement: &Agreement) -> ToSettle<'_> {
    ToSettle {
        version: VERSION,
        logins: &agreement.logins,
        outside: &agreement.outside,
        pushes: &agreement.pushes,
        own_git_doorman: agreement.outside.iter().any(OutsideCommand::is_git_doorman),
    }
}

/// Returns what the content of the file says is settled. An empty file settles nothing.
/// A command named git is left out when the yes to it was not one to a doorman for git.
pub fn read_settled(content: &[u8]) -> Result<Agreement, UnreadForm> {
    if content.is_empty() {
        return Ok(Agreement::default());
    }
    let mut form: Form = match serde_json::from_slice(content) {
        Ok(Object(
            form @ Form {
                version: VERSION, ..
            },
        )) => form,
        _ => return Err(why_unread(content, VERSION..=VERSION, OLD_NAME)),
    };
    if !form.own_git_doorman {
        form.outside.retain(|command| !command.is_git_doorman());
    }
    Ok(Agreement {
        logins: form.logins,
        outside: form.outside,
        pushes: form.pushes,
    })
}

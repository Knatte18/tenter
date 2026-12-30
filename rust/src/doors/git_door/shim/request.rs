//! The form of a request to the git doorman, and the call that has the doorman do it.

use std::path::Path;

use serde::{Deserialize, Deserializer, Serialize};

use crate::doors::door::calling::{Call, Failed, Input};
use crate::escape::readable;
use crate::list::{Bytes, Text};
use crate::refusal::Refusal;

/// Where the doorman's socket lies in a tent.
const SOCKET: &str = "/run/tenter/sockets/door";

/// The version of the form that requests have.
pub(crate) const FORM_VERSION: u64 = 1;

/// The most bytes of a request.
pub(crate) const LONGEST_REQUEST: usize = 4 << 20;

/// Asks the doorman for one command of git.
/// In what is read, a field that is missing or `null` is empty, and an unknown field is passed over.
#[derive(Default, Serialize, Deserialize)]
pub struct Request {
    /// The full path of the working folder.
    #[serde(default, deserialize_with = "or_empty")]
    pub folder: Bytes,
    #[serde(default, deserialize_with = "or_empty")]
    pub command: String,
    /// The options without a text of their own, each in its long form when it has one.
    #[serde(default, deserialize_with = "or_empty")]
    pub options: Vec<String>,
    /// The message of a commit or a tag, when one is given.
    pub message: Option<Bytes>,
    /// The commit or branch that the command is about, as the agent named it.
    pub source: Option<Bytes>,
    /// The name of the branch or tag to make.
    pub new_name: Option<Bytes>,
    /// What the command is about, as git takes it on its command line, seen from the folder.
    #[serde(default, deserialize_with = "or_empty")]
    pub paths: Vec<Bytes>,
}

/// A request as it is sent.
#[derive(Serialize)]
struct Versioned<'a> {
    version: u64,
    #[serde(flatten)]
    request: &'a Request,
}

/// Reads a value that may be `null`, which is then empty.
fn or_empty<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::deserialize(deserializer)?.unwrap_or_default())
}

/// Has the doorman of the camp do what the request asks for, with the output and errors of this process,
/// and returns the exit code. The input of this process is left as it is.
/// A refusal says what the one in the tent can do about it.
pub fn ask(request: &Request) -> Result<u8, Refusal> {
    let version = FORM_VERSION;
    let content = serde_json::to_vec(&Versioned { version, request })
        .map_err(|error| Refusal::because("the request cannot be written", error))?;
    if content.len() > LONGEST_REQUEST {
        return Err(Refusal::new(format!(
            "the command holds more than the {LONGEST_REQUEST} bytes that the git doorman takes: \
             name fewer paths, or write a shorter message"
        )));
    }
    let text = |bytes: &[u8]| {
        Text::new(bytes.to_vec()).expect("no path and no text in JSON holds a zero byte")
    };
    let call = Call::new(vec![text(&content)], text(request.folder.as_bytes()));
    match call.make(Path::new(SOCKET), Input::Nothing) {
        // What the command did stands, also when a part of what it said could not be written.
        Err(Failed::NotCarried {
            code: Some(code), ..
        }) => Ok(code),
        made => made.map_err(explain),
    }
}

/// Returns the refusal for a call that did not end by itself.
fn explain(failed: Failed) -> Refusal {
    const WHAT_TO_DO: &str = "look with git status and git log at whether the command was done, \
        and when it was not, try again";
    match failed {
        Failed::NoDoor | Failed::Closed => Refusal::new(
            "the git doorman does not answer: someone outside the tent must run tenter up",
        ),
        Failed::Refused(reason) => Refusal::new(readable(reason.as_bytes())),
        Failed::Stopped(reason) => {
            let reason = readable(reason.as_bytes());
            Refusal::new(format!(
                "the git doorman cut off the command: {reason}: {WHAT_TO_DO}"
            ))
        }
        Failed::Lost => Refusal::new(format!("the git doorman gave no answer: {WHAT_TO_DO}")),
        Failed::NotCarried { error, .. } => Refusal::new(format!(
            "the git doorman's answer cannot be carried on: {error}: {WHAT_TO_DO}"
        )),
        Failed::Error(error) => Refusal::because("the git doorman cannot be reached", error),
    }
}

//! Has a command that the policy lists under `outside` run outside the tent that this process is in.

use std::env;
use std::ffi::OsString;
use std::os::unix::ffi::OsStringExt;
use std::path::Path;

use crate::doors::door::calling::{Call, Failed, Input, socket_in_tent};
use crate::escape::readable;
use crate::list::{HAS_OUTSIDE_COMMANDS_FILE, Text};
use crate::refusal::Refusal;

/// The name of the socket for these commands in the socket folder of each tent, which is also where the tent sees it.
pub(crate) const SOCKET_NAME: &str = "outside";

/// What each refusal of a call begins with.
const NOT_RUN: &str = "the command was not run outside";

/// Has the command run with the streams of this process, in the folder that this process is in,
/// and returns its exit code. The first of the words is the name that the policy lists it by.
pub(crate) fn run_outside(words: impl IntoIterator<Item = OsString>) -> Result<u8, Refusal> {
    let made = call_of(words)?.make(&socket_in_tent(SOCKET_NAME), Input::Own);
    made.map_err(explain)
}

/// Does as `run_outside`, for a caller that stands in the place of the command:
/// the exit code of a command that ended is returned also when a part of its output could not be written.
pub(crate) fn run_outside_in_place(
    words: impl IntoIterator<Item = OsString>,
) -> Result<u8, Refusal> {
    let made = call_of(words)?.make_in_place(&socket_in_tent(SOCKET_NAME), Input::Own);
    made.map_err(explain)
}

/// Returns the call for the command from the folder that this process is in.
fn call_of(words: impl IntoIterator<Item = OsString>) -> Result<Call, Refusal> {
    let folder = env::current_dir().map_err(|error| {
        let reason = format!("the current folder is not known: {error}");
        Refusal::because(NOT_RUN, reason)
    })?;
    let words = words.into_iter().map(text).collect();
    Ok(Call::new(words, text(folder.into_os_string())))
}

/// Returns the refusal for a call that did not end by itself.
fn explain(failed: Failed) -> Refusal {
    let not_run = |reason: String| Refusal::because(NOT_RUN, reason);
    match failed {
        Failed::NoDoor if !Path::new(HAS_OUTSIDE_COMMANDS_FILE).exists() => {
            not_run("the policy of this tent lists none under outside".into())
        }
        // A tent that was started while the door process was dead gets its socket from the next one.
        Failed::NoDoor | Failed::Closed => not_run(
            "the camp does not answer: someone outside the tent must run tenter up, \
             and start a new tent if that does not help"
                .into(),
        ),
        Failed::Refused(reason) => not_run(readable(reason.as_bytes())),
        Failed::Stopped(reason) => Refusal::because(
            "the command outside was cut off",
            readable(reason.as_bytes()),
        ),
        Failed::Lost => Refusal::because(
            "the command outside was cut off",
            "the door process of the camp is gone, and someone outside the tent must run tenter up",
        ),
        Failed::NotCarried { error, .. } | Failed::Error(error) => {
            Refusal::because("the command outside cannot be carried on", error)
        }
    }
}

/// Returns an argument or a path as a text.
fn text(text: OsString) -> Text {
    Text::new(text.into_vec()).expect("no argument and no path holds a zero byte")
}

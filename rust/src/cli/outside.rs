//! Does `tenter outside`, which an agent runs in its tent to have a command run outside it.

use std::env;
use std::ffi::OsString;
use std::os::unix::ffi::OsStringExt;
use std::path::Path;
use std::process::ExitCode;

use rustix::process::Signal;

use super::Machine;
use super::output::readable;
use crate::doorway::call::{Call, Failed};
use crate::kernel::{self, Action};
use crate::list::Text;
use crate::outside::SOCKET_NAME;
use crate::refusal::Refusal;

/// The folder in a tent with the sockets that lead out of it.
const SOCKETS_FOLDER: &str = "/run/tenter/sockets";

/// What each refusal of a call begins with, after what every refusal of tenter does.
const NOT_RUN: &str = "the command was not run outside";

/// Has the command run outside this tent, and returns its exit code.
/// The first argument is the name that the policy lists the command by.
pub fn outside(machine: &Machine, arguments: &[OsString]) -> Result<ExitCode, Refusal> {
    if !machine.is_tent()? {
        return Err(Refusal::new(
            "tenter outside works only in a tent: outside, run the command itself",
        ));
    }
    // A reader that has seen enough must not end this process before the command knows of it.
    kernel::set_action(Signal::PIPE, &Action::IGNORE)
        .map_err(|error| Refusal::because("a signal cannot be set", error))?;
    let folder = env::current_dir().map_err(|error| {
        let reason = format!("the current folder is not known: {error}");
        Refusal::because(NOT_RUN, reason)
    })?;
    let words = arguments.iter().cloned().map(text).collect();
    let call = Call::new(words, text(folder.into_os_string()));
    let made = call.make(&Path::new(SOCKETS_FOLDER).join(SOCKET_NAME));
    made.map(ExitCode::from).map_err(explain)
}

/// Returns the refusal for a call that did not end by itself.
fn explain(failed: Failed) -> Refusal {
    let not_run = |reason: String| Refusal::because(NOT_RUN, reason);
    match failed {
        Failed::NoDoor => not_run("the policy of this tent lists none under outside".into()),
        Failed::Closed => not_run(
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
        Failed::Error(error) => Refusal::because("the command outside cannot be carried on", error),
    }
}

/// Returns an argument or a path as a text.
fn text(text: OsString) -> Text {
    Text::new(text.into_vec()).expect("no argument and no path holds a zero byte")
}

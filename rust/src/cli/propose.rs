//! Does `tenter ask`, which an agent runs in its tent to ask for one line more in the policy.

use std::ffi::OsString;

use super::Machine;
use super::output::tell;
use crate::ask::request::send;
use crate::refusal::Refusal;

/// Sends the key, the value and the reason to the camp of this tent, and tells which number the proposal got.
pub fn propose(machine: &Machine, arguments: &[OsString]) -> Result<(), Refusal> {
    if !machine.is_tent()? {
        return Err(Refusal::new(
            "tenter ask works only in a tent: outside, write the line into the policy yourself",
        ));
    }
    let [key, value, reason] = arguments else {
        let count = arguments.len();
        return Err(Refusal::new(format!(
            "tenter ask takes a key, a value and a reason in quotes, and got {count} arguments: \
             tenter ask --help shows examples"
        )));
    };
    let [Some(key), Some(value), Some(reason)] = [key, value, reason].map(|text| text.to_str())
    else {
        return Err(Refusal::new("what you ask for must be text in UTF-8"));
    };
    let number = send(key, value, reason)?;
    let words = format!(
        "this is proposal {number}. Nothing is open yet: \
         someone outside must run tenter approve, and start a new tent after that"
    );
    tell(words.as_bytes());
    Ok(())
}

//! The kinds of place that close, lock, put in, empty or open sockets, the folders held in place, the covers over
//! sockets outside, and the check of the mounts.

use rustix::process::Pid;

use crate::list::{Kind, List, Place};
use crate::refusal::Refusal;
use crate::tent::Plan;

/// What was learned of the places when they were opened, for the check of the mounts. Nothing is kept yet.
#[derive(Default)]
pub struct Checks {}

/// Refuses a list with a kind of place that is not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    list.places
        .iter()
        .try_for_each(|place| refuse_kind(&place.kind))
}

/// Adds the mounts of a place of one of these kinds to the plan.
pub fn add_mount(_list: &List, place: &Place, _plan: &mut Plan) -> Result<(), Refusal> {
    refuse_kind(&place.kind)
}

/// Adds the mounts that hold in place the folders between a `write` place and the places in it. None is made yet.
pub fn hold_folders(_list: &List, _place: &Place, _plan: &mut Plan) -> Result<(), Refusal> {
    Ok(())
}

/// Adds the covers over the sockets outside that the places would open. None is made yet.
pub fn add_covers(_list: &List, _plan: &mut Plan) -> Result<(), Refusal> {
    Ok(())
}

/// Refuses a tent with a mount that did not land where it should. Nothing is checked yet.
/// `first_process` is the first process of the tent, which must be waiting for its start message.
pub fn check_mounts(_checks: &Checks, _first_process: Pid) -> Result<(), Refusal> {
    Ok(())
}

/// Refuses a kind that is not built.
fn refuse_kind(kind: &Kind) -> Result<(), Refusal> {
    let word = match kind {
        Kind::Read | Kind::Write | Kind::Link(_) => return Ok(()),
        Kind::ClosedFolder => "closed-folder",
        Kind::ClosedFile => "closed-file",
        Kind::Locked => "locked",
        Kind::PutIn(_) => "put-in",
        Kind::EmptyFolder => "empty-folder",
        Kind::Sockets => "sockets",
    };
    Err(Refusal::unbuilt(&format!("a place of the kind `{word}`")))
}

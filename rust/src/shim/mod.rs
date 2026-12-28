//! The program that stands where `git` is in the tent.

use crate::list::List;
use crate::refusal::Refusal;
use crate::tent::Plan;

/// Adds the mounts of the shim and of the real git to the plan. None is made yet.
/// The places must be in the plan already, so that the mount of a folder does not hide one of these.
pub fn add_mounts(_list: &List, _plan: &mut Plan) -> Result<(), Refusal> {
    Ok(())
}

/// Refuses a list with git, since the shim is not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    if list.git.is_some() {
        return Err(Refusal::unbuilt("the field `git`"));
    }
    Ok(())
}

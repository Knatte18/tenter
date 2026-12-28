//! The program that stands where `git` is in the tent.

use crate::list::List;
use crate::refusal::Refusal;

/// Refuses a list with git, since the shim is not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    if list.git.is_some() {
        return Err(Refusal::unbuilt("the field `git`"));
    }
    Ok(())
}

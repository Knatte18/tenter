//! The first program that stays beside the tent's program, and carries its connections to the sockets that lead out.

use crate::list::List;
use crate::refusal::Refusal;

/// Refuses a list with a field that needs a first program that stays, since that is not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    if list.socket_folder.is_some() {
        return Err(Refusal::unbuilt("the field `socket_folder`"));
    }
    if !list.relays.is_empty() {
        return Err(Refusal::unbuilt("the field `relays`"));
    }
    Ok(())
}

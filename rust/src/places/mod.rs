//! The kinds of place that close, lock, put in, empty or open sockets.

use crate::list::{Kind, List};
use crate::refusal::Refusal;

/// Refuses a list with a kind of place that is not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    for place in &list.places {
        let word = match place.kind {
            Kind::Read | Kind::Write | Kind::Link(_) => continue,
            Kind::ClosedFolder => "closed-folder",
            Kind::ClosedFile => "closed-file",
            Kind::Locked => "locked",
            Kind::PutIn(_) => "put-in",
            Kind::EmptyFolder => "empty-folder",
            Kind::Sockets => "sockets",
        };
        return Err(Refusal::unbuilt(&format!("a place of the kind `{word}`")));
    }
    Ok(())
}

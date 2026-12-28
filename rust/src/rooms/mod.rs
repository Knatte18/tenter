//! The tents that the git guard runs git in: read-only ones, and those that take one order after the other.

use crate::first::Role;
use crate::list::List;
use crate::refusal::Refusal;

/// Returns what the first program does in a git room, and nothing for any other tent. No room is made yet.
pub fn role(_list: &List) -> Option<Role> {
    None
}

/// Refuses a list with a field that only a git room has, since those are not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    let fields = [
        ("replaces_first", list.replaces_first),
        ("read_only", list.read_only),
        ("orders", list.orders.is_some()),
        ("order_filter", list.order_filter.is_some()),
    ];
    for (name, is_set) in fields {
        if is_set {
            return Err(Refusal::unbuilt(&format!("the field `{name}`")));
        }
    }
    Ok(())
}

//! What `tenter` is told about a tent, and what this program becomes when the tent is gone.

use crate::list::List;
use crate::refusal::Refusal;

/// Refuses a list that asks for word of the tent, for a command at its end or for no program, since those are not built.
pub fn refuse_unbuilt(list: &List) -> Result<(), Refusal> {
    let fields = [
        ("outcome_file", list.outcome_file.is_some()),
        ("first_process_file", list.first_process_file.is_some()),
        ("at_end", list.at_end.is_some()),
    ];
    for (name, is_set) in fields {
        if is_set {
            return Err(Refusal::unbuilt(&format!("the field `{name}`")));
        }
    }
    if list.program.is_none() {
        return Err(Refusal::unbuilt("no `program`"));
    }
    Ok(())
}

//! Does `tenter down`, which stops the tents and the camp of the current folder,
//! and takes back the yes to its logins and commands.

use std::collections::HashSet;
use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::ask::{ask, can_ask};
use super::output::{readable, tell, warn};
use super::{current_camp, kept_agreement, unread};
use crate::camp::{Camp, CampProcess, CampTent, Camps, Failure, StopWaits, lock_records};
use crate::guard::clear_killed;
use crate::outside::stop_left_commands;
use crate::refusal::Refusal;

/// Stops the camp that covers the current folder, with its live tents and its processes.
/// Every login and every command for outside of the camp counts as new after that.
/// It asks before it stops a tent, unless `is_sure` is true.
pub fn down(camps: &Camps, waits: StopWaits, is_sure: bool) -> Result<(), Refusal> {
    let found = current_camp(camps, "")?;
    mark_stopping(camps, &found, is_sure)?;
    camps
        .stop_tents(&found, waits)
        .and_then(|()| camps.stop_process(&found, CampProcess::Door, waits))
        .and_then(|()| camps.stop_process(&found, CampProcess::Daemon, waits))
        .map_err(|failure| unfinished(&failure))?;
    // Without the lock, a tenter up that has read the settled logins could keep them again.
    // The camp must be stopped also when there is no lock to take, as after the project was deleted.
    let _lock = lock_records(Path::new(OsStr::from_bytes(&found.tenter_folder))).ok();
    // The next tenter down finds the camp only while it is not removed, and must do this when it is cut off here.
    forget_logins(&found);
    // It takes long, so no lock on all camps is held meanwhile.
    // A tenter up that started the camp anew has a door process of its own, whose commands must live on.
    let is_stopping = camps
        .is_still_stopping(&found)
        .map_err(|failure| unfinished(&failure))?;
    if is_stopping {
        let camp_folder = camps.folder_of(Path::new(OsStr::from_bytes(&found.tenter_folder)));
        if let Err(error) = stop_left_commands(&camp_folder, waits.asked) {
            let start = "a command that ran outside may still run";
            warn(format!("{start}: {error}").as_bytes());
        }
    }
    camps
        .remove_stopped(&found, |camp_folder| {
            if let Err(left) = clear_killed(camp_folder) {
                let start = b"a git command that was cut off left something behind: ";
                warn(&[start.as_slice(), &left].concat());
            }
        })
        .map_err(|failure| unfinished(&failure))?;
    tell(
        &[
            b"the camp that covered ",
            found.path.as_slice(),
            b" is stopped",
        ]
        .concat(),
    );
    Ok(())
}

/// Takes back what the user said yes to for the camp, and tells the user when that cannot be done.
fn forget_logins(camp: &Camp) {
    let tenter_folder = Path::new(OsStr::from_bytes(&camp.tenter_folder));
    let forgotten = kept_agreement(tenter_folder)
        .map_err(|refusal| refusal.to_string().into_bytes())
        .and_then(|kept| kept.forget().map_err(|failure| failure.text()));
    if let Err(reason) = forgotten {
        let end = b", so the next tenter up may not ask about the logins and commands again: \
            put that right, and run tenter up and then tenter down";
        warn(&[&reason, end.as_slice()].concat());
    }
}

/// Returns the refusal for a camp that is stopping, and that is not stopped yet.
fn unfinished(failure: &Failure) -> Refusal {
    let reason = readable(&failure.text());
    Refusal::new(format!("{reason}: run tenter down again to finish"))
}

/// Marks the camp as stopping.
/// Unless `is_sure` is true, it first asks about every tent that is live then, also one that started during a question.
fn mark_stopping(camps: &Camps, camp: &Camp, is_sure: bool) -> Result<(), Refusal> {
    // A tent is known by its process, since the rest of what is written about it is filled in while it is made.
    let mut agreed = HashSet::new();
    loop {
        let unasked = camps
            .mark_stopping(camp, |tent| is_sure || agreed.contains(&tent.process_id))
            .map_err(|failure| unread(&failure))?;
        if unasked.is_empty() {
            return Ok(());
        }
        ask_to_stop(&unasked)?;
        agreed.extend(unasked.iter().map(|tent| tent.process_id));
    }
}

/// Asks whether the live tents are to be stopped. Every answer but a yes is a refusal.
fn ask_to_stop(live: &[CampTent]) -> Result<(), Refusal> {
    let named: Vec<&[u8]> = live
        .iter()
        .map(|tent| tent.description.as_slice())
        .collect();
    let start = b"the camp has live tents: ".as_slice();
    let text = [start, &named.join(b"; ".as_slice())].concat();
    if !can_ask() {
        let text = readable(&text);
        return Err(Refusal::new(format!(
            "{text}. There is no terminal to ask in, so run tenter down --yes to stop them"
        )));
    }
    tell(&text);
    if ask("tenter: stop them?")? {
        return Ok(());
    }
    Err(Refusal::new(
        "nothing was stopped, since the answer was not y",
    ))
}

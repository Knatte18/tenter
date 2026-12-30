//! Does `tenter down`, which stops the tents and the camp of the current folder.

use std::collections::HashSet;
use std::io::{self, BufRead, Write};

use rustix::termios::isatty;

use super::output::{readable, tell, warn};
use super::{current_camp, unread};
use crate::camp::{Camp, CampTent, Camps, Failure, StopWaits};
use crate::guard::clear_killed;
use crate::refusal::Refusal;

/// Stops the camp that covers the current folder, with its live tents and its daemon.
/// It asks before it stops a tent, unless `is_sure` is true.
pub fn down(camps: &Camps, waits: StopWaits, is_sure: bool) -> Result<(), Refusal> {
    let found = current_camp(camps, "")?;
    mark_stopping(camps, &found, is_sure)?;
    camps
        .stop_tents(&found, waits)
        .and_then(|()| camps.stop_daemon(&found, waits))
        .map_err(|failure| unfinished(&failure))?;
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
    if !isatty(io::stdin()) || !isatty(io::stderr()) {
        let text = readable(&text);
        return Err(Refusal::new(format!(
            "{text}. There is no terminal to ask in, so run tenter down --yes to stop them"
        )));
    }
    tell(&text);
    let is_yes =
        ask("stop them?").map_err(|error| Refusal::because("the answer cannot be read", error))?;
    if is_yes {
        return Ok(());
    }
    Err(Refusal::new(
        "nothing was stopped, since the answer was not y",
    ))
}

/// Asks the question in the terminal, and reports whether the answer is a yes. The end of the input is a no.
fn ask(question: &str) -> io::Result<bool> {
    write!(io::stderr(), "tenter: {question} [y/N] ")?;
    let mut answer = Vec::new();
    io::stdin().lock().read_until(b'\n', &mut answer)?;
    let answer = answer.trim_ascii().to_ascii_lowercase();
    Ok(answer == b"y" || answer == b"yes")
}

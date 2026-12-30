//! Does `tenter approve`, which shows what agents ask for and changes the policy by what the user agrees to.

use std::env;
use std::ffi::OsStr;
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::PathBuf;

use super::ask::{ask, can_ask};
use super::output::{readable, tell, warn};
use super::show::read_list;
use super::{Machine, current_camp, looked_up_folder, print, unread};
use crate::ask::{Bounds, Change, Line, NotChanged, Proposal, Proposals};
use crate::camp::{Camp, Camps, lock_records};
use crate::camp_path::POLICY_NAME;
use crate::look_up::{as_path, join};
use crate::refusal::Refusal;

/// The camp whose proposals are answered.
struct Answering<'a> {
    machine: &'a Machine,
    camp: Camp,
    /// The looked-up path of the current folder.
    folder: PathBuf,
    proposals: Proposals,
}

/// What came of a yes to a proposal.
enum Yes {
    /// The policy got the line, and the proposal is gone.
    Added,
    /// The policy had the line already, and the proposal is gone.
    Listed,
    /// The policy lacks the line or must be mended. The words say why, and are not safe to print.
    NotKept(Vec<u8>),
}

/// Asks about each waiting proposal in turn, or says yes to the one with the number.
/// Without a number and a terminal it only prints the proposals.
pub fn approve(camps: &Camps, machine: &Machine, number: Option<&OsStr>) -> Result<(), Refusal> {
    let camp = current_camp(camps, ": tenter up starts one")?;
    let answering = Answering {
        machine,
        folder: looked_up_folder()?,
        proposals: Proposals::in_records(camp.records_folder()),
        camp,
    };
    let waiting = answering.proposals.numbers().map_err(|error| {
        let folder = answering.proposals.folder();
        Refusal::because(&readable(folder.as_os_str().as_bytes()), error)
    })?;
    if let Some(number) = number {
        let number = number_in(number)?;
        if !waiting.contains(&number) {
            return Err(Refusal::new(format!("no proposal {number} waits")));
        }
        return answering.approve_unasked(number);
    }
    if waiting.is_empty() {
        tell(b"no agent asks for a change of the policy");
        return Ok(());
    }
    if can_ask() {
        answering.ask_about(&waiting)
    } else {
        answering.print_all(&waiting)
    }
}

/// Returns the number of a proposal that the argument holds.
fn number_in(argument: &OsStr) -> Result<u64, Refusal> {
    let number = argument.to_str().and_then(|number| number.parse().ok());
    number.ok_or_else(|| {
        let argument = readable(argument.as_bytes());
        Refusal::new(format!(
            "tenter approve takes the number of a proposal, such as 7, and got {argument}"
        ))
    })
}

impl Answering<'_> {
    /// Returns what the policy as it is now says about the lines that an agent can ask for.
    fn bounds(&self) -> Result<Bounds, Refusal> {
        let read = read_list(self.machine, &self.camp, &self.folder)?;
        if let Err(refused) = &read.list {
            return Err(Refusal::new(readable(&refused.words())));
        }
        Ok(Bounds::of_policy(read).expect("the policy gave a finished list"))
    }

    /// Returns the same as `bounds`, while no other tenter changes the policy or the packs.
    fn bounds_now(&self) -> Result<Bounds, Refusal> {
        let _lock = self
            .camp
            .share_records()
            .map_err(|failure| unread(&failure))?;
        self.bounds()
    }

    /// Returns the proposal with the number when it keeps every rule.
    /// The error names its file and says what is wrong, in words that are not safe to print.
    fn checked(&self, number: u64, bounds: &Bounds) -> Result<Proposal, Vec<u8>> {
        let read = self.proposals.read(number);
        let checked = read.and_then(|proposal| {
            bounds.check(&proposal.line)?;
            Ok(proposal)
        });
        checked.map_err(|fault| {
            let file = self.proposals.file(number);
            let words = format!(": this proposal cannot be approved, so remove the file: {fault}");
            [file.as_os_str().as_bytes(), words.as_bytes()].concat()
        })
    }

    /// Asks about each of the proposals, and does what the user answers. One that breaks a rule is only named.
    fn ask_about(&self, waiting: &[u64]) -> Result<(), Refusal> {
        let mut bounds = self.bounds_now()?;
        for &number in waiting {
            let proposal = match self.checked(number, &bounds) {
                Ok(proposal) => proposal,
                Err(words) => {
                    warn(&words);
                    continue;
                }
            };
            write!(io::stderr(), "{}", shown(number, &proposal)).map_err(|error| {
                Refusal::because(
                    "the proposal cannot be shown, so nothing was changed",
                    error,
                )
            })?;
            if !ask("Approve?")? {
                self.discard(number)?;
                continue;
            }
            match self.accept(number, &proposal)? {
                Yes::Added => {
                    tell(b"the policy has the line now, which holds from the next tent");
                    // The next proposal is judged by the policy with this line in it.
                    bounds = self.bounds_now()?;
                }
                Yes::Listed => {
                    let words =
                        format!("proposal {number} is gone: the policy has the line already");
                    tell(words.as_bytes());
                }
                Yes::NotKept(words) => warn(&words),
            }
        }
        Ok(())
    }

    /// Prints each of the proposals that keeps every rule, and names the others.
    fn print_all(&self, waiting: &[u64]) -> Result<(), Refusal> {
        let bounds = self.bounds_now()?;
        for &number in waiting {
            match self.checked(number, &bounds) {
                Ok(proposal) => print(&shown(number, &proposal))?,
                Err(words) => warn(&words),
            }
        }
        tell(b"nothing was changed: tenter approve and the number of a proposal says yes to it");
        Ok(())
    }

    /// Changes the policy by the proposal with the number, and prints the line that was added.
    fn approve_unasked(&self, number: u64) -> Result<(), Refusal> {
        let refuse = |words: Vec<u8>| Refusal::new(readable(&words));
        let proposal = self.checked(number, &self.bounds_now()?).map_err(refuse)?;
        match self.accept(number, &proposal)? {
            Yes::Added => {
                print(&format!(
                    "+ {}\n",
                    readable(proposal.line.text().as_bytes())
                ))?;
                tell(b"the policy has the line now, which holds from the next tent");
            }
            Yes::Listed => tell(b"the policy has the line already, so nothing was added"),
            Yes::NotKept(words) => return Err(refuse(words)),
        }
        Ok(())
    }

    /// Removes the proposal with the number after a no, while no other tenter accepts it, and tells what came of it.
    fn discard(&self, number: u64) -> Result<(), Refusal> {
        let _lock =
            lock_records(as_path(&self.camp.tenter_folder)).map_err(|failure| unread(&failure))?;
        let words = if self.remove(number)? {
            format!("proposal {number} was refused and is gone")
        } else {
            format!("proposal {number} was answered meanwhile")
        };
        tell(words.as_bytes());
        Ok(())
    }

    /// Adds the line of the proposal with the number to the policy, and removes the proposal once the policy has it.
    /// No other tenter changes the policy or accepts a proposal meanwhile.
    fn accept(&self, number: u64, proposal: &Proposal) -> Result<Yes, Refusal> {
        let _lock = match lock_records(as_path(&self.camp.tenter_folder)) {
            Ok(lock) => lock,
            Err(failure) => return Ok(Yes::NotKept(failure.text())),
        };
        let yes = match self.add_line(number, &proposal.line) {
            Ok(yes) => yes,
            Err(words) => return Ok(Yes::NotKept(words)),
        };
        self.remove(number)?;
        Ok(yes)
    }

    /// Adds the line to the policy, when the proposal with the number still waits, the policy as it is now
    /// lets an agent ask for the line, and the policy with the line still lets a tent start.
    /// The caller must hold the lock on the records.
    /// The error says why the policy lacks the line or must be mended, in words that are not safe to print.
    fn add_line(&self, number: u64, line: &Line) -> Result<Yes, Vec<u8>> {
        let policy = join(&self.camp.tenter_folder, POLICY_NAME);
        let about_policy = |words: String| [policy.as_slice(), words.as_bytes()].concat();
        let unchanged = |why: String| about_policy(format!(" was not changed: {why}"));
        let waiting = self.proposals.numbers();
        if !waiting
            .map_err(|error| unchanged(error.to_string()))?
            .contains(&number)
        {
            return Err(unchanged(format!(
                "proposal {number} was answered meanwhile"
            )));
        }
        let bounds = self
            .bounds()
            .map_err(|refusal| unchanged(refusal.to_string()))?;
        bounds.check(line).map_err(&unchanged)?;
        let undo = match Change::of(as_path(&policy), line).and_then(Change::make) {
            Ok(undo) => undo,
            Err(NotChanged::Listed) => return Ok(Yes::Listed),
            Err(reason) => return Err(unchanged(why_not_changed(reason, line))),
        };
        // A line can pass the check and still stop every tent, such as a path through a link that an agent made.
        let Err(refusal) = self.bounds() else {
            return Ok(Yes::Added);
        };
        Err(match undo.make() {
            Ok(_) => unchanged(format!(
                "the line was not kept, since the policy with it is refused: {refusal}"
            )),
            Err(failure) => {
                let why = match failure {
                    NotChanged::Failed(error) => error.to_string(),
                    _ => "it was saved meanwhile".to_owned(),
                };
                about_policy(format!(
                    " holds the line and must be mended by hand, since it is refused: {refusal}. \
                     The line could not be taken out: {why}"
                ))
            }
        })
    }

    /// Removes the proposal with the number. Reports whether it was still there.
    fn remove(&self, number: u64) -> Result<bool, Refusal> {
        match self.proposals.remove(number) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(false),
            removed => removed.map(|()| true).map_err(|error| {
                let file = self.proposals.file(number);
                let file = readable(file.as_os_str().as_bytes());
                Refusal::because(
                    &format!("remove {file} yourself, since it is answered"),
                    error,
                )
            }),
        }
    }
}

/// Returns why the policy is as it was, when the line could not be put in it.
fn why_not_changed(reason: NotChanged, line: &Line) -> String {
    match reason {
        NotChanged::Unclear => format!(
            "tenter cannot add the line and be sure that the rest stays the same, \
             so write it yourself: {}",
            line.text()
        ),
        NotChanged::Meanwhile => "it was saved meanwhile, so run tenter approve again".to_owned(),
        NotChanged::Listed => "it lists the value already".to_owned(),
        NotChanged::Failed(error) => {
            format!("{error}. To add the line yourself, write: {}", line.text())
        }
    }
}

/// Returns the proposal as the user sees it, with the line last.
fn shown(number: u64, proposal: &Proposal) -> String {
    let folder = readable(&seen_from_home(proposal.folder.as_bytes()));
    let reason = readable(proposal.reason().as_bytes());
    let line = readable(proposal.line.text().as_bytes());
    format!("Proposal {number}. The agent in {folder} says: {reason}\nIt asks for:\n  + {line}\n")
}

/// Returns the full path with a `~` in place of the home folder, when it lies there.
fn seen_from_home(path: &[u8]) -> Vec<u8> {
    let home = env::var_os("HOME").unwrap_or_default().into_vec();
    let rest = path.strip_prefix(home.as_slice());
    match rest.filter(|rest| home.len() > 1 && (rest.is_empty() || rest.starts_with(b"/"))) {
        Some(rest) => [b"~", rest].concat(),
        None => path.to_vec(),
    }
}

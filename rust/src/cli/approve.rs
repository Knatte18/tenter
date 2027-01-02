//! Does `tenter approve`, which shows what agents ask for and changes the policy by what the user agrees to.

use std::ffi::OsStr;
use std::fs;
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use super::ask::{ask, can_ask};
use super::output::{readable, tell, warn};
use super::show::read_list;
use super::{Machine, current_camp, print, unread};
use crate::NOT_STARTED;
use crate::ask::{Bounds, Change, Line, NotChanged, Proposal, Proposals};
use crate::camp::{Camp, Camps, lock_records};
use crate::camp_path::POLICY_NAME;
use crate::list::is_covered;
use crate::look_up::{as_path, join};
use crate::refusal::Refusal;

/// The camp whose proposals are answered.
struct Answering<'a> {
    machine: &'a Machine,
    camp: Camp,
    proposals: Proposals,
}

/// What the policy says about the lines that agents ask for, in tents that are started in one folder.
struct Judging {
    /// The looked-up path of the folder.
    folder: PathBuf,
    bounds: Bounds,
}

/// What tenter says when the policy has got a line.
const ADDED: &[u8] =
    b"the policy has the line now, which holds for an agent that is started after this";

/// What came of a yes to a proposal.
enum Yes {
    /// The policy got the line, and the proposal is gone.
    Added,
    /// The policy needs no such line, for the reason given, and the proposal is gone.
    Needless(String),
    /// The policy lacks the line or must be mended.
    /// The words say why and what became of the proposal, and are not safe to print.
    NotKept(Vec<u8>),
}

/// Asks about each waiting proposal in turn, or says yes to the one with the number.
/// Without a number and a terminal it only prints the proposals.
/// The exit code says whether every yes was carried out.
pub fn approve(
    camps: &Camps,
    machine: &Machine,
    number: Option<&OsStr>,
) -> Result<ExitCode, Refusal> {
    let camp = current_camp(camps, ": tenter up starts one")?;
    let answering = Answering {
        machine,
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
        answering.approve_unasked(number)?;
    } else if waiting.is_empty() {
        tell(b"no agent asks for a change of the policy");
    } else if !can_ask() {
        answering.print_all(&waiting)?;
    } else if !answering.ask_about(&waiting)? {
        return Ok(ExitCode::from(NOT_STARTED));
    }
    Ok(ExitCode::SUCCESS)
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
    /// Returns the looked-up folder that the agent of the proposal works in,
    /// and the one that the camp covers when that folder lies outside it or is gone.
    fn folder_of(&self, proposal: &Proposal) -> PathBuf {
        let folder = fs::canonicalize(proposal.folder.as_path()).ok();
        let folder = folder.filter(|folder| {
            folder.is_dir() && is_covered(folder.as_os_str().as_bytes(), &self.camp.path)
        });
        folder.unwrap_or_else(|| self.covered_folder())
    }

    /// Returns the looked-up folder that the camp covers.
    fn covered_folder(&self) -> PathBuf {
        as_path(&self.camp.path).to_path_buf()
    }

    /// Returns what the policy as it is now says about the lines that an agent in a tent started in the folder can ask for.
    fn bounds(&self, folder: &Path) -> Result<Bounds, Refusal> {
        let read = read_list(self.machine, &self.camp, folder, Vec::new())?;
        if let Err(refused) = &read.list {
            return Err(Refusal::new(readable(&refused.words())));
        }
        Ok(Bounds::of_policy(read).expect("the policy gave a finished list"))
    }

    /// Returns the same as `bounds`, while no other tenter changes the policy or the packs.
    fn bounds_now(&self, folder: PathBuf) -> Result<Judging, Refusal> {
        let _lock = self
            .camp
            .share_records()
            .map_err(|failure| unread(&failure))?;
        let bounds = self.bounds(&folder)?;
        Ok(Judging { folder, bounds })
    }

    /// Returns the proposal with the number when it keeps every rule.
    /// `judging` is replaced when it does not hold for the folder that the agent of the proposal works in.
    /// The inner error names the file of the proposal and says what is wrong, in words that are not safe to print.
    fn checked(
        &self,
        number: u64,
        judging: &mut Judging,
    ) -> Result<Result<Proposal, Vec<u8>>, Refusal> {
        let read = self.proposals.read(number);
        if let Ok(proposal) = &read {
            let folder = self.folder_of(proposal);
            if folder != judging.folder {
                *judging = self.bounds_now(folder)?;
            }
        }
        let checked = read.and_then(|proposal| {
            judging.bounds.check(&proposal.line)?;
            Ok(proposal)
        });
        Ok(checked.map_err(|fault| {
            let file = self.proposals.file(number);
            let words = format!(": this proposal cannot be approved, so remove the file: {fault}");
            [file.as_os_str().as_bytes(), words.as_bytes()].concat()
        }))
    }

    /// Asks about each of the proposals, and does what the user answers. One that breaks a rule is only named.
    /// Reports whether every yes was carried out.
    fn ask_about(&self, waiting: &[u64]) -> Result<bool, Refusal> {
        let mut judging = self.bounds_now(self.covered_folder())?;
        let mut is_all_done = true;
        for &number in waiting {
            let proposal = match self.checked(number, &mut judging)? {
                Ok(proposal) => proposal,
                Err(words) => {
                    warn(&words);
                    continue;
                }
            };
            let question = shown(number, &proposal, &judging.bounds);
            write!(io::stderr(), "{question}").map_err(|error| {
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
                    tell(ADDED);
                    // The next proposal is judged by the policy with this line in it.
                    judging = self.bounds_now(judging.folder)?;
                }
                Yes::Needless(why) => tell(needless(number, &why).as_bytes()),
                Yes::NotKept(words) => {
                    warn(&words);
                    is_all_done = false;
                }
            }
        }
        Ok(is_all_done)
    }

    /// Prints each of the proposals that keeps every rule, and names the others.
    fn print_all(&self, waiting: &[u64]) -> Result<(), Refusal> {
        let mut judging = self.bounds_now(self.covered_folder())?;
        for &number in waiting {
            match self.checked(number, &mut judging)? {
                Ok(proposal) => print(&shown(number, &proposal, &judging.bounds))?,
                Err(words) => warn(&words),
            }
        }
        tell(b"nothing was changed: tenter approve and the number of a proposal says yes to it");
        Ok(())
    }

    /// Changes the policy by the proposal with the number, and prints the line that was added.
    fn approve_unasked(&self, number: u64) -> Result<(), Refusal> {
        let refuse = |words: Vec<u8>| Refusal::new(readable(&words));
        // Without a fault mended or the file removed, tenter approve can ask about no proposal.
        let stopped = |why: &[u8]| {
            let end = format!(". Proposal {number} still waits");
            refuse([b"nothing was changed: ".as_slice(), why, end.as_bytes()].concat())
        };
        let unread = |refusal: Refusal| stopped(refusal.to_string().as_bytes());
        let mut judging = self.bounds_now(self.covered_folder()).map_err(unread)?;
        let proposal = self
            .checked(number, &mut judging)
            .map_err(unread)?
            .map_err(|words| stopped(&words))?;
        match self.accept(number, &proposal)? {
            Yes::Added => {
                print(&format!(
                    "+ {}\n",
                    readable(proposal.line.text().as_bytes())
                ))?;
                tell(ADDED);
            }
            Yes::Needless(why) => tell(needless(number, &why).as_bytes()),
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

    /// Adds the line of the proposal with the number to the policy, unless that would open nothing new,
    /// and removes the proposal once nothing is left to add.
    /// No other tenter changes the policy or accepts a proposal meanwhile.
    fn accept(&self, number: u64, proposal: &Proposal) -> Result<Yes, Refusal> {
        let _lock = match lock_records(as_path(&self.camp.tenter_folder)) {
            Ok(lock) => lock,
            Err(failure) => return Ok(Yes::NotKept(unchanged(number, &failure.text()))),
        };
        let yes = match self.add_line(number, &proposal.line, &self.folder_of(proposal)) {
            Ok(yes) => yes,
            Err(words) => return Ok(Yes::NotKept(words)),
        };
        self.remove(number)?;
        Ok(yes)
    }

    /// Adds the line to the policy, when the proposal with the number still waits, the policy as it is now
    /// lets an agent ask for the line, does not open it already and does not hold its path to reading,
    /// the line takes writing away from no place, and the policy with the line still lets a tent start.
    /// All of it is judged for a tent that is started in the folder.
    /// The caller must hold the lock on the records.
    /// The error says why the policy lacks the line or must be mended, and what became of the proposal,
    /// in words that are not safe to print.
    fn add_line(&self, number: u64, line: &Line, folder: &Path) -> Result<Yes, Vec<u8>> {
        let unchanged = |why: &[u8]| unchanged(number, why);
        let waiting = self.proposals.numbers();
        if !waiting
            .map_err(|error| unchanged(error.to_string().as_bytes()))?
            .contains(&number)
        {
            let words = format!("nothing was changed: proposal {number} was answered meanwhile");
            return Err(words.into_bytes());
        }
        let bounds = self
            .bounds(folder)
            .map_err(|refusal| unchanged(refusal.to_string().as_bytes()))?;
        bounds.check(line).map_err(|fault| {
            let start = format!(
                "nothing was changed: {fault}. Proposal {number} still waits, and cannot be approved \
                 by the policy as it is now. To be rid of it, remove the file "
            );
            let file = self.proposals.file(number);
            [start.as_bytes(), file.as_os_str().as_bytes()].concat()
        })?;
        if let Some(words) = bounds.opened_already(line) {
            return Ok(Yes::Needless(format!("{} {words}", line.value())));
        }
        if let Some(why) = bounds.why_held_to_reading(line) {
            return Err(unchanged(why.as_bytes()));
        }
        if let Some(why) = bounds.why_takes_writing(line) {
            return Err(unchanged(&why));
        }
        let policy = join(&self.camp.tenter_folder, POLICY_NAME);
        let undo = match Change::of(as_path(&policy), line).and_then(Change::make) {
            Ok(undo) => undo,
            Err(NotChanged::Listed) => {
                return Ok(Yes::Needless("the policy has the line already".to_owned()));
            }
            Err(reason) => return Err(unchanged(why_not_changed(reason, line).as_bytes())),
        };
        // A line can pass the check and still stop every tent, such as a path through a link that an agent made.
        let Some(refused) = self.refusal_now(&policy, folder) else {
            return Ok(Yes::Added);
        };
        Err(match undo.make() {
            Ok(_) => {
                let start = b"no tent could start with the line in the policy, since ";
                unchanged(&[start, refused.as_slice()].concat())
            }
            Err(failure) => {
                let why = match failure {
                    NotChanged::Failed(error) => error.to_string(),
                    _ => "it was saved meanwhile".to_owned(),
                };
                let end = format!(
                    ". The line could not be taken out: {why}. Proposal {number} still waits, \
                     and a no in tenter approve removes it once the policy is mended"
                );
                let middle =
                    b" holds the line and must be mended by hand, since no tent can start with it: ";
                [&policy, middle.as_slice(), &refused, end.as_bytes()].concat()
            }
        })
    }

    /// Returns why no tent can start in the folder by the policy at the path as it is now,
    /// in words that are not safe to print.
    /// They do not begin with a line of that policy. There is nothing when a tent can start.
    fn refusal_now(&self, policy: &[u8], folder: &Path) -> Option<Vec<u8>> {
        match read_list(self.machine, &self.camp, folder, Vec::new()) {
            Ok(read) => read.list.err().map(|refused| refused.words_beside(policy)),
            Err(refusal) => Some(refusal.to_string().into_bytes()),
        }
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

/// Returns the words for a yes that changed nothing, for the reason given, and left the proposal with the number.
fn unchanged(number: u64, why: &[u8]) -> Vec<u8> {
    let end = format!(
        ". Proposal {number} still waits: tenter approve asks about it again, and a no removes it"
    );
    [b"nothing was changed: ".as_slice(), why, end.as_bytes()].concat()
}

/// Returns the words for a yes to the proposal with the number that added no line, for the reason given.
fn needless(number: u64, why: &str) -> String {
    format!("proposal {number} is gone, and nothing was added: {why}")
}

/// Returns why the policy is as it was, when the line could not be put in it.
fn why_not_changed(reason: NotChanged, line: &Line) -> String {
    match reason {
        NotChanged::Unclear => format!(
            "tenter cannot add the line and be sure that the rest stays the same, \
             so write it yourself: {}",
            line.text()
        ),
        NotChanged::Meanwhile => "the policy was saved meanwhile".to_owned(),
        NotChanged::Listed => "the policy has the line already".to_owned(),
        NotChanged::Failed(error) => {
            format!(
                "the policy cannot be changed: {error}. To add the line yourself, write: {}",
                line.text()
            )
        }
    }
}

/// Returns the proposal as the user sees it, with what a yes does, and the line last.
fn shown(number: u64, proposal: &Proposal, bounds: &Bounds) -> String {
    let folder = readable(&bounds.seen_from_home(proposal.folder.as_bytes()));
    let reason = readable(proposal.reason().as_bytes());
    let meaning = readable(&bounds.meaning(&proposal.line));
    let line = readable(proposal.line.text().as_bytes());
    format!(
        "Proposal {number}. The agent in {folder} says: {reason}\n{meaning}\nIt asks for:\n  + {line}\n"
    )
}

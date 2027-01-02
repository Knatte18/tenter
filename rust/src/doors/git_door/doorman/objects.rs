//! Finds out whether the repository has the content of the files that a command would write.
//! Git removes a file before it reads what goes in its place, so a content that is missing would cost the file.

use std::collections::{BTreeMap, BTreeSet};
use std::fs;

use super::changes::Planned;
use super::commands::own_answer;
use super::covers::split_zero;
use super::rooms::{Done, Room, Unanswered};
use super::settings::Purpose;
use crate::doors::door::waiting::Ends;
use crate::look_up::as_path;

/// What follows the name of an object that git has not found.
const MISSING: &[u8] = b" missing";

/// What git says when it lacks something that it had to read.
const LACKED: [&[u8]; 3] = [b"unable to read", b"could not fetch", b"bad tree object"];

/// What is said of a partial clone that lacks what a command needs, after the words that name it.
const PARTIAL_CLONE: &str = "a partial clone and the git door fetches nothing: nothing was changed. \
    Someone outside must run the command, or fetch what is missing";

impl Room {
    /// Refuses the git command with the name when the repository lacks an object that it would write to a file.
    /// `objects` has the name of the object for each file, as seen from the top folder.
    /// The words of a refusal are not safe to print.
    pub(super) fn refuse_missing_objects(
        &mut self,
        name: &str,
        objects: &BTreeMap<Vec<u8>, Vec<u8>>,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        if objects.is_empty() {
            return Ok(());
        }
        let mut question = self.git(Purpose::Question, ["cat-file", "--batch-check"]);
        for id in objects.values() {
            question.input.extend_from_slice(id);
            question.input.push(b'\n');
        }
        let done = self.ask(question, &[], ends)?;
        // Git answers with one line for each object, in the order they were asked for.
        let answers = done.output.split(|&byte| byte == b'\n');
        let mut answered = objects.keys().zip(answers);
        let Some((file, _)) = answered.find(|(_, answer)| answer.ends_with(MISSING)) else {
            return Ok(());
        };
        let why = if self.own.is_partial_clone() {
            format!(", since it is {PARTIAL_CLONE}")
        } else {
            ": nothing was changed. Someone outside must look at the repository".to_owned()
        };
        Err([
            format!("git {name} would write ").as_bytes(),
            file,
            b", whose content the repository lacks",
            why.as_bytes(),
        ]
        .concat())
    }

    /// Takes out of what is planned the objects and links of files that are not on the disk and lie outside
    /// a sparse checkout, which a git that moves to another commit does not write.
    /// All stay when git cannot say which files lie outside.
    /// The words of a refusal are not safe to print.
    pub(super) fn leave_out_sparse(
        &mut self,
        planned: &mut Planned,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        if !self.own.is_sparse_checkout() {
            return Ok(());
        }
        let is_absent =
            |file: &&Vec<u8>| fs::symlink_metadata(as_path(&self.in_checkout(file))).is_err();
        let links = planned.links.iter().map(|link| &link.file);
        let files = planned.objects.keys().chain(links);
        let absent: BTreeSet<Vec<u8>> = files.filter(is_absent).cloned().collect();
        if absent.is_empty() {
            return Ok(());
        }
        let mut question = self.git(Purpose::Question, ["sparse-checkout", "check-rules", "-z"]);
        question.folder = Some(as_path(self.top()).to_path_buf());
        for file in &absent {
            question.input.extend_from_slice(file);
            question.input.push(0);
        }
        // Git prints back the files that lie inside the sparse checkout.
        let done = match self.question(question, &[], ends) {
            Ok(done) => done,
            // An older git has no such question.
            Err(Unanswered::Git { .. }) => return Ok(()),
            Err(unanswered) => return Err(unanswered.into()),
        };
        let inside: BTreeSet<&[u8]> = split_zero(&done.output).into_iter().collect();
        let is_written = |file: &[u8]| !absent.contains(file) || inside.contains(file);
        planned.objects.retain(|file, _| is_written(file));
        planned.links.retain(|link| is_written(&link.file));
        Ok(())
    }

    /// Returns the answer to a command whose changes git could not work out.
    /// In a partial clone that lacks what git had to read, it also says who can help.
    /// The words of a refusal are not safe to print.
    pub(super) fn answer_unplanned(&self, unanswered: Unanswered) -> Result<Done, Vec<u8>> {
        let mut done = own_answer(unanswered)?;
        let has_said = |words: &&[u8]| done.errors.windows(words.len()).any(|part| part == *words);
        if self.own.is_partial_clone() && LACKED.iter().any(has_said) {
            let line = format!("tenter: the repository is {PARTIAL_CLONE}\n");
            done.errors.extend_from_slice(line.as_bytes());
        }
        Ok(done)
    }
}

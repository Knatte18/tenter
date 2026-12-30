//! Finds out whether a commit was made when git ended as if it was not.

use std::time::{Duration, Instant};

use super::rooms::{Room, Unanswered};
use super::settings::Purpose;
use crate::doors::door::waiting::Ends;

/// How long git may take to say what the last commit is, after a commit that failed or was stopped.
const LONGEST_CHECK: Duration = Duration::from_secs(5);

/// What begins the line that git adds to a message for the option `--signoff`.
const SIGNED_OFF: &[u8] = b"Signed-off-by:";

impl Room {
    /// Returns the name of the last commit, and nothing when there is none yet.
    pub(super) fn head(&mut self, ends: &Ends) -> Result<Vec<u8>, Unanswered> {
        const NONE_FOUND: u8 = 1;
        let question = self.git(
            Purpose::Question,
            ["rev-parse", "--verify", "--quiet", "HEAD"],
        );
        let done = self.question(question, &[NONE_FOUND], ends)?;
        Ok(done.output.trim_ascii().to_vec())
    }

    /// Reports whether the last commit is one with the message, made right after the commit `before`,
    /// which is empty when there was none. It reports false when nobody waits for the answer any longer.
    pub(super) fn has_committed(&mut self, before: &[u8], message: &[u8], ends: &Ends) -> bool {
        if ends.is_abandoned() {
            return false;
        }
        // The time of the command itself may be over.
        let limited = Ends {
            deadline: Some(Instant::now() + LONGEST_CHECK),
            ..Ends::default()
        };
        let question = self.git(Purpose::Question, ["cat-file", "commit", "HEAD"]);
        let Ok(done) = self.question(question, &[], &limited) else {
            return false;
        };
        let commit = done.output;
        let end = commit.windows(2).position(|two| two == b"\n\n");
        let (headers, written) = match end {
            Some(at) => (&commit[..at], &commit[at + 2..]),
            None => (&commit[..], &b""[..]),
        };
        let parent = headers
            .split(|&byte| byte == b'\n')
            .find_map(|line| line.strip_prefix(b"parent "))
            .unwrap_or_default();
        parent == before && lines_of(written) == lines_of(message)
    }
}

/// Returns the lines of a commit message that git leaves as they are: those that hold text and sign nothing off.
/// Git may remove the spaces that end a line, so they are left out.
fn lines_of(message: &[u8]) -> Vec<&[u8]> {
    message
        .split(|&byte| byte == b'\n')
        .map(|mut line| {
            while let [rest @ .., b' ' | b'\t' | b'\r' | 0x0b | 0x0c] = line {
                line = rest;
            }
            line
        })
        .filter(|line| !line.is_empty() && !line.starts_with(SIGNED_OFF))
        .collect()
}

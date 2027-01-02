//! Says what to change when a process was killed while a tent with a limit on its memory was made or started.

use super::gone::limit_line;
use crate::escape;
use crate::finished::MemoryLimit;
use crate::refusal::Refusal;

/// What stands in the words about a process that was killed: the name of the signal when the process was
/// waited for here, and 128 and its number as an exit status when another process passed its end on.
const KILLED: [&[u8]; 2] = [b"SIGKILL", b"exit status: 137"];

/// Reports whether the words about how a process ended say that it was killed.
pub(crate) fn says_killed(said: &[u8]) -> bool {
    KILLED
        .iter()
        .any(|killed| said.windows(killed.len()).any(|words| words == *killed))
}

/// Returns what the user can do about a refusal that a limit too low to make a tent gives,
/// and nothing for any other refusal. The words are safe to print.
pub(crate) fn advice_on_low_limit(refusal: &Refusal, limit: &MemoryLimit) -> Option<String> {
    let (Refusal::Bwrap { said } | Refusal::EndedEarly { said }) = refusal else {
        return None;
    };
    says_killed(said).then(|| {
        let line = escape::readable(&limit_line(limit));
        format!(
            "the limit on its memory may be too low to make a tent at all: raise the line memory ({line}), \
             or start tenter where it may use more memory when its own limit is the lower one"
        )
    })
}

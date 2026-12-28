//! Keeps one program from starting another one, and from having another process start one.

use std::io;
use std::sync::Arc;

use landlock::{
    AccessFs, CompatLevel, Compatible, Ruleset, RulesetAttr, RulesetCreated, RulesetError,
};
use rustix::io::Errno;
use seccompiler::{apply_filter, sock_filter};

use crate::first::{from_landlock, is_missing};
use crate::list::Bytes;

/// The most instructions that a filter can have, since the kernel gets their number in 16 bits.
const MOST_STEPS: usize = u16::MAX as usize;

/// The size of an instruction in the kernel's own format.
const STEP_SIZE: usize = 8;

/// The locks for one program, ready to be set.
pub struct Alone {
    /// `None` on a Linux without Landlock, and once they are set.
    rules: Option<RulesetCreated>,
    steps: Arc<[sock_filter]>,
}

impl Alone {
    /// Makes the locks ready, with the instructions of a system call filter.
    pub fn ready(steps: Arc<[sock_filter]>) -> io::Result<Self> {
        Ok(Self {
            rules: rules()?,
            steps,
        })
    }

    /// Sets the locks on this process, which must have only one thread, and on the program that it becomes.
    /// It takes no memory, and changes nothing when it is called again but to add the filter once more.
    pub fn set(&mut self) -> io::Result<()> {
        if let Some(rules) = self.rules.take() {
            rules.restrict_self().map_err(from_landlock)?;
        }
        // The filter can refuse the calls that set the other lock, so it comes last.
        apply_filter(&self.steps).map_err(|error| match error {
            seccompiler::Error::Prctl(error) | seccompiler::Error::Seccomp(error) => error,
            _ => Errno::INVAL.into(),
        })
    }
}

/// Returns the instructions of a system call filter in the kernel's own format.
/// It returns `None` when there are none, when the last is cut off, and when they are more than the kernel takes.
pub fn steps_of(filter: &Bytes) -> Option<Vec<sock_filter>> {
    let (steps, rest) = filter.as_bytes().as_chunks::<STEP_SIZE>();
    if steps.is_empty() || !rest.is_empty() || steps.len() > MOST_STEPS {
        return None;
    }
    let step = |&[code_0, code_1, jt, jf, k @ ..]: &[u8; STEP_SIZE]| sock_filter {
        code: u16::from_ne_bytes([code_0, code_1]),
        jt,
        jf,
        k: u32::from_ne_bytes(k),
    };
    Some(steps.iter().map(step).collect())
}

/// Returns the rules that shut a process off from all that run already, or `None` on a Linux without Landlock.
/// Such a process can attach to none of them, open their memory or see what their open files are.
fn rules() -> io::Result<Option<RulesetCreated>> {
    // Landlock refuses all this to any limited process, but wants a right to limit.
    // This one, that of making block devices, is in every version of it.
    let rules = Ruleset::default()
        .set_compatibility(CompatLevel::HardRequirement)
        .handle_access(AccessFs::MakeBlock);
    match rules {
        Err(error) if is_missing(&error) => Ok(None),
        rules => rules
            .and_then(Ruleset::create)
            .map(Some)
            .map_err(|error: RulesetError| from_landlock(error)),
    }
}

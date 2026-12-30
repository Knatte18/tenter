//! The tents that the git doorman runs git in: read-only ones, those that take one order after the other,
//! and those whose program takes the place of the first one.

mod alone;
mod orders;
mod replaced;
mod serve;

use std::os::fd::{OwnedFd, RawFd};

use crate::filter::Made;
use crate::kernel;
use crate::list::List;
use crate::places;
use crate::refusal::Refusal;
use crate::tent::Plan;
pub(crate) use orders::{Answer, Order};
pub use replaced::signal_program;
pub use serve::run;

/// Where a tent takes orders from.
pub struct Orders {
    /// Leads to whoever gives the orders.
    socket: OwnedFd,
}

impl Orders {
    /// Takes the orders out of the list, and their socket out of `files`, when the tent takes any.
    /// `files` holds the numbers of the open files that this process was started with.
    pub fn take_from(list: &mut List, files: &mut Vec<RawFd>) -> Result<Option<Self>, Refusal> {
        let Some(number) = list.orders.take() else {
            return Ok(None);
        };
        // Any other number can be that of a file that this process has opened itself.
        let at = files
            .iter()
            .position(|&file| u32::try_from(file) == Ok(number));
        let at = at.ok_or_else(|| {
            Refusal::new(format!(
                "the socket for orders, number {number}, is not open"
            ))
        })?;
        let socket = kernel::take_open_file(files.remove(at))
            .map_err(|error| Refusal::because("the socket for orders cannot be used", error))?;
        Ok(Some(Self { socket }))
    }

    /// Hands the socket over to the tent, and returns the text of its number there.
    pub fn pass(&self, plan: &mut Plan) -> Result<String, Refusal> {
        let copy = self
            .socket
            .try_clone()
            .map_err(|error| Refusal::because("the socket for orders cannot be used", error))?;
        plan.pass(copy)
    }
}

/// Plans that nothing can be written in the folders that a room for questions has of its own.
/// It must come after everything that lies in them. `home` is the looked-up path of the home folder.
pub fn seal_own_folders(list: &List, home: &[u8], plan: &mut Plan) {
    if list.kind != Made::RoomForQuestions {
        return;
    }
    for folder in [b"/tmp".as_slice(), b"/dev", home] {
        // The place that decides then lies over the tent's own folder, and says itself what can be written.
        if folder == b"/" || places::decide(list, folder).is_some() {
            continue;
        }
        plan.add(&[b"--remount-ro", folder]);
        plan.checks_mut().add_read_only(folder);
    }
}

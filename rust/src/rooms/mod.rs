//! The tents that the git guard runs git in: read-only ones, those that take one order after the other,
//! and those whose program takes the place of the first one.

mod alone;
mod orders;
mod replaced;
mod serve;

use std::os::fd::{OwnedFd, RawFd};

use crate::first::Role;
use crate::kernel;
use crate::list::{Bytes, List};
use crate::places;
use crate::refusal::Refusal;
use crate::tent::Plan;
pub use replaced::signal_program;
pub use serve::run;

/// Where a tent takes orders from, and what the program of each order is kept from.
pub struct Orders {
    /// Leads to whoever gives the orders.
    socket: OwnedFd,
    /// The system call filter for the program of each order, which the kernel can take.
    filter: Bytes,
}

impl Orders {
    /// Takes the orders out of the list, and their socket out of `files`, when the tent takes any.
    /// `files` holds the numbers of the open files that this process was started with.
    pub fn take_from(list: &mut List, files: &mut Vec<RawFd>) -> Result<Option<Self>, Refusal> {
        let (Some(number), Some(filter)) = (list.orders.take(), list.order_filter.take()) else {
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
        if alone::steps_of(&filter).is_none() {
            return Err(Refusal::new(
                "the filter for orders is not whole, or has more instructions than the kernel takes",
            ));
        }
        let socket = kernel::take_open_file(files.remove(at))
            .map_err(|error| Refusal::because("the socket for orders cannot be used", error))?;
        Ok(Some(Self { socket, filter }))
    }

    /// Hands the socket over to the tent, and returns the text of its number there.
    pub fn pass(&self, plan: &mut Plan) -> Result<String, Refusal> {
        let copy = self
            .socket
            .try_clone()
            .map_err(|error| Refusal::because("the socket for orders cannot be used", error))?;
        plan.pass(copy)
    }

    /// Returns what the first program does in the tent. The socket is closed in this process,
    /// so that whoever gives the orders sees the end of the first program.
    pub fn into_role(self) -> Role {
        Role::Serves {
            filter: self.filter,
        }
    }
}

/// Plans that nothing can be written in the folders that the tent has of its own, when the list asks for that.
/// It must come after everything that lies in them.
pub fn seal_own_folders(list: &List, plan: &mut Plan) {
    if !list.read_only {
        return;
    }
    for folder in [b"/tmp".as_slice(), b"/dev", list.home.as_bytes()] {
        // The place that decides then lies over the tent's own folder, and says itself what can be written.
        if folder == b"/" || places::decide(list, folder).is_some() {
            continue;
        }
        plan.add(&[b"--remount-ro", folder]);
        plan.checks_mut().add_read_only(folder);
    }
}

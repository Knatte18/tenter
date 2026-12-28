//! Signals a program that took the place of the tent's first one, from outside the tent.

use std::ffi::c_int;
use std::fs;
use std::os::fd::OwnedFd;

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::process::{Pid, PidfdFlags, Signal, pidfd_open, pidfd_send_signal};

/// A wait of no time at all.
const NO_TIME: Timespec = Timespec {
    tv_sec: 0,
    tv_nsec: 0,
};

/// Sends the signal to the program, unless it has ended.
/// `first_process` is the tent's first process, which has the program as its only child, and `held` is it opened.
pub fn signal_program(first_process: Pid, held: &OwnedFd, signal: c_int) {
    let Some(signal) = Signal::from_named_raw(signal) else {
        return;
    };
    let Some(program) = only_child(first_process) else {
        return;
    };
    let Ok(opened) = pidfd_open(program, PidfdFlags::empty()) else {
        return;
    };
    // Either number can have gone to another process before this one was opened.
    // While the first process is there, its number is its own, and so are its children.
    if only_child(first_process) == Some(program) && is_running(held) {
        // This fails only when the program has ended.
        let _ = pidfd_send_signal(&opened, signal);
    }
}

/// Returns the one process that the process with the number has started, and nothing when there is not exactly one.
fn only_child(process: Pid) -> Option<Pid> {
    let number = process.as_raw_nonzero();
    let children = fs::read_to_string(format!("/proc/{number}/task/{number}/children")).ok()?;
    Pid::from_raw(children.trim().parse().ok()?)
}

/// Reports whether the open process has not ended.
fn is_running(process: &OwnedFd) -> bool {
    poll(&mut [PollFd::new(process, PollFlags::IN)], Some(&NO_TIME)) == Ok(0)
}

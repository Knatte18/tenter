//! The one file with `unsafe`: calls to the kernel that no library offers without it.

#![expect(
    unsafe_code,
    reason = "calls between fork and exec, open files known by number, and what a signal does have no safe form"
)]

use std::ffi::c_int;
use std::fs;
use std::io;
use std::os::fd::{AsRawFd, BorrowedFd, FromRawFd, OwnedFd, RawFd};
use std::os::unix::process::CommandExt;
use std::process::{Child, Command};

use rustix::io::{Errno, FdFlags, fcntl_getfd, fcntl_setfd};
use rustix::process::{Signal, getpid, getppid, set_parent_process_death_signal, setsid};

/// The number of the last of input, output and errors.
const LAST_STANDARD: RawFd = 2;

/// The handler that stands for what a signal does when nothing else was asked for.
const DEFAULT_ACTION: usize = 0;

/// What `signal` returns when it fails.
const SIGNAL_FAILED: usize = usize::MAX;

// SAFETY: the C library of Linux declares `signal` so, with a handler that is a pointer or one of a few small numbers.
unsafe extern "C" {
    /// Sets what the signal with the number does, and returns what it did before.
    fn signal(number: c_int, handler: usize) -> usize;
}

/// Sets what `SIGCHLD` does to the default, so that the kernel keeps the exit status of each child until it is
/// waited for.
pub fn keep_exit_statuses() -> io::Result<()> {
    // SAFETY: the default action runs no code of this process.
    let before = unsafe { signal(Signal::CHILD.as_raw(), DEFAULT_ACTION) };
    if before == SIGNAL_FAILED {
        return Err(io::Error::last_os_error());
    }
    Ok(())
}

/// Marks every open file above 2, so that no program this process starts gets it by accident.
/// Returns the numbers of those that were not marked before. No other thread may open or close a file meanwhile.
pub fn keep_open_files() -> io::Result<Vec<RawFd>> {
    let mut unmarked = Vec::new();
    for entry in fs::read_dir("/proc/self/fd")? {
        let name = entry?.file_name();
        let number: RawFd = name
            .to_str()
            .and_then(|name| name.parse().ok())
            .ok_or(io::ErrorKind::InvalidData)?;
        if number <= LAST_STANDARD {
            continue;
        }
        // SAFETY: the kernel has just named the number as open, and no other thread closes files meanwhile.
        let file = unsafe { BorrowedFd::borrow_raw(number) };
        if !fcntl_getfd(file)?.contains(FdFlags::CLOEXEC) {
            unmarked.push(number);
        }
        fcntl_setfd(file, FdFlags::CLOEXEC)?;
    }
    Ok(unmarked)
}

/// Takes the mark off the open files with the numbers, so that the program this process becomes gets them.
/// Each must be open.
pub fn pass_on_files(numbers: &[RawFd]) -> io::Result<()> {
    for &number in numbers {
        // SAFETY: the number is not -1, and the only call with it fails when it is not open.
        let file = unsafe { BorrowedFd::borrow_raw(number) };
        fcntl_setfd(file, FdFlags::empty())?;
    }
    Ok(())
}

/// Takes over the open file with the number, which must be above 2 and which nothing else in this process may own.
pub fn take_open_file(number: RawFd) -> io::Result<OwnedFd> {
    if number <= LAST_STANDARD {
        return Err(Errno::BADF.into());
    }
    // SAFETY: the number is not -1, and the only call with it fails when it is not open.
    let file = unsafe { BorrowedFd::borrow_raw(number) };
    fcntl_getfd(file)?;
    // SAFETY: the number is open, and the caller promises that it has no other owner.
    Ok(unsafe { OwnedFd::from_raw_fd(number) })
}

/// Starts the command in a session of its own, with `files` open there under the numbers that they have here.
/// The kernel kills it when the thread that calls this has ended.
pub fn start_with_files(mut command: Command, files: &[OwnedFd]) -> io::Result<Child> {
    let parent = getpid();
    let numbers: Vec<RawFd> = files.iter().map(AsRawFd::as_raw_fd).collect();
    let prepare = move || {
        setsid()?;
        set_parent_process_death_signal(Some(Signal::KILL))?;
        // A parent that ended before the call above sends no signal.
        if getppid() != Some(parent) {
            return Err(Errno::SRCH.into());
        }
        for &number in &numbers {
            // SAFETY: the file is borrowed until the command is started, and this process has a copy of it.
            let file = unsafe { BorrowedFd::borrow_raw(number) };
            fcntl_setfd(file, FdFlags::empty())?;
        }
        Ok(())
    };
    // SAFETY: between fork and exec, `prepare` makes only system calls. It takes no lock and no memory.
    unsafe { command.pre_exec(prepare) };
    command.spawn()
}

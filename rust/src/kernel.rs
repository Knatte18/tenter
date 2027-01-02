//! The one file with `unsafe`: calls to the kernel and the C library that no library offers without it.

#![expect(
    unsafe_code,
    reason = "calls between fork and exec, open files known by number, what a signal does, and giving memory back have no safe form"
)]

use std::ffi::c_int;
use std::fs;
use std::io;
use std::mem::ManuallyDrop;
use std::os::fd::{AsRawFd, BorrowedFd, FromRawFd, OwnedFd, RawFd};
use std::os::unix::process::CommandExt;
use std::process::{Child, Command};
use std::ptr;
use std::sync::atomic::{AtomicBool, Ordering};

use rustix::io::{Errno, FdFlags, dup2, fcntl_dupfd_cloexec, fcntl_getfd, fcntl_setfd};
use rustix::process::{
    Pid, Signal, getpgrp, getpid, getppid, set_parent_process_death_signal, setsid,
};
use rustix::termios::tcsetpgrp;
use signal_hook::consts::SIGABRT;
use signal_hook::low_level::{emulate_default_handler, raise, register};

/// The number of input.
const INPUT: RawFd = 0;

/// The number of the last of input, output and errors.
const LAST_STANDARD: RawFd = 2;

/// Has `pthread_sigmask` block the signals of the set beside those that are blocked already.
const ALSO_BLOCK: c_int = 0;

/// Has `pthread_sigmask` block the signals of the set and no others.
const BLOCK_ONLY: c_int = 2;

/// Has `mallopt` set how many arenas the threads of the process spread their memory over at most.
const MOST_ARENAS: c_int = -8;

/// Signals, as the C library has them. The lowest bit of the first number stands for signal 1.
#[repr(C)]
#[derive(Clone, Copy)]
struct SignalSet([u64; 16]);

impl SignalSet {
    /// The set without any signal.
    const EMPTY: Self = Self([0; 16]);

    /// Returns the set with this signal alone.
    fn of(signal: Signal) -> Self {
        let mut set = Self::EMPTY;
        set.0[0] = 1 << (signal.as_raw() - 1);
        set
    }
}

/// What a signal does to this process.
#[repr(C)]
pub struct Action {
    /// A function, or one of a few small numbers.
    handler: usize,
    blocked: SignalSet,
    flags: c_int,
    restorer: usize,
}

impl Action {
    /// What a signal does when nothing else was asked for.
    pub const DEFAULT: Self = Self::without_code(0);

    /// The signal does nothing.
    pub const IGNORE: Self = Self::without_code(1);

    /// Returns the action that the small number stands for.
    const fn without_code(handler: usize) -> Self {
        Self {
            handler,
            blocked: SignalSet::EMPTY,
            flags: 0,
            restorer: 0,
        }
    }
}

// SAFETY: the C library of Linux declares them so, and the types above have the layout of its own.
unsafe extern "C" {
    /// Sets what the signal with the number does, and fills in what it did before.
    fn sigaction(number: c_int, action: *const Action, before: *mut Action) -> c_int;

    /// Changes which signals the calling thread blocks, fills in those it blocked before, and returns the number of
    /// an error or 0.
    fn pthread_sigmask(how: c_int, signals: *const SignalSet, before: *mut SignalSet) -> c_int;

    /// Sets the setting of the allocator with the number, and returns 1, or 0 for a value that it cannot have.
    fn mallopt(setting: c_int, value: c_int) -> c_int;

    /// Gives the kernel the memory that is free, but for `kept` bytes, and returns 1 when it gave any and else 0.
    fn malloc_trim(kept: usize) -> c_int;
}

/// Has all threads of this process take their memory from the first arena, the only one that can be given back whole.
/// This process must have only one thread.
pub fn share_one_arena() {
    // SAFETY: the call changes only a number of the allocator, and no other thread uses that meanwhile.
    unsafe { mallopt(MOST_ARENAS, 1) };
}

/// Gives the kernel back the memory that this process has freed, as far as it fills whole pages.
/// Other threads that ask for memory meanwhile can have to wait.
pub fn give_back_memory() {
    // SAFETY: the call takes the locks of the allocator itself, and touches only memory that nobody has.
    unsafe { malloc_trim(0) };
}

/// Sets what the signal does to this process, and returns what it did before.
pub fn set_action(signal: Signal, action: &Action) -> io::Result<Action> {
    let mut before = Action::DEFAULT;
    // SAFETY: both pointers are to whole values that live through the call. The fields of an action are private,
    // so it runs no code, or is one that this function returned and that the process had already.
    let failed = unsafe { sigaction(signal.as_raw(), action, ptr::from_mut(&mut before)) };
    if failed != 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(before)
}

/// Has `last` called once when this process gets `SIGABRT`, as when it aborts itself for lack of memory, right before
/// it ends. The signal ends the process also when it came from outside.
/// `last` must make only system calls, and take no lock and no memory.
pub fn call_before_abort(last: impl Fn() + Send + Sync + 'static) -> io::Result<()> {
    let has_begun = AtomicBool::new(false);
    let once = move || {
        // What goes wrong in `last` aborts the process again.
        if !has_begun.swap(true, Ordering::Relaxed) {
            last();
        }
        // This action stands in place of the default one, so a signal from outside would else end nothing.
        // It fails only for a signal that is not known.
        let _ = emulate_default_handler(SIGABRT);
    };
    // SAFETY: the action can come at any moment, and the caller promises that `last` makes only system calls,
    // and takes no lock and no memory. The call that ends the process is safe in a signal handler too.
    unsafe { register(SIGABRT, once) }.map(drop)
}

/// Sets what `SIGCHLD` does to the default, so that the kernel keeps the exit status of each child until it is
/// waited for.
pub fn keep_exit_statuses() -> io::Result<()> {
    set_action(Signal::CHILD, &Action::DEFAULT).map(drop)
}

/// Changes which signals this thread blocks, and returns those that it blocked before.
fn change_blocked(how: c_int, signals: &SignalSet) -> io::Result<SignalSet> {
    let mut before = SignalSet::EMPTY;
    // SAFETY: both pointers are to whole sets that live through the call, and blocking a signal runs no code.
    let error = unsafe { pthread_sigmask(how, signals, ptr::from_mut(&mut before)) };
    if error != 0 {
        return Err(io::Error::from_raw_os_error(error));
    }
    Ok(before)
}

/// Sends the signal to this thread, does the work, only then lets the signal take effect, and returns what the work
/// returns. A signal that stops a process never takes effect when `SIGCONT` comes meanwhile.
pub fn raise_before<T>(signal: Signal, work: impl FnOnce() -> io::Result<T>) -> io::Result<T> {
    let before = change_blocked(ALSO_BLOCK, &SignalSet::of(signal))?;
    let done = raise(signal.as_raw()).and_then(|()| work());
    change_blocked(BLOCK_ONLY, &before)?;
    done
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

/// Starts the command, and calls `prepare` in the new process right before the program takes over there.
/// An error from either means that the program never ran. This process must have only one thread.
pub fn start_prepared(
    mut command: Command,
    prepare: impl FnMut() -> io::Result<()> + Send + Sync + 'static,
) -> io::Result<Child> {
    // SAFETY: the caller promises that this process has only one thread. So between fork and exec, the new process
    // is a whole copy of it, where no lock is held by a thread that is gone.
    unsafe { command.pre_exec(prepare) };
    command.spawn()
}

/// Starts the command in a session of its own, with `files` open there under the numbers that they have here.
/// The kernel kills it when the thread that calls this has ended.
/// `begin` is called in the new process before the program takes over there.
/// It must make only system calls, and take no lock and no memory.
pub fn start_with_files(
    mut command: Command,
    files: &[OwnedFd],
    begin: impl Fn() -> io::Result<()> + Send + Sync + 'static,
) -> io::Result<Child> {
    let parent = getpid();
    let numbers: Vec<RawFd> = files.iter().map(AsRawFd::as_raw_fd).collect();
    let prepare = move || {
        end_with(parent)?;
        begin()?;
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

/// Starts the command in the process group of this process, with the open files that have the numbers.
/// The kernel kills it when the thread that calls this has ended. The files must stay open until this returns.
pub fn start_in_this_group(mut command: Command, files: &[RawFd]) -> io::Result<Child> {
    let parent = getpid();
    let files = files.to_vec();
    let prepare = move || {
        die_with(parent)?;
        pass_on_files(&files)
    };
    // SAFETY: between fork and exec, `prepare` makes only system calls. It takes no lock and no memory.
    unsafe { command.pre_exec(prepare) };
    command.spawn()
}

/// Starts the command in a session of its own, with `files` open there under the numbers from 3 on, in their order.
/// The kernel kills it when the thread that calls this has ended.
pub fn start_with_numbered_files(command: Command, files: &[BorrowedFd]) -> io::Result<Child> {
    let parent = getpid();
    start_numbered(command, files, move || end_with(parent))
}

/// Starts the command in a session of its own, where it lives on when this process ends,
/// with `files` open there under the numbers from 3 on, in their order.
pub fn start_to_live_on_with_numbered_files(
    command: Command,
    files: &[BorrowedFd],
) -> io::Result<Child> {
    start_numbered(command, files, || Ok(setsid().map(drop)?))
}

/// Starts the command with `files` open there under the numbers from 3 on, in their order.
/// `begin` is called in the new process first. It must make only system calls, and take no lock and no memory.
fn start_numbered(
    mut command: Command,
    files: &[BorrowedFd],
    begin: impl Fn() -> io::Result<()> + Send + Sync + 'static,
) -> io::Result<Child> {
    let first = LAST_STANDARD + 1;
    let after = first + files.len() as RawFd;
    // The library opens a file of its own for the start, which must get none of the numbers.
    // So every one of them is taken here, and the copies that are handed over lie above.
    let mut taken: Vec<OwnedFd> = Vec::new();
    if let Some(file) = files.first() {
        while taken.last().is_none_or(|last| last.as_raw_fd() < after) {
            taken.push(fcntl_dupfd_cloexec(file, first)?);
        }
    }
    let copies: Vec<OwnedFd> = files
        .iter()
        .map(|file| fcntl_dupfd_cloexec(file, after))
        .collect::<Result<_, _>>()?;
    let numbers: Vec<RawFd> = copies.iter().map(AsRawFd::as_raw_fd).collect();
    let prepare = move || {
        begin()?;
        for (number, &copy) in (first..).zip(&numbers) {
            // SAFETY: the copy is open until the command is started, and this process has a copy of it.
            let copy = unsafe { BorrowedFd::borrow_raw(copy) };
            // SAFETY: the number is not -1. Whatever had it in this process is not used here any longer,
            // and is never closed by its owner, since only the program that follows runs after this.
            let mut place = ManuallyDrop::new(unsafe { OwnedFd::from_raw_fd(number) });
            dup2(copy, &mut place)?;
        }
        Ok(())
    };
    // SAFETY: between fork and exec, `prepare` makes only system calls. It takes no lock and no memory.
    unsafe { command.pre_exec(prepare) };
    command.spawn()
}

/// Starts the command in a session of its own, where it lives on when this process ends.
pub fn start_to_live_on(mut command: Command) -> io::Result<Child> {
    let prepare = || Ok(setsid().map(drop)?);
    // SAFETY: between fork and exec, `prepare` makes only a system call. It takes no lock and no memory.
    unsafe { command.pre_exec(prepare) };
    command.spawn()
}

/// Gives this process a session of its own, and has the kernel kill it when the thread that started it has ended.
/// `parent` is the process of that thread.
fn end_with(parent: Pid) -> io::Result<()> {
    setsid()?;
    die_with(parent)
}

/// Has the kernel kill this process when the thread that started it has ended. `parent` is the process of that thread.
fn die_with(parent: Pid) -> io::Result<()> {
    set_parent_process_death_signal(Some(Signal::KILL))?;
    // A parent that ended before the call above sends no signal.
    if getppid() != Some(parent) {
        return Err(Errno::SRCH.into());
    }
    Ok(())
}

/// Starts the command in a process group of its own, in the foreground of the terminal at input.
/// That terminal must be the one of this session.
pub fn start_in_foreground(command: &mut Command) -> io::Result<Child> {
    let prepare = || {
        // The kernel stops a background process that asks for the foreground, unless the signal is held off.
        // Ignoring it would not do, since the program would inherit that.
        let before = change_blocked(ALSO_BLOCK, &SignalSet::of(Signal::TTOU))?;
        // SAFETY: input is open in every process that this one starts.
        let input = unsafe { BorrowedFd::borrow_raw(INPUT) };
        tcsetpgrp(input, getpgrp())?;
        change_blocked(BLOCK_ONLY, &before)?;
        Ok(())
    };
    command.process_group(0);
    // SAFETY: between fork and exec, `prepare` makes only system calls. It takes no lock and no memory.
    unsafe { command.pre_exec(prepare) };
    command.spawn()
}

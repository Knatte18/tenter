//! Runs a program beside this process, which stands in its place, so that signals reach both.

use std::ffi::c_int;
use std::fs::{self, File};
use std::io;
use std::process::{Child, ExitStatus};
use std::thread;

use rustix::io::retry_on_intr;
use rustix::process::{Pid, Signal, WaitId, WaitIdOptions, kill_process, waitid};
use signal_hook::consts::{SIGHUP, SIGINT, SIGKILL, SIGQUIT, SIGTERM};
use signal_hook::iterator::Signals;
use signal_hook::low_level::emulate_default_handler;

/// Runs the program that `start` starts in the process group of this process, and returns how it ended.
pub(crate) fn run_beside(start: impl FnOnce() -> io::Result<Child>) -> io::Result<ExitStatus> {
    let ignored = ignored_signals()?;
    // What this process was started to ignore, the program shall ignore too.
    let caught = [SIGINT, SIGQUIT, SIGTERM, SIGHUP]
        .into_iter()
        .filter(|signal| ignored & (1 << (signal - 1)) == 0);
    let mut signals = Signals::new(caught)?;
    let watching = signals.handle();
    // The program stays in the process group of this process, so Ctrl-Z stops both and fg continues both.
    let mut program = start()?;
    let process = Pid::from_child(&program);
    thread::scope(|scope| {
        scope.spawn(|| pass_signals(&mut signals, process));
        // The program keeps its number until it is waited for below, so no signal can go to another process.
        let ended = WaitIdOptions::EXITED | WaitIdOptions::NOWAIT;
        let waited = retry_on_intr(|| waitid(WaitId::Pid(process), ended));
        watching.close();
        waited
    })?;
    program.wait()
}

/// Returns the signals that this process ignores, with the lowest bit for signal 1.
fn ignored_signals() -> io::Result<u64> {
    let status = fs::read("/proc/self/status")?;
    String::from_utf8_lossy(&status)
        .lines()
        .find_map(|line| line.strip_prefix("SigIgn:"))
        .and_then(|signals| u64::from_str_radix(signals.trim(), 16).ok())
        .ok_or_else(|| io::ErrorKind::InvalidData.into())
}

/// Sends each of the signals on to the program until they are closed, but for those that a terminal sends it too.
fn pass_signals(signals: &mut Signals, program: Pid) {
    for number in signals.forever() {
        // Some programs take a second Ctrl-C as something else than the first.
        if matches!(number, SIGINT | SIGQUIT) && has_terminal() {
            continue;
        }
        if let Some(signal) = Signal::from_named_raw(number) {
            // This fails only when the program has ended.
            let _ = kill_process(program, signal);
        }
    }
}

/// Reports whether this process has a terminal whose keys can signal it.
fn has_terminal() -> bool {
    File::open("/dev/tty").is_ok()
}

/// Ends this process by the signal that ended the program, so that a shell sees what it would without tenter.
/// It returns when the signal is one that would not end this process in the same way.
pub(crate) fn end_by_signal(signal: c_int) {
    if matches!(signal, SIGINT | SIGTERM | SIGHUP | SIGKILL) {
        // When this fails, the exit code tells of the signal.
        let _ = emulate_default_handler(signal);
    }
}

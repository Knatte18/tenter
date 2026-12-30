//! Runs the real git beside this process, so that signals reach both.

use std::ffi::{OsString, c_int};
use std::fs::{self, File};
use std::io;
use std::process::ExitStatus;
use std::thread;

use rustix::io::retry_on_intr;
use rustix::process::{Pid, Signal, WaitId, WaitIdOptions, kill_process, waitid};
use signal_hook::consts::{SIGHUP, SIGINT, SIGKILL, SIGQUIT, SIGTERM};
use signal_hook::iterator::Signals;
use signal_hook::low_level::emulate_default_handler;

use super::real_git;

/// Runs the real git with the arguments, which begin with its name, and returns how it ended.
/// It has the input, output and errors of this process.
pub fn run_git(arguments: &[OsString]) -> io::Result<ExitStatus> {
    let ignored = ignored_signals()?;
    // What this process was started to ignore, git shall ignore too.
    let caught = [SIGINT, SIGQUIT, SIGTERM, SIGHUP]
        .into_iter()
        .filter(|signal| ignored & (1 << (signal - 1)) == 0);
    let mut signals = Signals::new(caught)?;
    let watching = signals.handle();
    // Git stays in the process group of this process, so Ctrl-Z stops both and fg continues both.
    let mut git = real_git(arguments).spawn()?;
    let process = Pid::from_child(&git);
    thread::scope(|scope| {
        scope.spawn(|| pass_signals(&mut signals, process));
        // Git keeps its number until it is waited for below, so no signal can go to another process.
        let ended = WaitIdOptions::EXITED | WaitIdOptions::NOWAIT;
        let waited = retry_on_intr(|| waitid(WaitId::Pid(process), ended));
        watching.close();
        waited
    })?;
    git.wait()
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

/// Sends each of the signals on to git until they are closed, but for those that a terminal sends git too.
fn pass_signals(signals: &mut Signals, git: Pid) {
    for number in signals.forever() {
        // Some programs that git starts take a second Ctrl-C as something else than the first.
        if matches!(number, SIGINT | SIGQUIT) && has_terminal() {
            continue;
        }
        if let Some(signal) = Signal::from_named_raw(number) {
            // This fails only when git has ended.
            let _ = kill_process(git, signal);
        }
    }
}

/// Reports whether this process has a terminal whose keys can signal it.
fn has_terminal() -> bool {
    File::open("/dev/tty").is_ok()
}

/// Ends this process by the signal that ended git, so that a shell sees what it would without tenter.
/// It returns when the signal is one that would not end this process in the same way.
pub fn end_by_signal(signal: c_int) {
    if matches!(signal, SIGINT | SIGTERM | SIGHUP | SIGKILL) {
        // When this fails, the exit code tells of the signal.
        let _ = emulate_default_handler(signal);
    }
}

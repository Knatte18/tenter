//! Runs a command that renews a login, and waits for everything that it starts.

use std::fs::{self, DirBuilder};
use std::io::{self, ErrorKind};
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};
use std::process::{self, Command, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError, Sender};
use std::thread;
use std::time::Duration;

use rustix::io::Errno;
use rustix::process::{Signal, WaitOptions, wait};

use super::Limits;
use crate::camp::process::signal_descendants;

/// The time between two kills of what is left.
const KILL_PAUSE: Duration = Duration::from_millis(100);

/// What went wrong around a command, whatever it ended with itself.
#[derive(Default)]
pub struct Faults {
    /// Why the command never ran.
    pub not_started: Option<io::Error>,
    /// Why the empty folder of the command could not be removed.
    pub not_removed: Option<io::Error>,
}

/// Runs the command in an empty folder of its own in `around`, without input and with its output thrown away.
/// It returns when the command and everything it started have ended, whatever they ended with.
/// What the command starts must become a child of this process when it is left behind,
/// and this process must have no other children.
pub fn run_to_end(mut command: Command, around: &Path, limits: &Limits) -> Faults {
    let not_started = |error| Faults {
        not_started: Some(error),
        not_removed: None,
    };
    // Making the thread can fail, and a command that runs must have somebody who waits for it.
    let (started, ended) = match wait_for_children() {
        Ok(waiting) => waiting,
        Err(error) => return not_started(error),
    };
    let folder = match make_folder(around) {
        Ok(folder) => folder,
        Err(error) => return not_started(error),
    };
    let spawned = command
        .current_dir(&folder)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn();
    if spawned.is_ok() {
        // This fails only when the thread is gone, and nothing ends it before this.
        let _ = started.send(());
        end_in_time(&ended, limits);
    }
    let removed = match fs::remove_dir_all(&folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
        removed => removed,
    };
    Faults {
        not_started: spawned.err(),
        not_removed: removed.err(),
    }
}

/// Starts a thread that waits until this process has no children left, once something is sent to it.
/// The channel that is returned beside closes then.
fn wait_for_children() -> io::Result<(Sender<()>, Receiver<()>)> {
    let (started, starting) = mpsc::channel();
    let (ending, ended) = mpsc::channel();
    thread::Builder::new().spawn(move || {
        if starting.recv().is_ok() {
            // An error that is no interruption means that no child is left.
            while !matches!(wait(WaitOptions::empty()), Err(error) if error != Errno::INTR) {}
        }
        drop(ending);
    })?;
    Ok((started, ended))
}

/// Returns when `ended` closes. It asks what this process has started to end when that takes too long,
/// and then kills it.
fn end_in_time(ended: &Receiver<()>, limits: &Limits) {
    let is_left = |wait| ended.recv_timeout(wait) == Err(RecvTimeoutError::Timeout);
    if !is_left(limits.asked_after) {
        return;
    }
    // A process that cannot be signalled is waited for until it ends, and there is nothing else to do about it.
    // The signal to go on comes last, since a process that is stopped acts on no other.
    let _ = signal_descendants(&[Signal::TERM, Signal::CONT]);
    let mut pause = limits.killed_after;
    while is_left(pause) {
        // A process that starts others while it is killed can leave some, so this goes on until none is left.
        let _ = signal_descendants(&[Signal::KILL]);
        pause = KILL_PAUSE;
    }
}

/// Makes a new empty folder in `around` that only this user can open, and returns its path.
fn make_folder(around: &Path) -> io::Result<PathBuf> {
    let mut builder = DirBuilder::new();
    builder.mode(0o700);
    let mut count = 0;
    loop {
        // An earlier process with the same number can have been killed before it removed its folder.
        let folder = around.join(format!("renew-{}-{count}", process::id()));
        match builder.create(&folder) {
            Err(error) if error.kind() == ErrorKind::AlreadyExists => count += 1,
            made => return made.map(|()| folder),
        }
    }
}

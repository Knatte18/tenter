//! Runs a program as the leader of a process group of its own, and ends the whole group.
//!
//! Each program that runs is marked by a file, so that another process can end it when this one was killed.

use std::fs::{self, DirBuilder, File};
use std::io::{self, ErrorKind};
use std::os::fd::BorrowedFd;
use std::os::unix::fs::DirBuilderExt;
use std::os::unix::process::{CommandExt, ExitStatusExt};
use std::path::{Path, PathBuf};
use std::process::{Child, Command};
use std::thread;
use std::time::{Duration, Instant};

use rustix::io::Errno;
use rustix::process::{Pid, Signal, getsid, kill_process_group, test_kill_process_group};

use crate::camp::process::{HeldProcess, has_live_member_of, start_time};

/// The time between two looks at whether a group has ended, since nothing tells when it does.
const LOOK_PAUSE: Duration = Duration::from_millis(20);

/// What is added to the number of a signal that ended a program, to make an exit code of it.
const ENDED_BY_SIGNAL: i32 = 128;

/// A program that leads a process group of its own. The group is ended when this is dropped.
pub(crate) struct Group {
    leader: Child,
    held: HeldProcess,
    grace: Duration,
    mark: Mark,
    /// The file that stands for the mark.
    mark_file: PathBuf,
}

/// Why there is no group.
pub(crate) enum NotStarted {
    /// The program did not begin.
    Spawn(io::Error),
    /// The program had begun, could not be watched, and was stopped.
    Watch(io::Error),
}

impl Group {
    /// Starts the command as the leader of a new group, and marks it in the folder.
    /// When it is ended, the group gets `grace` between the signal that asks and the one that kills.
    pub fn start(command: &mut Command, marks: &Path, grace: Duration) -> Result<Self, NotStarted> {
        // The group stays in the session of this process.
        let session = getsid(None).map_err(|error| NotStarted::Spawn(error.into()))?;
        let mut leader = command
            .process_group(0)
            .spawn()
            .map_err(NotStarted::Spawn)?;
        let number = Pid::from_child(&leader);
        let watched = HeldProcess::hold(leader.id().into()).and_then(|held| {
            // The child is not waited for yet, so its number still stands for it.
            let held = held.ok_or(ErrorKind::NotFound)?;
            Ok((held, start_time(number)?))
        });
        let (held, started) = match watched {
            Ok(watched) => watched,
            Err(error) => {
                signal_group(number, Signal::KILL)
                    .and_then(|()| leader.wait().map(drop))
                    .map_err(NotStarted::Watch)?;
                return Err(NotStarted::Watch(error));
            }
        };
        let mark = Mark {
            group: number,
            started,
            session,
        };
        let group = Self {
            leader,
            held,
            grace,
            mark_file: marks.join(mark.file_name()),
            mark,
        };
        File::create(&group.mark_file).map_err(NotStarted::Watch)?;
        Ok(group)
    }

    /// Returns the open leader, which can be read once it has ended.
    pub fn leader(&self) -> BorrowedFd<'_> {
        self.held.as_open_file()
    }

    /// Returns the exit code of the leader, which must have ended. After a signal it is 128 and the signal's number.
    pub fn exit_code(&mut self) -> io::Result<u8> {
        let status = self.leader.wait()?;
        let by_signal = status.signal().map(|signal| ENDED_BY_SIGNAL + signal);
        let code = status.code().or(by_signal);
        code.and_then(|code| u8::try_from(code).ok())
            .ok_or_else(|| io::Error::other("how the program ended is not known"))
    }

    /// Reports whether nothing of the group is left. It reports false when that cannot be found out.
    pub fn is_empty(&mut self) -> bool {
        // The kernel counts a leader that has ended as a part of the group until it is waited for.
        if !matches!(self.leader.try_wait(), Ok(Some(_))) {
            return false;
        }
        // Another group can have the number by now, or the rest can have ended without being waited for.
        // Only a look at every process tells, which takes longer the more of them the machine has.
        test_kill_process_group(self.mark.group) == Err(Errno::SRCH)
            || self.mark.is_left().is_ok_and(|is_left| !is_left)
    }

    /// Asks what still runs in the group to end, and kills it when the time for that is over.
    fn end(&self) -> io::Result<()> {
        ask_group_to_end(self.mark.group)?;
        let deadline = Instant::now() + self.grace;
        while self.mark.is_left()? {
            if Instant::now() >= deadline {
                return signal_group(self.mark.group, Signal::KILL);
            }
            // Most groups end with their leader.
            self.held.has_ended_within(LOOK_PAUSE)?;
            if self.held.has_ended()? && self.mark.is_left()? {
                thread::sleep(LOOK_PAUSE);
            }
        }
        Ok(())
    }
}

impl Drop for Group {
    fn drop(&mut self) {
        if !self.is_empty() && self.end().is_err() {
            // The leader is waited for below, so nothing of the group may be left that keeps it.
            let _ = signal_group(self.mark.group, Signal::KILL);
        }
        let _ = self.leader.wait();
        // Without the group, a mark that is left stands for nothing.
        let _ = fs::remove_file(&self.mark_file);
    }
}

/// What the mark of a program tells: its group, when the leader of that started, and the session of the group.
struct Mark {
    group: Pid,
    started: u64,
    session: Pid,
}

impl Mark {
    /// Returns the name of the mark's file.
    fn file_name(&self) -> String {
        let (group, session) = (self.group.as_raw_nonzero(), self.session.as_raw_nonzero());
        format!("{group}-{}-{session}", self.started)
    }

    /// Returns the mark that a file with the name stands for, and nothing for a name of another form.
    fn from_file_name(name: &str) -> Option<Self> {
        let mut parts = name.split('-');
        let group = Pid::from_raw(parts.next()?.parse().ok()?)?;
        let started = parts.next()?.parse().ok()?;
        let session = Pid::from_raw(parts.next()?.parse().ok()?)?;
        Some(Self {
            group,
            started,
            session,
        })
    }

    /// Reports whether a process of the marked group has not ended yet.
    fn is_left(&self) -> io::Result<bool> {
        has_live_member_of(self.group, self.started, self.session)
    }

    /// Waits until nothing of the group is left, at most until the deadline, and reports whether that is so.
    fn is_gone_by(&self, deadline: Instant) -> io::Result<bool> {
        while self.is_left()? {
            if Instant::now() >= deadline {
                return Ok(false);
            }
            thread::sleep(LOOK_PAUSE);
        }
        Ok(true)
    }

    /// Kills what is left of the group at the deadline, and returns when it is gone.
    /// It is an error when something is left after `longest` more.
    fn kill_after(&self, deadline: Instant, longest: Duration) -> io::Result<()> {
        if self.is_gone_by(deadline)? {
            return Ok(());
        }
        signal_group(self.group, Signal::KILL)?;
        if self.is_gone_by(Instant::now() + longest)? {
            return Ok(());
        }
        Err(io::Error::other(format!(
            "it was killed, and has not ended after {longest:?}"
        )))
    }

    /// Returns the error with the number of the group in its text.
    fn explain(&self, error: io::Error) -> io::Error {
        let group = self.group.as_raw_nonzero();
        let words = format!("the process group {group} cannot be stopped: {error}");
        io::Error::new(error.kind(), words)
    }
}

/// Asks every process of the group to end, also those that are stopped.
fn ask_group_to_end(group: Pid) -> io::Result<()> {
    // The signal to go on comes last, since a process that is stopped acts on no other.
    for signal in [Signal::TERM, Signal::CONT] {
        signal_group(group, signal)?;
    }
    Ok(())
}

/// Sends the signal to every process of the group. It does nothing for a group that has ended.
fn signal_group(group: Pid, signal: Signal) -> io::Result<()> {
    match kill_process_group(group, signal) {
        Err(Errno::SRCH) => Ok(()),
        sent => Ok(sent?),
    }
}

/// Makes the folder for marks, and first ends each program that is still marked there.
/// `tell` gets words about a program that cannot be ended, whose mark stays.
pub(super) fn begin_marks(marks: &Path, grace: Duration, tell: &dyn Fn(&str)) -> io::Result<()> {
    if let Err(error) = stop_left(marks, grace) {
        tell(&format!(
            "a command that ran outside may still run: {error}"
        ));
    }
    DirBuilder::new().recursive(true).mode(0o700).create(marks)
}

/// Ends the group of each program that is still marked in the folder, and removes the folder.
/// The process that started them must be gone. The folder may be missing.
/// Each group gets `grace` between the signal that asks and the one that kills.
/// A group that cannot be ended does not keep the others from it, and the folder then stays.
pub fn stop_left(marks: &Path, grace: Duration) -> io::Result<()> {
    let entries = match fs::read_dir(marks) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(()),
        entries => entries?,
    };
    let mut asked = Vec::new();
    let mut done = Ok(());
    for entry in entries {
        let name = entry?.file_name();
        let Some(mark) = name.to_str().and_then(Mark::from_file_name) else {
            continue;
        };
        if !mark.is_left()? {
            continue;
        }
        match ask_group_to_end(mark.group) {
            Ok(()) => asked.push(mark),
            Err(error) => done = done.and(Err(mark.explain(error))),
        }
    }
    let deadline = Instant::now() + grace;
    for mark in asked {
        let ended = mark.kill_after(deadline, grace);
        done = done.and(ended.map_err(|error| mark.explain(error)));
    }
    done?;
    fs::remove_dir_all(marks)
}

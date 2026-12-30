//! Knows a process by its number and its start time together, which never stand for another process.

use std::collections::HashMap;
use std::fs;
use std::io::{self, ErrorKind};
use std::os::fd::OwnedFd;
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::Errno;
use rustix::process::{Pid, PidfdFlags, Signal, getpid, pidfd_open, pidfd_send_signal};

/// The place of the parent among the fields of `/proc/<pid>/stat` that follow the program's name.
const PARENT: usize = 1;

/// The place of the start time among the same fields.
const START_TIME: usize = 19;

/// What the kernel tells about a process.
struct Stat {
    parent: i32,
    /// In the kernel's clock ticks since the machine started.
    started: u64,
}

/// Returns when the process started, in the kernel's clock ticks since the machine did.
pub fn start_time(process: Pid) -> io::Result<u64> {
    stat(process).map(|stat| stat.started)
}

/// Sends the signals, in their order, to the process with the number that started at the time given.
/// It does nothing when that process has ended, also when another one has got its number.
pub fn signal_started(process: Pid, started: u64, signals: &[Signal]) -> io::Result<()> {
    match hold_started(process, started)? {
        Some(held) => send(&held, signals),
        None => Ok(()),
    }
}

/// A process that is held, so that its end is noticed and no other can be taken for it.
pub(crate) struct HeldProcess(OwnedFd);

impl HeldProcess {
    /// Holds the process with the number, and returns nothing when there is none.
    /// The caller must check afterwards that it is the one that is meant.
    pub fn hold(number: i64) -> io::Result<Option<Self>> {
        let Some(process) = process_with(number) else {
            return Ok(None);
        };
        Ok(open(process)?.map(Self))
    }

    /// Holds the process with the number that started at the time given.
    /// It returns nothing when that has ended, also when another one has got its number, and nothing for the number 0.
    pub fn hold_started(number: i64, started: u64) -> io::Result<Option<Self>> {
        let Some(process) = process_with(number) else {
            return Ok(None);
        };
        Ok(hold_started(process, started)?.map(Self))
    }

    /// Asks the process to end, also when it is stopped.
    pub fn ask_to_end(&self) -> io::Result<()> {
        // The signal to go on comes last, since a process that is stopped acts on no other.
        send(&self.0, &[Signal::TERM, Signal::CONT])
    }

    /// Kills the process.
    pub fn kill(&self) -> io::Result<()> {
        send(&self.0, &[Signal::KILL])
    }

    /// Reports whether the process has ended.
    pub fn has_ended(&self) -> io::Result<bool> {
        self.has_ended_within(Duration::ZERO)
    }

    /// Waits until the process has ended, for at most `longest`, and reports whether it has.
    pub fn has_ended_within(&self, longest: Duration) -> io::Result<bool> {
        has_ended_within(&self.0, Some(longest))
    }

    /// Returns when the process has ended.
    pub fn wait_for_end(&self) -> io::Result<()> {
        has_ended_within(&self.0, None).map(drop)
    }
}

/// Returns the process that the number stands for. No process has a number below 1.
fn process_with(number: i64) -> Option<Pid> {
    let number = i32::try_from(number).ok().filter(|&number| number > 0);
    number.and_then(Pid::from_raw)
}

/// Kills the process with the number that started at the time given, and returns when it is gone.
/// It waits for that for at most `longest`, and a process that is not gone by then is an error.
/// It does nothing when that process has ended, also when another one has got its number, and nothing for the number 0.
pub(crate) fn kill_started(number: i64, started: u64, longest: Duration) -> io::Result<()> {
    let Some(held) = HeldProcess::hold_started(number, started)? else {
        return Ok(());
    };
    held.kill()?;
    if held.has_ended_within(longest)? {
        return Ok(());
    }
    Err(io::Error::other(format!(
        "process {number} was killed, and has not ended after {longest:?}"
    )))
}

/// Holds the process with the number that started at the time given, and returns nothing when it has ended.
fn hold_started(process: Pid, started: u64) -> io::Result<Option<OwnedFd>> {
    let Some(held) = open(process)? else {
        return Ok(None);
    };
    // Another process can have got the number before this one was held, and it then has another start time.
    match start_time(process) {
        Ok(now) if now == started => Ok(Some(held)),
        Err(error) if !is_gone(&error) => Err(error),
        _ => Ok(None),
    }
}

/// Opens the process that has the number now, and returns nothing when none has.
fn open(process: Pid) -> io::Result<Option<OwnedFd>> {
    match pidfd_open(process, PidfdFlags::empty()) {
        // The last two stand for a thread that does not lead its process.
        Err(Errno::SRCH | Errno::NOENT | Errno::INVAL) => Ok(None),
        opened => Ok(Some(opened?)),
    }
}

/// Sends the signals, in their order, to the process that is held, unless it has ended.
fn send(held: &OwnedFd, signals: &[Signal]) -> io::Result<()> {
    for &signal in signals {
        match pidfd_send_signal(held, signal) {
            Err(Errno::SRCH) => return Ok(()),
            sent => sent?,
        }
    }
    Ok(())
}

/// Waits until the process that is held has ended, for at most `longest` when that is given, and reports whether it has.
fn has_ended_within(held: &OwnedFd, longest: Option<Duration>) -> io::Result<bool> {
    let deadline = longest.map(|longest| Instant::now() + longest);
    loop {
        let left = deadline.map(|deadline| deadline.saturating_duration_since(Instant::now()));
        let left = left.map(Timespec::try_from).transpose();
        let left = left.map_err(io::Error::other)?;
        // The open process can be read when it has ended.
        match poll(&mut [PollFd::new(held, PollFlags::IN)], left.as_ref()) {
            Err(Errno::INTR) => {}
            ready => return Ok(ready? > 0),
        }
    }
}

/// Sends the signals, in their order, to every process that descends from this one.
/// An error about one of them does not keep the signals from the others.
pub fn signal_descendants(signals: &[Signal]) -> io::Result<()> {
    let mut children: HashMap<i32, Vec<(Pid, u64)>> = HashMap::new();
    for entry in fs::read_dir("/proc")? {
        let name = entry?.file_name();
        let number = name.to_str().and_then(|name| name.parse().ok());
        let Some(process) = number.and_then(Pid::from_raw) else {
            continue;
        };
        match stat(process) {
            Ok(Stat { parent, started }) => {
                children.entry(parent).or_default().push((process, started));
            }
            Err(error) if is_gone(&error) => {}
            Err(error) => return Err(error),
        }
    }
    let mut take_children = |process: Pid| {
        let own = children.remove(&process.as_raw_nonzero().get());
        own.unwrap_or_default()
    };
    let mut left = take_children(getpid());
    let mut done = Ok(());
    while let Some((process, started)) = left.pop() {
        left.extend(take_children(process));
        done = done.and(signal_started(process, started, signals));
    }
    done
}

/// Returns what the kernel tells about the process.
fn stat(process: Pid) -> io::Result<Stat> {
    let content = fs::read(format!("/proc/{}/stat", process.as_raw_nonzero()))?;
    // The program's name stands in parentheses, and can itself hold spaces and parentheses.
    let after_name = content.rsplit(|&byte| byte == b')').next();
    let fields: Vec<&str> = after_name
        .and_then(|fields| str::from_utf8(fields).ok())
        .map(|fields| fields.split_ascii_whitespace().collect())
        .unwrap_or_default();
    let parent = fields.get(PARENT).and_then(|parent| parent.parse().ok());
    let started = fields.get(START_TIME).and_then(|time| time.parse().ok());
    match (parent, started) {
        (Some(parent), Some(started)) => Ok(Stat { parent, started }),
        _ => Err(ErrorKind::InvalidData.into()),
    }
}

/// Reports whether the error means that the process has ended.
fn is_gone(error: &io::Error) -> bool {
    matches!(
        Errno::from_io_error(error),
        Some(Errno::NOENT | Errno::SRCH)
    )
}

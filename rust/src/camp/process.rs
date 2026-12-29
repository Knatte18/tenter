//! Knows a process by its number and its start time together, which never stand for another process.

use std::collections::HashMap;
use std::fs;
use std::io::{self, ErrorKind};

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
    let held = match pidfd_open(process, PidfdFlags::empty()) {
        // The last two stand for a thread that does not lead its process.
        Err(Errno::SRCH | Errno::NOENT | Errno::INVAL) => return Ok(()),
        opened => opened?,
    };
    // Another process can have got the number before this one was held, and it then has another start time.
    match start_time(process) {
        Ok(now) if now == started => {}
        Err(error) if !is_gone(&error) => return Err(error),
        _ => return Ok(()),
    }
    for &signal in signals {
        match pidfd_send_signal(&held, signal) {
            Err(Errno::SRCH) => return Ok(()),
            sent => sent?,
        }
    }
    Ok(())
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

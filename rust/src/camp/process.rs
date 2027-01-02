//! Knows a process by its number and its start time together, which never stand for another process.

use std::collections::HashMap;
use std::fs;
use std::io::{self, ErrorKind};
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::Errno;
use rustix::process::{Pid, PidfdFlags, Signal, getpid, pidfd_open, pidfd_send_signal};

/// The place of the parent among the fields of `/proc/<pid>/stat` that follow the program's name.
const PARENT: usize = 1;

/// The place of the process group among the same fields.
const GROUP: usize = 2;

/// The place of the session among the same fields.
const SESSION: usize = 3;

/// The place of the start time among the same fields.
const START_TIME: usize = 19;

/// The words for the state of a process that has ended, and that only its parent still sees.
const ENDED_STATES: [&str; 2] = ["Z", "X"];

/// What the kernel tells about a process.
struct Stat {
    has_ended: bool,
    parent: i32,
    group: i32,
    session: i32,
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

    /// Returns the open process, which can be read once it has ended.
    pub fn as_open_file(&self) -> BorrowedFd<'_> {
        self.0.as_fd()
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
    let mut done = Ok(());
    for (process, started) in descendants_of(getpid())? {
        done = done.and(signal_started(process, started, signals));
    }
    done
}

/// Returns every process that descends from the one given, with its start time, and each before its own children.
fn descendants_of(process: Pid) -> io::Result<Vec<(Pid, u64)>> {
    let mut children: HashMap<i32, Vec<(Pid, u64)>> = HashMap::new();
    look_at_all(|process, stat| {
        let of_parent = children.entry(stat.parent).or_default();
        of_parent.push((process, stat.started));
    })?;
    let mut take_children = |process: Pid| {
        let own = children.remove(&process.as_raw_nonzero().get());
        own.unwrap_or_default()
    };
    let mut left = take_children(process);
    let mut found = Vec::new();
    while let Some((process, started)) = left.pop() {
        left.extend(take_children(process));
        found.push((process, started));
    }
    Ok(found)
}

/// What a process has started, as far as it was noted while that process lived.
/// It finds what is left of that once the process is gone, when nothing else tells where those processes came from.
pub(crate) struct Started {
    by: Pid,
    /// Each with its start time.
    noted: HashMap<Pid, u64>,
}

impl Started {
    /// Returns what the process has started, without anything noted yet.
    pub fn by(process: Pid) -> Self {
        Self {
            by: process,
            noted: HashMap::new(),
        }
    }

    /// Notes what the process has started by now, which must live.
    pub fn note(&mut self) -> io::Result<()> {
        self.noted.extend(descendants_of(self.by)?);
        Ok(())
    }

    /// Returns the numbers of the noted processes that have not ended, and of every other process in their sessions,
    /// in ascending order. The process that started them must be gone.
    /// What is ending gets until `deadline` for that.
    pub fn left(&self, deadline: Instant) -> io::Result<Vec<Pid>> {
        for (process, started) in self.find_left()? {
            let wait = deadline.saturating_duration_since(Instant::now());
            if let Some(held) = hold_started(process, started)? {
                has_ended_within(&held, Some(wait))?;
            }
        }
        let mut left: Vec<Pid> = self
            .find_left()?
            .into_iter()
            .map(|(process, _)| process)
            .collect();
        left.sort_by_key(|process| process.as_raw_nonzero());
        Ok(left)
    }

    /// Returns those that have not ended by now, each with its start time.
    fn find_left(&self) -> io::Result<Vec<(Pid, u64)>> {
        let mut left = Vec::new();
        look_at_all(|process, stat| {
            let leader = Pid::from_raw(stat.session);
            let is_in_session =
                leader.is_some_and(|leader| leader == self.by || self.noted.contains_key(&leader));
            let is_noted = self.noted.get(&process) == Some(&stat.started);
            if (is_in_session || is_noted) && !stat.has_ended {
                left.push((process, stat.started));
            }
        })?;
        Ok(left)
    }
}

/// Kills every other process of the session that the process with the number leads.
/// It waits for the end of the leader, but not for that of the others.
/// The leader must have ended or be about to end, and its parent must not have waited for it,
/// so that no other process has its number.
pub(crate) fn kill_rest_of_session(leader: Pid) -> io::Result<()> {
    if let Some(held) = open(leader)? {
        // From then on it starts no process that the search would miss.
        has_ended_within(&held, None)?;
    }
    let session = leader.as_raw_nonzero().get();
    let mut left = Vec::new();
    look_at_all(|process, stat| {
        if stat.session == session && process != leader && !stat.has_ended {
            left.push((process, stat.started));
        }
    })?;
    let mut done = Ok(());
    for (process, started) in left {
        done = done.and(signal_started(process, started, &[Signal::KILL]));
    }
    done
}

/// Reports whether a process has not ended yet that is in the group and the session given.
/// The group is the one of the process with its number that started at the time given, which may have ended:
/// when another process has that number now, nothing of the group is left.
pub(crate) fn has_live_member_of(group: Pid, started: u64, session: Pid) -> io::Result<bool> {
    let number = group.as_raw_nonzero().get();
    let session = session.as_raw_nonzero().get();
    let mut is_live = false;
    let mut is_reused = false;
    look_at_all(|process, stat| {
        is_reused |= process == group && stat.started != started;
        is_live |= stat.group == number && stat.session == session && !stat.has_ended;
    })?;
    Ok(is_live && !is_reused)
}

/// Calls `look` with each process of the machine.
fn look_at_all(mut look: impl FnMut(Pid, &Stat)) -> io::Result<()> {
    for entry in fs::read_dir("/proc")? {
        let name = entry?.file_name();
        let number = name.to_str().and_then(|name| name.parse().ok());
        let Some(process) = number.and_then(Pid::from_raw) else {
            continue;
        };
        match stat(process) {
            Ok(stat) => look(process, &stat),
            Err(error) if is_gone(&error) => {}
            Err(error) => return Err(error),
        }
    }
    Ok(())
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
    let group = fields.get(GROUP).and_then(|group| group.parse().ok());
    let session = fields.get(SESSION).and_then(|session| session.parse().ok());
    let started = fields.get(START_TIME).and_then(|time| time.parse().ok());
    match (parent, group, session, started) {
        (Some(parent), Some(group), Some(session), Some(started)) => Ok(Stat {
            has_ended: fields
                .first()
                .is_some_and(|state| ENDED_STATES.contains(state)),
            parent,
            group,
            session,
            started,
        }),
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

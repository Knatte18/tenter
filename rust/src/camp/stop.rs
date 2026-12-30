//! Stops the live tents and the daemon of a camp, first by asking and then by force, and removes a stopped camp.
//!
//! Each process is held before it is signalled, so that a number that was given to another process is never hit.

use std::ffi::OsStr;
use std::fs;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::thread;
use std::time::{Duration, Instant};

use super::held::{DAEMON_LOCK_FILE, read_daemon, read_tent};
use super::listed::{Camp, CampTent, REPLACING_FILE, tents_in};
use super::lock::{is_locked, wait_while_locked};
use super::process::HeldProcess;
use super::records::{TENT_FILE, Tent, write_camp};
use super::{Camps, Failure, TENTS_FOLDER, folders_in, is_live, record_of};

/// How long to wait before a lock that outlives its process is looked at again.
const PAUSE: Duration = Duration::from_millis(10);

/// How long the processes of a camp get to end.
#[derive(Clone, Copy)]
pub struct StopWaits {
    /// What they get once they are asked to end.
    pub asked: Duration,
    /// What is waited once they are killed.
    pub killed: Duration,
}

impl Camps {
    /// Marks the camp as stopping, after which it takes no new tent. It waits while the camp gets a new daemon.
    /// `is_agreed` says of a live tent whether that may be stopped.
    /// The live tents that may not are returned, and the camp stays as it is when there is any.
    pub fn mark_stopping(
        &self,
        camp: &Camp,
        is_agreed: impl Fn(&CampTent) -> bool,
    ) -> Result<Vec<CampTent>, Failure> {
        let replacing = camp.folder.join(REPLACING_FILE);
        loop {
            let lock = self.lock_that_is_there()?;
            let record = record_of(&camp.folder)?;
            let mut record =
                record.ok_or_else(|| Failure::about(named(camp), ": the camp is gone already"))?;
            if !record.is_stopping && is_locked(&replacing).map_err(Failure::at(&replacing))? {
                drop(lock);
                wait_while_locked(&replacing).map_err(Failure::at(&replacing))?;
                continue;
            }
            let mut unasked = tents_in(&camp.folder)?;
            unasked.retain(|tent| !is_agreed(tent));
            if unasked.is_empty() {
                record.is_stopping = true;
                write_camp(&camp.folder, record)?;
            }
            return Ok(unasked);
        }
    }

    /// Ends every tent of the camp, and returns when their processes are gone.
    /// It does nothing for a camp that is not stopping.
    /// What is left of a tent after the first wait is killed, and what made it after the second.
    pub fn stop_tents(&self, camp: &Camp, waits: StopWaits) -> Result<(), Failure> {
        let mut tents = self.hold_ending(camp)?;
        for tent in &tents {
            tent.act_on(tent.maker.as_ref(), HeldProcess::ask_to_end)?;
        }
        let mut left = left_after(waits.asked, tents.iter_mut().collect())?;
        for tent in &mut left {
            tent.hold_first()?;
            // All others in the tent end with its first process.
            tent.act_on(tent.first.as_ref(), HeldProcess::kill)?;
        }
        for tent in left_after(waits.killed, left)? {
            tent.act_on(tent.maker.as_ref(), HeldProcess::kill)?;
        }
        for tent in &mut tents {
            tent.act_on(tent.maker.as_ref(), HeldProcess::wait_for_end)?;
            tent.hold_first()?;
            tent.act_on(tent.first.as_ref(), HeldProcess::wait_for_end)?;
        }
        Ok(())
    }

    /// Ends the daemon of the camp, and returns when its process and its lock are gone.
    /// It does nothing for a camp that is not stopping.
    /// The daemon is killed after the first wait, and it is an error when something is left after the second.
    pub fn stop_daemon(&self, camp: &Camp, waits: StopWaits) -> Result<(), Failure> {
        end_daemon(named(camp), waits, || {
            // A camp that is started anew meanwhile has a daemon that must live on.
            let lock = self.lock()?;
            if lock.is_none() || !is_stopping(&camp.folder)? {
                return Ok(DaemonNow::default());
            }
            look_at_daemon(&camp.folder)
        })
    }

    /// Removes all that is written about the camp when it is stopping. A camp that is started or gone stays as it is.
    /// `clear` gets the camp's folder right before it is removed.
    /// No camp can start or stop meanwhile, so it must not take long. A camp with live tents is an error.
    pub fn remove_stopped(&self, camp: &Camp, clear: impl FnOnce(&Path)) -> Result<(), Failure> {
        let lock = self.lock()?;
        if lock.is_none() || !is_stopping(&camp.folder)? {
            return Ok(());
        }
        // Without its folder, no command would find a tent that is still live.
        if !tents_in(&camp.folder)?.is_empty() {
            return Err(Failure::about(
                named(camp),
                ": the camp still has live tents",
            ));
        }
        clear(&camp.folder);
        fs::remove_dir_all(&camp.folder).map_err(Failure::at(&camp.folder))
    }

    /// Returns the tents of the camp, with what made each held, and none when the camp is gone or not stopping.
    fn hold_ending(&self, camp: &Camp) -> Result<Vec<EndingTent>, Failure> {
        let lock = self.lock()?;
        if lock.is_none() || !is_stopping(&camp.folder)? {
            return Ok(Vec::new());
        }
        let folders = folders_in(&camp.folder.join(TENTS_FOLDER))?;
        folders.into_iter().map(EndingTent::hold).collect()
    }
}

/// Returns the path that a user knows the camp by.
fn named(camp: &Camp) -> &Path {
    Path::new(OsStr::from_bytes(&camp.tenter_folder))
}

/// Reports whether the folder is that of a camp that is stopping. The caller must hold the lock on all camps.
fn is_stopping(camp_folder: &Path) -> Result<bool, Failure> {
    Ok(record_of(camp_folder)?.is_some_and(|record| record.is_stopping))
}

/// A tent that is being stopped.
struct EndingTent {
    folder: PathBuf,
    /// What is known of the tent, and nothing when it has ended and its record cannot be read.
    record: Option<Tent>,
    /// The process that made the tent, and nothing when it has ended.
    maker: Option<HeldProcess>,
    /// The tent's first process, and nothing until it is held and when it has ended.
    first: Option<HeldProcess>,
}

impl EndingTent {
    /// Holds what made the tent with the folder given. The caller must hold the lock on all camps.
    fn hold(folder: PathBuf) -> Result<Self, Failure> {
        let mut tent = Self {
            record: None,
            maker: None,
            first: None,
            folder,
        };
        if !is_live(&tent.folder)? {
            tent.record = Tent::read(&tent.folder);
            return Ok(tent);
        }
        let record = read_tent(&tent.folder)?;
        let maker = HeldProcess::hold(record.process_id).map_err(Failure::at(&tent.folder))?;
        // Another process can have got the number before it was held, but then the lock is free.
        if is_live(&tent.folder)? {
            tent.maker = maker;
        }
        tent.record = Some(record);
        Ok(tent)
    }

    /// Does the act to a process of the tent. There is nothing to do when that has ended.
    fn act_on(
        &self,
        process: Option<&HeldProcess>,
        act: impl FnOnce(&HeldProcess) -> io::Result<()>,
    ) -> Result<(), Failure> {
        let done = process.map_or(Ok(()), act);
        done.map_err(Failure::at(&self.folder))
    }

    /// Holds the tent's first process, when it is known and has not ended.
    fn hold_first(&mut self) -> Result<(), Failure> {
        if self.first.is_some() {
            return Ok(());
        }
        // The first process is written down when the tent is made, which can be after the tent was asked to end.
        // The record is gone when the maker has ended in an ordinary way, and the first process ended before it.
        match read_tent(&self.folder) {
            Err(_) if !self.folder.join(TENT_FILE).exists() => {}
            read => self.record = Some(read?),
        }
        if let Some(record) = &self.record {
            self.first =
                HeldProcess::hold_started(record.first_process, record.first_process_start)
                    .map_err(Failure::at(&self.folder))?;
        }
        Ok(())
    }
}

/// Waits until what made each of the tents has ended, for at most `longest` in all, and returns the tents that are left.
fn left_after(
    longest: Duration,
    tents: Vec<&mut EndingTent>,
) -> Result<Vec<&mut EndingTent>, Failure> {
    let deadline = Instant::now() + longest;
    let mut left = Vec::new();
    for tent in tents {
        let Some(maker) = &tent.maker else {
            continue;
        };
        let wait = deadline.saturating_duration_since(Instant::now());
        if !maker
            .has_ended_within(wait)
            .map_err(Failure::at(&tent.folder))?
        {
            left.push(tent);
        }
    }
    Ok(left)
}

/// What there is of a camp's daemon at one moment.
#[derive(Default)]
pub(super) struct DaemonNow {
    /// Nothing when no process is written down, and when that one has ended.
    process: Option<HeldProcess>,
    /// Whether somebody holds the daemon's lock, which can also be a program that the daemon has started.
    is_locked: bool,
}

/// Returns what there is of the daemon of the camp with the folder given.
pub(super) fn look_at_daemon(camp_folder: &Path) -> Result<DaemonNow, Failure> {
    let process = match read_daemon(camp_folder)? {
        Some(record) => HeldProcess::hold_started(record.process_id.into(), record.process_start)
            .map_err(Failure::at(camp_folder))?,
        None => None,
    };
    let lock = camp_folder.join(DAEMON_LOCK_FILE);
    let is_locked = is_locked(&lock).map_err(Failure::at(&lock))?;
    Ok(DaemonNow { process, is_locked })
}

/// Ends the daemon that `look` finds, and returns when neither its process nor its lock is left.
/// It is asked to end, and killed after the first wait. An error names the camp when something is left after the second.
pub(super) fn end_daemon(
    camp: &Path,
    waits: StopWaits,
    look: impl Fn() -> Result<DaemonNow, Failure>,
) -> Result<(), Failure> {
    let mut is_killing = false;
    let mut deadline = Instant::now() + waits.asked;
    loop {
        let DaemonNow { process, is_locked } = look()?;
        let has_ended = match process {
            None => true,
            Some(process) => end_by(&process, deadline, is_killing).map_err(Failure::at(camp))?,
        };
        if has_ended && !is_locked {
            return Ok(());
        }
        if has_ended {
            // There is no process left to wait for.
            thread::sleep(PAUSE);
        }
        if Instant::now() < deadline {
            continue;
        }
        if is_killing {
            let waited = waits.killed;
            return Err(Failure::about(
                camp,
                format!(
                    ": the camp daemon was killed, and its lock {DAEMON_LOCK_FILE} is still not free after {waited:?}"
                ),
            ));
        }
        is_killing = true;
        deadline = Instant::now() + waits.killed;
    }
}

/// Reports whether the process had ended already. If not, it is killed or asked to end, and waited for until `deadline`.
fn end_by(process: &HeldProcess, deadline: Instant, is_killing: bool) -> io::Result<bool> {
    if process.has_ended()? {
        return Ok(true);
    }
    if is_killing {
        process.kill()?;
    } else {
        process.ask_to_end()?;
    }
    process.has_ended_within(deadline.saturating_duration_since(Instant::now()))?;
    Ok(false)
}

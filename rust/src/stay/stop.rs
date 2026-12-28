//! Stops this process as a shell expects it, and never for good when nobody is left who could continue it.

use std::collections::HashMap;
use std::fs;
use std::io;

use rustix::process::{
    Pid, Signal, getpgrp, getpid, getppid, getsid, kill_current_process_group, kill_process,
    parent_process_death_signal, set_parent_process_death_signal,
};
use signal_hook::consts::SIGTSTP;
use signal_hook::low_level::raise;

use crate::kernel::{Action, set_action};

/// Who stops.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Stopping {
    ThisProcess,
    /// The rest of the process group stops first, as with the key `Ctrl-Z`.
    WholeGroup,
}

/// Stops this process as `SIGTSTP` does, and returns when it has been continued.
/// It returns at once when nobody could continue the process.
/// When the last one who could ends meanwhile, it returns too, and the process gets `SIGHUP`.
pub fn stop(who: Stopping) -> io::Result<()> {
    let parent = getppid();
    let chosen = parent_process_death_signal()?;
    // The kernel hangs up and continues a stopped group that nobody else can continue, but only looks as a shell ends.
    // A process with many threads can still be on its way to a stop then, and would stay stopped for good.
    if chosen.is_none() {
        set_parent_process_death_signal(Some(Signal::CONT))?;
    }
    let at_stop = set_action(Signal::TSTP, &Action::IGNORE)?;
    if who == Stopping::WholeGroup {
        kill_current_process_group(Signal::TSTP)?;
    }
    set_action(Signal::TSTP, &Action::DEFAULT)?;
    // The signal that continues this process must not be passed on later, when the program may have stopped again.
    let at_continue = set_action(Signal::CONT, &Action::DEFAULT)?;
    let is_hung_up = stop_until_continued(parent)?;
    set_action(Signal::CONT, &at_continue)?;
    set_action(Signal::TSTP, &at_stop)?;
    set_parent_process_death_signal(chosen)?;
    if is_hung_up {
        kill_process(getpid(), Signal::HUP)?;
    }
    Ok(())
}

/// Stops this process by the default action of `SIGTSTP`, which the kernel does not carry out when nobody could
/// continue the process. `parent` is the parent from before the kernel was asked to tell of its end.
/// Returns whether the last one who could continue the process has ended meanwhile.
fn stop_until_continued(mut parent: Option<Pid>) -> io::Result<bool> {
    loop {
        raise(SIGTSTP)?;
        let now = getppid();
        if now == parent {
            return Ok(false);
        }
        parent = now;
        // A shell can still continue the group when only a script between them has ended.
        if is_group_orphaned()? {
            return Ok(true);
        }
    }
}

/// What the kernel tells about a process and those it belongs with.
struct Member {
    has_ended: bool,
    parent: i32,
    group: i32,
    session: i32,
}

/// Reports whether the process group of this process is orphaned, as POSIX calls it:
/// no process in it has a parent in another group of the same session, which could continue it.
fn is_group_orphaned() -> io::Result<bool> {
    let group = getpgrp().as_raw_nonzero().get();
    let session = getsid(None)?.as_raw_nonzero().get();
    let mut members = HashMap::new();
    for entry in fs::read_dir("/proc")? {
        let name = entry?.file_name();
        // A process can end before it is read.
        if let Some(number) = name.to_str().and_then(|name| name.parse::<i32>().ok())
            && let Some(member) = read_member(number)
        {
            members.insert(number, member);
        }
    }
    let can_continue = |member: &Member| {
        let parent = members.get(&member.parent);
        parent.is_some_and(|parent| parent.session == session && parent.group != group)
    };
    let mut own = members
        .values()
        .filter(|member| member.group == group && !member.has_ended);
    Ok(!own.any(can_continue))
}

/// Returns what the kernel tells about the process with the number, or nothing when there is none.
fn read_member(number: i32) -> Option<Member> {
    let content = fs::read(format!("/proc/{number}/stat")).ok()?;
    // The program's name stands in parentheses, and can itself hold spaces and parentheses.
    let after_name = content.rsplit(|&byte| byte == b')').next()?;
    let mut fields = std::str::from_utf8(after_name)
        .ok()?
        .split_ascii_whitespace();
    let state = fields.next()?;
    let mut number = || fields.next()?.parse().ok();
    Some(Member {
        has_ended: matches!(state, "Z" | "X"),
        parent: number()?,
        group: number()?,
        session: number()?,
    })
}
